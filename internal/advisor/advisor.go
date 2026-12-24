// Package advisor suggests indexes from EXPLAIN plans. It does not execute the query or verify
// that a proposed index improves the plan.
package advisor

import (
	"fmt"
	"regexp"
	"strings"

	"terox/internal/explain"
)

func sqlLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func cellStr(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", v)
}

// Proposal pairs an index candidate with the evidence and confidence behind it.
type Proposal struct {
	Schema, Table string
	Cols          []string // Leading column first.
	Kind          string   // filter|join|sort|group
	Confidence    string   // high|medium|low
	Evidence      string
	LikeLead      bool // LIKE on the leading column may need text_pattern_ops.
}

// IndexName derives a name from the table and ordered key columns.
func (p Proposal) IndexName() string {
	return "idx_" + p.Table + "_" + strings.Join(p.Cols, "_")
}

func (p Proposal) key() string {
	return p.Kind + "|" + p.Schema + "." + p.Table + "(" + strings.ToLower(strings.Join(p.Cols, ",")) + ")"
}

type scanRel struct {
	schema, table string
	seq           bool
}

// Do not guess which relation an ambiguous alias refers to.
func collectScanAliases(n *explain.Node, out map[string]*scanRel) {
	if n.RelationName != "" && strings.Contains(n.NodeType, "Scan") {
		rel := &scanRel{schema: n.Schema, table: n.RelationName, seq: n.NodeType == "Seq Scan"}
		for _, name := range []string{n.Alias, n.RelationName} {
			if name == "" {
				continue
			}
			k := strings.ToLower(name)
			if prev, ok := out[k]; ok {
				if prev == nil || prev.table != rel.table || prev.schema != rel.schema {
					out[k] = nil
				}
				continue
			}
			out[k] = rel
		}
	}
	for i := range n.Plans {
		collectScanAliases(&n.Plans[i], out)
	}
}

