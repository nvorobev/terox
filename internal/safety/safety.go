// Package safety estimates SQL execution risk. Its lexical checks complement, but cannot
// replace, database permissions.
package safety

import (
	"regexp"
	"strings"

	"terox/internal/sqlsplit"
)

var writeKeywords = map[string]bool{
	"insert":   true,
	"update":   true,
	"delete":   true,
	"truncate": true,
	"drop":     true,
	"alter":    true,
	"create":   true,
	"grant":    true,
	"revoke":   true,
	"comment":  true,
	"refresh":  true,
	"reindex":  true,
	"cluster":  true,
	"vacuum":   true,
	"copy":     true,
	"call":     true, // Procedures may modify data.
	"merge":    true,
	"reset":    true,
	"set":      true,
	"do":       true,
	"lock":     true,
}

var (
	leadingWord = regexp.MustCompile(`^[a-zA-Z]+`)
	// Leading keywords alone miss writes inside CTEs.
	anyWriteRe = regexp.MustCompile(`(?is)\b(insert|update|delete|truncate|merge|drop|alter|create)\b`)
	// Even SELECT can change state through a function call.
	sideEffectRe  = regexp.MustCompile(`(?is)\b(nextval|setval|pg_advisory_(xact_)?lock\w*|pg_try_advisory\w*|pg_advisory_unlock\w*|pg_logical_\w+|pg_terminate_backend|pg_cancel_backend|pg_reload_conf|pg_rotate_logfile|pg_create_restore_point|pg_promote|pg_switch_wal|pg_drop_replication_slot|pg_create_(physical|logical)_replication_slot|pg_replication_slot_advance|pg_replication_origin_\w+|pg_log_backend_memory_contexts|pg_read_(binary_)?file|pg_read_server_files|pg_ls_dir|pg_stat_file|pg_file_write|pg_file_unlink|dblink\w*|lo_(create|import|export|unlink|put)|lowrite|pg_stat_reset\w*|pg_stat_statements_reset|pg_import_system_collations|set_config)\s*\(`)
	selectWriteRe = regexp.MustCompile(`(?is)(\binto\b|\bfor\s+update\b|\bfor\s+no\s+key\s+update\b|\bfor\s+share\b|\bfor\s+key\s+share\b)`)
)

func sanitize(sql string) string {
	return strings.TrimSpace(strings.ToLower(sqlsplit.Mask(sql)))
}

// IsWrite reports whether SQL may change data or session state.
// Unknown statements are treated conservatively.
func IsWrite(sql string) bool {
	stmts := sqlsplit.Split(sql)
	if len(stmts) > 1 {
		for _, s := range stmts {
			if isWriteSingle(s) {
				return true
			}
		}
		return false
	}
	return isWriteSingle(sql)
}

var whereRe = regexp.MustCompile(`(?is)\bwhere\b`)

var mainDMLRe = regexp.MustCompile(`(?is)\b(update|delete|truncate)\b`)

var mergeMatchedDMLRe = regexp.MustCompile(`(?is)\bwhen\s+matched\b.*\bthen\s+(update|delete)\b`)

func topLevelParenGroups(s string) []string {
	var groups []string
	depth := 0
	start := -1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ')':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					groups = append(groups, s[start:i])
					start = -1
				}
			}
		}
	}
	return groups
}

// A modifying CTE runs even when the outer statement never reads its result.
func cteBodyIsUnqualified(body string) bool {
	body = strings.TrimSpace(body)
	for strings.HasPrefix(body, "(") {
		body = strings.TrimSpace(body[1:])
	}
	switch leadingWord.FindString(body) {
	case "update", "delete":
		return !whereRe.MatchString(removeParens(body))
	}
	return false
}

// A WHERE clause in a subquery does not constrain the outer write.
func removeParens(s string) string {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}

