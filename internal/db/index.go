package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"terox/internal/pgquery"
	"terox/internal/sqlsplit"
)

// Extract only identifiers, never SQL to interpolate. PostgreSQL resolves
// case, quoting and the schema of the indexed table.
func indexCreation(stmt string) (index, table string, concurrent, unique bool) {
	return parseIndexCreation(indexTokens(stmt))
}

func parseIndexCreation(tokens []string) (index, table string, concurrent, unique bool) {
	take := func(s string) bool {
		if len(tokens) == 0 || !strings.EqualFold(tokens[0], s) {
			return false
		}
		tokens = tokens[1:]
		return true
	}
	if !take("create") {
		return "", "", false, false
	}
	unique = take("unique")
	if !take("index") {
		return "", "", false, false
	}
	concurrent = take("concurrently")
	if !take("if") || !take("not") || !take("exists") || len(tokens) < 3 {
		return "", "", concurrent, unique
	}
	index = tokens[0]
	tokens = tokens[1:]
	if !take("on") {
		return index, "", concurrent, unique
	}
	take("only")
	for len(tokens) > 0 {
		table += tokens[0]
		tokens = tokens[1:]
		if !take(".") {
			break
		}
		table += "."
	}
	return index, table, concurrent, unique
}

type indexCheck struct {
	index, table, original string
	ambiguousTable         string
	unique                 bool
}

func indexTokens(stmt string) []string {
	var tokens []string
	for _, tok := range pgquery.Lex(stmt) {
		if tok.Kind != pgquery.Whitespace && tok.Kind != pgquery.Comment {
			tokens = append(tokens, tok.Text)
		}
		if len(tokens) == 18 {
			break
		}
	}
	return tokens
}

// Postconditions run after the whole script on the same connection. Follow
// both ALTER INDEX and the implicit rename when a constraint takes ownership.
// Never suppress a check merely because the original name has disappeared.
func (check *indexCheck) followRename(t []string) {
	if len(t) < 6 || !strings.EqualFold(t[0], "alter") {
		return
	}
	kind := strings.ToLower(t[1])
	t = t[2:]
	take := func(word string) bool {
		if len(t) == 0 || !strings.EqualFold(t[0], word) {
			return false
		}
		t = t[1:]
		return true
	}
	if take("if") && !take("exists") {
		return
	}
	take("only")
	if len(t) < 4 {
		return
	}
	name := t[0]
	t = t[1:]
	if take(".") {
		if len(t) == 0 {
			return
		}
		name += "." + t[0]
		t = t[1:]
	}
	switch kind {
	case "index":
		if !take("rename") || !take("to") || len(t) != 1 {
			return
		}
		schema, _ := identifierParts(check.table)
		if !sameObject(name, schema, check.index) {
			return
		}
		check.index = t[0]
	case "table":
		schema, bare := identifierParts(check.table)
		if !sameObject(name, schema, bare) {
			return
		}
		// Renaming a UNIQUE or PRIMARY KEY constraint also renames its backing index.
		if take("rename") {
			if take("constraint") {
				if len(t) == 3 && sameIdentifier(t[0], check.index) && strings.EqualFold(t[1], "to") {
					check.index = t[2]
				}
			} else if take("to") && len(t) == 1 {
				// An unqualified name can resolve to a different relation,
				// including one in pg_temp.
				if other, _ := identifierParts(name); (schema == "") != (other == "") && check.ambiguousTable == "" {
					check.ambiguousTable = check.table
				}
				check.table = t[0]
				if schema != "" {
					check.table = schema + "." + check.table
				}
			}
			return
		}
		if !take("add") || !take("constraint") || len(t) < 5 {
			return
		}
		constraint := t[0]
		t = t[1:]
		if !take("unique") && (!take("primary") || !take("key")) {
			return
		}
		if take("using") && take("index") && len(t) > 0 && sameIdentifier(t[0], check.index) {
			check.index = constraint
		}
	}
}

func identifierParts(s string) (schema, name string) {
	tokens := pgquery.Lex(s)
	if len(tokens) == 3 && tokens[1].Text == "." {
		return tokens[0].Text, tokens[2].Text
	}
	return "", s
}

func sameObject(s, schema, name string) bool {
	other, base := identifierParts(s)
	return sameIdentifier(base, name) && (schema == "" || other == "" || sameIdentifier(other, schema))
}

func sameIdentifier(a, b string) bool {
	normalize := func(s string) string {
		if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
			return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
		}
		return strings.ToLower(s)
	}
	return normalize(a) == normalize(b)
}

func indexChecks(sql string) []indexCheck {
	var checks []indexCheck
	for _, stmt := range sqlsplit.Split(sql) {
		tokens := indexTokens(stmt)
		if index, table, _, unique := parseIndexCreation(tokens); index != "" {
			checks = append(checks, indexCheck{index: index, original: index, table: table, unique: unique})
		} else if len(checks) > 0 {
			for i := range checks {
				checks[i].followRename(tokens)
			}
		}
	}
	return checks
}

type indexQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (check indexCheck) verify(ctx context.Context, p indexQuerier) error {
	// A bare ALTER can resolve to another schema. Prefer the original name if
	// still present on the target table: a rename elsewhere must never mask
	// an INVALID index skipped here by IF NOT EXISTS.
	index, table, unique := check.index, check.table, check.unique
	if check.ambiguousTable != "" {
		var present bool
		if err := p.QueryRow(ctx, "SELECT pg_catalog.to_regclass($1) IS NOT NULL", check.ambiguousTable).Scan(&present); err != nil {
			return fmt.Errorf("resolve table %s: %w", check.ambiguousTable, err)
		}
		if present {
			table = check.ambiguousTable
		}
	}
	if check.original != index {
		var present bool
		if err := p.QueryRow(ctx, `SELECT EXISTS (
 SELECT FROM pg_catalog.pg_class t JOIN pg_catalog.pg_class c ON c.relnamespace=t.relnamespace
 WHERE t.oid=pg_catalog.to_regclass($1) AND c.relname=(pg_catalog.parse_ident($2))[1]::name)`, table, check.original).Scan(&present); err != nil {
			return fmt.Errorf("resolve index %s: %w", check.original, err)
		}
		if present {
			index = check.original
		}
	}

	var ok bool
	err := p.QueryRow(ctx, `SELECT EXISTS (
  SELECT FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid
  WHERE i.indrelid=pg_catalog.to_regclass($1) AND c.relname=(pg_catalog.parse_ident($2))[1]::name
  AND i.indisvalid AND i.indisready AND i.indislive AND i.indisunique=$3)`, table, index, unique).Scan(&ok)
	if err != nil {
		return fmt.Errorf("verify index %s: %w", index, err)
	}
	if !ok {
		return fmt.Errorf("index %s on %s is missing, INVALID or has different uniqueness", index, table)
	}
	return nil
}