var filterColRe = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)\s*(=|<>|>=|<=|>|<|~~\*?|!~~?\*?)`)

// EXPLAIN can insert casts between a column and its operator.
var castRe = regexp.MustCompile(`(?i)::\s*"?[a-z_][a-z0-9_ ]*"?(\(\s*\d+\s*(,\s*\d+\s*)?\))?(\[\s*\])?`)

// EXPLAIN VERBOSE can leave (rel.col) after the cast is stripped.
var parenIdentRe = regexp.MustCompile(`\(\s*([a-zA-Z_][a-zA-Z0-9_.]*)\s*\)`)

var filterStopWords = map[string]bool{
	"and": true, "or": true, "not": true, "true": true, "false": true,
	"null": true, "is": true, "in": true, "any": true, "case": true, "when": true,
}

var simpleIdentRe = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

func quoteIdentDDL(s string) string {
	if simpleIdentRe.MatchString(s) {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func normalizeFilter(filter string) string {
	s := castRe.ReplaceAllString(filter, "")
	for i := 0; i < 3; i++ { // Nested parentheses can expose another match.
		ns := parenIdentRe.ReplaceAllString(s, "$1")
		if ns == s {
			break
		}
		s = ns
	}
	return s
}

func filterColumns(filter string) []string {
	var eq, other []string
	seen := map[string]bool{}
	for _, m := range filterColRe.FindAllStringSubmatch(normalizeFilter(filter), -1) {
		col, op := m[1], m[2]
		lc := strings.ToLower(col)
		if filterStopWords[lc] || seen[lc] {
			continue
		}
		seen[lc] = true
		if op == "=" {
			eq = append(eq, col)
		} else {
			other = append(other, col)
		}
	}
	return append(eq, other...)
}

var qualColRe = regexp.MustCompile(`([a-zA-Z_][\w$]*)\.([a-zA-Z_][\w$]*)`)

var sortDirRe = regexp.MustCompile(`(?i)\s+(asc|desc|nulls\s+(first|last)|using\s+\S+)\b`)

type qualCol struct{ qual, col string }

func condColumns(cond string) []qualCol {
	cond = castRe.ReplaceAllString(cond, "")
	var out []qualCol
	seen := map[string]bool{}
	for _, m := range qualColRe.FindAllStringSubmatch(cond, -1) {
		qc := qualCol{strings.ToLower(m[1]), m[2]}
		k := qc.qual + "." + strings.ToLower(qc.col)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, qc)
	}
	return out
}

func resolveSeqRel(aliases map[string]*scanRel, qual string) (*scanRel, bool) {
	rel, ok := aliases[strings.ToLower(qual)]
	if !ok || rel == nil || !rel.seq {
		return nil, false
	}
	return rel, true
}

// Equality keys come first so a btree scan can still use one trailing range or LIKE predicate.
func filterIndexCols(filter string) []string {
	cands := filterColumns(filter)
	if len(cands) == 0 {
		return nil
	}
	eq, rest := splitEqRange(filter)
	if len(eq) == 0 {
		return cands[:1]
	}
	cols := append([]string{}, eq...)
	if len(rest) > 0 {
		cols = append(cols, rest[0])
	}
	return cols
}

func splitEqRange(filter string) (eq, other []string) {
	seen := map[string]bool{}
	for _, m := range filterColRe.FindAllStringSubmatch(normalizeFilter(filter), -1) {
		col, op := m[1], m[2]
		lc := strings.ToLower(col)
		if filterStopWords[lc] || seen[lc] {
			continue
		}
		seen[lc] = true
		if op == "=" {
			eq = append(eq, col)
		} else {
			other = append(other, col)
		}
	}
	return eq, other
}

// CollectProposals considers filters, joins, sorts and grouping across the plan.
func CollectProposals(root *explain.Node) []Proposal {
	aliases := map[string]*scanRel{}
	collectScanAliases(root, aliases)
	var props []Proposal
	seen := map[string]bool{}
	add := func(p Proposal) {
		if len(p.Cols) == 0 {
			return
		}
		if seen[p.key()] {
			return
		}
		seen[p.key()] = true
		props = append(props, p)
	}
	var walk func(n *explain.Node)
	walk = func(n *explain.Node) {
		if n.NodeType == "Seq Scan" && n.RelationName != "" && strings.TrimSpace(n.Filter) != "" {
			if cols := filterIndexCols(n.Filter); len(cols) > 0 {
				conf := "high"
				if len(cols) > 1 {
					conf = "medium" // The selectivity of additional keys is unknown.
				}
				leadLike := patternColumns(n.Filter)[strings.ToLower(cols[0])]
				add(Proposal{Schema: n.Schema, Table: n.RelationName, Cols: cols, Kind: "filter", Confidence: conf,
					Evidence: fmt.Sprintf("seq scan on %s filters on %s", n.RelationName, strings.Join(cols, ", ")),
					LikeLead: leadLike})
			}
		}
		for _, cond := range []string{n.HashCond, n.MergeCond, n.IndexCond, n.JoinFilter} {
			if strings.TrimSpace(cond) == "" {
				continue
			}
			for _, qc := range condColumns(cond) {
				if rel, ok := resolveSeqRel(aliases, qc.qual); ok {
					add(Proposal{Schema: rel.schema, Table: rel.table, Cols: []string{qc.col}, Kind: "join", Confidence: "medium",
						Evidence: fmt.Sprintf("%s join probes %s.%s with a sequential scan", n.NodeType, qc.qual, qc.col)})
				}
			}
		}
		// A single index cannot order columns from different relations.
		if len(n.SortKey) > 0 {
			if rel, cols := singleRelKeyCols(aliases, n.SortKey); rel != nil {
				add(Proposal{Schema: rel.schema, Table: rel.table, Cols: cols, Kind: "sort", Confidence: "low",
					Evidence: fmt.Sprintf("sort on %s could use an index matching ORDER BY %s", rel.table, strings.Join(cols, ", "))})
			}
		}
		if len(n.GroupKey) > 0 {
			if rel, cols := singleRelKeyCols(aliases, n.GroupKey); rel != nil {
				add(Proposal{Schema: rel.schema, Table: rel.table, Cols: cols, Kind: "group", Confidence: "low",
					Evidence: fmt.Sprintf("grouping on %s could use an index on %s", rel.table, strings.Join(cols, ", "))})
			}
		}
		for i := range n.Plans {
			walk(&n.Plans[i])
		}
	}
	walk(root)
	return props
}

func isColPrefix(a, b []string) bool {
	if len(a) > len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

// DedupeOverlap drops candidates covered by a longer key on the same table.
func DedupeOverlap(props []Proposal) []Proposal {
	keep := make([]bool, len(props))
	for i := range props {
		keep[i] = true
	}
	for i := range props {
		if !keep[i] {
			continue
		}
		for j := range props {
			if i == j || !keep[j] {
				continue
			}
			if props[i].Schema == props[j].Schema && props[i].Table == props[j].Table &&
				len(props[i].Cols) < len(props[j].Cols) && isColPrefix(props[i].Cols, props[j].Cols) {
				keep[i] = false
				break
			}
		}
	}
	out := props[:0:0]
	for i, p := range props {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}

// CoveredByExisting reports whether the proposed columns
// form an ordered prefix of an existing index.
func CoveredByExisting(cols []string, existing [][]string) bool {
	for _, idx := range existing {
		if isColPrefix(cols, idx) {
			return true
		}
	}
	return false
}

var patternColRe = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)\s*(~~\*?)`)

func patternColumns(filter string) map[string]bool {
	out := map[string]bool{}
	for _, m := range patternColRe.FindAllStringSubmatch(normalizeFilter(filter), -1) {
		out[strings.ToLower(m[1])] = true
	}
	return out
}