// Match ANALYZE only in the EXPLAIN options, not in the query being explained.
var analyzeOptionRe = regexp.MustCompile(`(?is)[(,]\s*analy[sz]e\b`)

func stripExplainAnalyze(clean string) (string, bool) {
	if leadingWord.FindString(clean) != "explain" {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(clean, "explain"))
	analyzed := false
	// Match ANALYZE at an option boundary, not inside an identifier.
	if strings.HasPrefix(rest, "(") {
		if i := strings.IndexByte(rest, ')'); i >= 0 {
			opts := rest[:i+1]
			if analyzeOptionRe.MatchString(opts) {
				analyzed = true
			}
			rest = strings.TrimSpace(rest[i+1:])
		}
	}
	for {
		w := leadingWord.FindString(rest)
		if w == "analyze" || w == "analyse" || w == "verbose" {
			if w == "analyze" || w == "analyse" {
				analyzed = true
			}
			rest = strings.TrimSpace(strings.TrimPrefix(rest, w))
			continue
		}
		break
	}
	if !analyzed {
		return "", false
	}
	return rest, true
}

// IsUnqualifiedWrite identifies potentially unbounded writes, including those inside CTEs.
func IsUnqualifiedWrite(sql string) bool {
	return isUnqualifiedClean(sanitize(sql))
}

func isUnqualifiedClean(clean string) bool {
	for strings.HasPrefix(clean, "(") {
		clean = strings.TrimSpace(clean[1:])
	}
	// EXPLAIN ANALYZE executes the underlying statement.
	if rest, ok := stripExplainAnalyze(clean); ok {
		return isUnqualifiedClean(rest)
	}
	switch leadingWord.FindString(clean) {
	case "truncate":
		return true
	case "merge":
		// MERGE limits updates and deletes through ON, not WHERE. Treat matched writes
		// conservatively without flagging insert-only branches as unqualified.
		return mergeMatchedDMLRe.MatchString(clean)
	case "update", "delete":
		return !whereRe.MatchString(removeParens(clean))
	case "with":
		// Check writable CTE bodies independently of the outer statement.
		for _, grp := range topLevelParenGroups(clean) {
			if cteBodyIsUnqualified(grp) {
				return true
			}
		}
		body := removeParens(clean)
		loc := mainDMLRe.FindStringIndex(body)
		if loc == nil {
			return false
		}
		if body[loc[0]:loc[1]] == "truncate" {
			return true
		}
		return !whereRe.MatchString(body[loc[1]:])
	}
	return false
}

// AnyUnqualifiedWrite reports whether any statement
// in a script contains a potentially unbounded write.
func AnyUnqualifiedWrite(script string) bool {
	for _, s := range sqlsplit.Split(script) {
		if IsUnqualifiedWrite(s) {
			return true
		}
	}
	return false
}

func isWriteSingle(sql string) bool {
	clean := sanitize(sql)
	if clean == "" {
		return false
	}
	// Outer parentheses must not hide a leading WITH or SELECT.
	for strings.HasPrefix(clean, "(") {
		clean = strings.TrimSpace(clean[1:])
	}

	if sideEffectRe.MatchString(clean) ||
		sideEffectRe.MatchString(strings.ToLower(sqlsplit.MaskKeepQuoted(sql))) {
		return true
	}

	first := leadingWord.FindString(clean)

	if first == "with" {
		return anyWriteRe.MatchString(clean) || selectWriteRe.MatchString(clean)
	}

	if first == "explain" {
		rest, ok := stripExplainAnalyze(clean)
		if !ok {
			return false
		}
		return isWriteSingle(rest)
	}

	switch first {
	case "select":
		// SELECT INTO writes a table, and locking clauses are not ordinary reads.
		return selectWriteRe.MatchString(clean)
	case "show", "table", "values", "fetch":
		return false
	}
	if writeKeywords[first] {
		return true
	}
	// Only recognize known read forms. Unknown commands require write mode.
	return true
}
