// Package migration classifies PostgreSQL scripts
// and builds guarded execution and rollout plans.
package migration

import (
	"fmt"
	"regexp"
	"strings"

	"terox/internal/config"
	"terox/internal/sqlsplit"
)

var roleIdentRe = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)

// Quoting mixed-case role names prevents PostgreSQL from folding them to a different role.
func quoteRoleIdent(role string) string {
	if roleIdentRe.MatchString(role) {
		return role
	}
	return `"` + strings.ReplaceAll(role, `"`, `""`) + `"`
}

func quoteLiteral(s string) string {
	return `'` + strings.ReplaceAll(s, `'`, `''`) + `'`
}

// Quoting alone does not make control characters acceptable in role names.
func validateRole(role string) error {
	for _, r := range role {
		if r == 0 || r < 0x20 {
			return fmt.Errorf("migration_role contains an invalid control character")
		}
	}
	return nil
}

func validateDuration(name, val string) error {
	if msg, _ := config.ValidatePGDuration(name, val); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}

// CommitSuffix is sent separately when a guarded index needs validation before commit.
const CommitSuffix = "\n\ncommit;\n"

// BuildTransactional wraps the script and its local
// role and timeout settings in one transaction.
func BuildTransactional(body, role, stmtTimeout, lockTimeout string) (string, error) {
	role = strings.TrimSpace(role)
	if err := validateRole(role); err != nil {
		return "", err
	}
	if err := validateDuration("statement_timeout", stmtTimeout); err != nil {
		return "", err
	}
	if err := validateDuration("lock_timeout", lockTimeout); err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("begin;\n")
	if role != "" {
		fmt.Fprintf(&b, "set local role %s;\n", quoteRoleIdent(role))
	}
	if t := strings.TrimSpace(stmtTimeout); t != "" {
		fmt.Fprintf(&b, "set local statement_timeout = %s;\n", quoteLiteral(t))
	}
	if lt := strings.TrimSpace(lockTimeout); lt != "" {
		fmt.Fprintf(&b, "set local lock_timeout = %s;\n", quoteLiteral(lt))
	}
	b.WriteString("\n")
	body = strings.TrimSpace(body)
	b.WriteString(body)
	// Terminate the body separately so a trailing line comment cannot hide COMMIT.
	if !strings.HasSuffix(strings.TrimSpace(sqlsplit.Mask(body)), ";") {
		b.WriteString("\n;")
	}
	b.WriteString(CommitSuffix)
	return b.String(), nil
}

// SessionGuards returns SET LOCAL statements for an existing transaction. COPY FROM STDIN cannot
// share a single Exec with the wrapper, but needs the same role and timeout isolation.
func SessionGuards(role, stmtTimeout, lockTimeout string) ([]string, error) {
	role = strings.TrimSpace(role)
	if err := validateRole(role); err != nil {
		return nil, err
	}
	if err := validateDuration("statement_timeout", stmtTimeout); err != nil {
		return nil, err
	}
	if err := validateDuration("lock_timeout", lockTimeout); err != nil {
		return nil, err
	}
	var out []string
	if role != "" {
		out = append(out, "set local role "+quoteRoleIdent(role))
	}
	if t := strings.TrimSpace(stmtTimeout); t != "" {
		out = append(out, "set local statement_timeout = "+quoteLiteral(t))
	}
	if lt := strings.TrimSpace(lockTimeout); lt != "" {
		out = append(out, "set local lock_timeout = "+quoteLiteral(lt))
	}
	return out, nil
}

var (
	// Match command syntax rather than the word CONCURRENTLY: REFRESH MATERIALIZED VIEW
	// CONCURRENTLY is allowed in a transaction.
	concurrentlyRe       = regexp.MustCompile(`(?is)^\s*(create\s+(unique\s+)?index\s+concurrently|drop\s+index\s+concurrently|reindex\s+(\([^)]*\)\s+)?(index|table|schema|database|system)\s+concurrently)\b`)
	reindexClusterRe     = regexp.MustCompile(`(?is)^\s*reindex\s+(\([^)]*\)\s+)?(system|database|schema)\b`)
	detachConcurrentlyRe = regexp.MustCompile(`(?is)^\s*alter\s+table\s+.*\bdetach\s+partition\b.*\bconcurrently\b`)
	alterDBTablespaceRe  = regexp.MustCompile(`(?is)^\s*alter\s+database\s+\S+\s+set\s+tablespace\b`)
	// CLUSTER without a table applies to the whole database.
	clusterBareRe = regexp.MustCompile(`(?is)^\s*cluster\b\s*(\([^)]*\)|verbose\b)?\s*;?\s*$`)
	leadingWordRe = regexp.MustCompile(`^\s*([a-zA-Z]+)`)
	twoWordRe     = regexp.MustCompile(`^\s*([a-zA-Z]+)\s+([a-zA-Z]+)`)
)