func singleRelKeyCols(aliases map[string]*scanRel, keys []string) (*scanRel, []string) {
	var rel *scanRel
	var cols []string
	for _, k := range keys {
		k = sortDirRe.ReplaceAllString(k, "")
		k = strings.TrimSpace(k)
		m := qualColRe.FindStringSubmatch(k)
		if m == nil {
			return nil, nil
		}
		// A column inside an expression would require an expression index.
		if m[0] != k {
			return nil, nil
		}
		r, ok := resolveSeqRel(aliases, m[1])
		if !ok {
			return nil, nil
		}
		if rel == nil {
			rel = r
		} else if rel.table != r.table || rel.schema != r.schema {
			return nil, nil
		}
		cols = append(cols, m[2])
	}
	return rel, cols
}

// IndexColumnsSQL retrieves btree keys in index order for prefix comparisons. Partial or invalid
// indexes cannot establish coverage.
func IndexColumnsSQL(schema, table string) string {
	where := "t.relname = " + sqlLiteral(table)
	if schema != "" {
		where += " AND n.nspname = " + sqlLiteral(schema)
	}
	return `SELECT i.indexrelid::text AS idx, a.attname, k.ord
FROM pg_index i
JOIN pg_class t ON t.oid = i.indrelid
JOIN pg_namespace n ON n.oid = t.relnamespace
JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord) ON true
JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
WHERE ` + where + `
  AND i.indpred IS NULL AND i.indisvalid AND i.indisready AND k.attnum <> 0
ORDER BY i.indexrelid, k.ord`
}

// TableStatsSQL estimates row count and heap size.
func TableStatsSQL(schema, table string) string {
	where := "c.relname = " + sqlLiteral(table)
	if schema != "" {
		where += " AND n.nspname = " + sqlLiteral(schema)
	}
	return `SELECT c.reltuples::bigint AS est_rows,
       pg_relation_size(c.oid) AS heap_bytes,
       pg_size_pretty(pg_relation_size(c.oid)) AS heap_size
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE ` + where + ` AND c.relkind IN ('r','p')`
}

// ColumnStatsSQL looks up n_distinct for the leading key.
func ColumnStatsSQL(schema, table, col string) string {
	where := "tablename = " + sqlLiteral(table) + " AND attname = " + sqlLiteral(col)
	if schema != "" {
		where += " AND schemaname = " + sqlLiteral(schema)
	}
	return "SELECT n_distinct, null_frac FROM pg_stats WHERE " + where + " LIMIT 1"
}

// SelectivityNote interprets the leading column's cardinality estimate.
func SelectivityNote(nDistinct float64) string {
	switch {
	case nDistinct == 0:
		return ""
	case nDistinct < 0:
		// Negative n_distinct is a fraction of the row count; -1 means unique values.
		pct := -nDistinct * 100
		return fmt.Sprintf("leading column ~%.0f%% distinct (per pg_stats) — higher is more selective", pct)
	case nDistinct <= 10:
		return fmt.Sprintf("leading column has only ~%.0f distinct value(s) (per pg_stats) — LOW cardinality, a plain btree may not help; consider a partial index", nDistinct)
	default:
		return fmt.Sprintf("leading column ~%.0f distinct value(s) (per pg_stats)", nDistinct)
	}
}

// ParseIndexColumns groups catalog rows by index, preserving key order.
func ParseIndexColumns(rows [][]any) [][]string {
	order := []string{}
	byIdx := map[string][]string{}
	for _, row := range rows {
		if len(row) < 2 {
			continue
		}
		idx := cellStr(row[0])
		if _, ok := byIdx[idx]; !ok {
			order = append(order, idx)
		}
		byIdx[idx] = append(byIdx[idx], strings.ToLower(cellStr(row[1])))
	}
	out := make([][]string, 0, len(order))
	for _, idx := range order {
		out = append(out, byIdx[idx])
	}
	return out
}

// IndexDDL generates matching CREATE and DROP statements for a proposal.
func (p Proposal) IndexDDL() (suggest, rollback string) {
	rel := quoteIdentDDL(p.Table)
	if p.Schema != "" {
		rel = quoteIdentDDL(p.Schema) + "." + quoteIdentDDL(p.Table)
	}
	idx := quoteIdentDDL("idx_" + p.Table + "_" + strings.Join(p.Cols, "_"))
	quoted := make([]string, len(p.Cols))
	for i, c := range p.Cols {
		quoted[i] = quoteIdentDDL(c)
	}
	suggest = fmt.Sprintf("CREATE INDEX CONCURRENTLY %s ON %s (%s);", idx, rel, strings.Join(quoted, ", "))
	rollback = fmt.Sprintf("DROP INDEX CONCURRENTLY IF EXISTS %s;", idx)
	return suggest, rollback
}

// SharesLeadingColumn checks for overlap even when the full key is not covered.
func SharesLeadingColumn(cols []string, existing [][]string) bool {
	if len(cols) == 0 {
		return false
	}
	for _, idx := range existing {
		if len(idx) > 0 && strings.EqualFold(idx[0], cols[0]) {
			return true
		}
	}
	return false
}

// QuoteIdentDDL quotes identifiers for use in suggested DDL.
func QuoteIdentDDL(s string) string { return quoteIdentDDL(s) }