// IsNonTransactional reports whether a statement must run outside a transaction block.
func IsNonTransactional(stmt string) bool {
	// Ignore keywords inside comments, literals and quoted identifiers.
	clean := strings.TrimSpace(sqlsplit.Mask(stmt))
	if clean == "" {
		return false
	}
	low := strings.ToLower(clean)

	if concurrentlyRe.MatchString(clean) || reindexClusterRe.MatchString(clean) ||
		detachConcurrentlyRe.MatchString(clean) || alterDBTablespaceRe.MatchString(clean) {
		return true
	}

	first := ""
	if fm := leadingWordRe.FindStringSubmatch(low + " "); fm != nil {
		first = fm[1]
	}
	if first == "vacuum" {
		return true
	}
	if clusterBareRe.MatchString(low) {
		return true
	}

	m := twoWordRe.FindStringSubmatch(low)
	if m != nil {
		switch m[1] + " " + m[2] {
		case "create database", "drop database",
			"create tablespace", "drop tablespace",
			"alter system", "discard all":
			return true
		}
	}
	return false
}

// Plan records the statements and their transaction requirements.
type Plan struct {
	// NonTransactional means every statement requires autocommit.
	NonTransactional bool
	// Mixed scripts must be split before execution.
	Mixed      bool
	Statements []string
}

var (
	protectedSetRe = regexp.MustCompile(`(?is)^(set|reset)\s+(local\s+|session\s+)?(role|session\s+authorization|authorization|statement_timeout|lock_timeout|all)\b`)
	// A computed setting name can override a guard,
	// so checking literal names alone is insufficient.
	setConfigCallRe    = regexp.MustCompile(`(?is)\bset_config\s*\(`)
	doBlockTxControlRe = regexp.MustCompile(`(?is)\b(commit|rollback)\b|\b(set|reset)\s+(local\s+|session\s+)?("?(role|session\s+authorization|authorization|statement_timeout|lock_timeout|all)"?)\b`)
)

// HasTxControl detects transaction control and attempts to override protected session settings.
func HasTxControl(script string) bool {
	for _, s := range sqlsplit.Split(script) {
		clean := strings.ToLower(strings.TrimSpace(sqlsplit.Mask(s)))
		first := ""
		if fm := leadingWordRe.FindStringSubmatch(clean + " "); fm != nil {
			first = fm[1]
		}
		switch first {
		case "begin", "commit", "rollback", "start", "end", "abort":
			return true
		case "prepare":
			// PREPARE TRANSACTION would detach the wrapper
			// transaction for another session to finish.
			if m := twoWordRe.FindStringSubmatch(clean); m != nil && m[2] == "transaction" {
				return true
			}
		case "set", "reset":
			// Keep quoted names visible when checking protected settings.
			quotedClean := strings.ToLower(strings.TrimSpace(sqlsplit.MaskKeepQuoted(s)))
			if protectedSetRe.MatchString(clean) || protectedSetRe.MatchString(quotedClean) {
				return true
			}
		case "do", "call":
			// A masked dollar-quoted body can hide transaction control in procedural SQL.
			if doBlockTxControlRe.MatchString(strings.ToLower(s)) {
				return true
			}
		}
		// set_config can change protected settings inside an otherwise ordinary expression.
		if setConfigCallRe.MatchString(strings.ToLower(sqlsplit.MaskKeepQuoted(s))) {
			return true
		}
	}
	return false
}

var dropDatabaseRe = regexp.MustCompile(`(?s)^\s*drop\s+database\b`)

// ForbiddenOperation names a prohibited operation, or returns an empty string if none was found.
func ForbiddenOperation(script string) string {
	for _, s := range sqlsplit.Split(script) {
		clean := strings.ToLower(strings.TrimSpace(sqlsplit.Mask(s)))
		if dropDatabaseRe.MatchString(clean) {
			return "DROP DATABASE"
		}
	}
	return ""
}

// Classify splits a script and determines its transaction requirements.
func Classify(script string) Plan {
	stmts := sqlsplit.Split(script)
	nonTx := 0
	for _, s := range stmts {
		if IsNonTransactional(s) {
			nonTx++
		}
	}
	switch {
	case nonTx == 0:
		return Plan{NonTransactional: false, Statements: stmts}
	case nonTx == len(stmts):
		return Plan{NonTransactional: true, Statements: stmts}
	default:
		return Plan{Mixed: true, Statements: stmts}
	}
}

// PlanBody applies the same checks to a wrapped migration before preview
// and execution. Verbatim scripts (\i) intentionally own their transaction.
func PlanBody(sql string, unboundedProd bool) (Plan, error) {
	plan := Classify(sql)
	if len(plan.Statements) == 0 {
		return Plan{}, fmt.Errorf("migration SQL is empty")
	}
	if op := ForbiddenOperation(sql); op != "" {
		return Plan{}, fmt.Errorf("refused: %s is unconditionally forbidden in terox", op)
	}
	if plan.Mixed {
		return Plan{}, fmt.Errorf("mixed file: CONCURRENTLY/VACUUM cannot share a transaction — split into separate files")
	}
	if HasTxControl(sql) {
		return Plan{}, fmt.Errorf("refused: file carries its own BEGIN/COMMIT/ROLLBACK or SET ROLE (would bypass the protective wrapper); use \\i to run it verbatim")
	}
	if reason := SessionStateViolation(sql); reason != "" {
		return Plan{}, fmt.Errorf("%s", reason)
	}
	if plan.NonTransactional && unboundedProd {
		return Plan{}, fmt.Errorf("non-transactional migration on PROD has no time bound; set migration_timeout first")
	}
	return plan, nil
}
