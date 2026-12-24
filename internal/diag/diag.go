// Package diag checks SQL text without executing it or consulting the database.
package diag

import (
	"regexp"
	"strings"

	"terox/internal/safety"
	"terox/internal/sqlsplit"
)

// Severity indicates how serious a diagnostic is.
type Severity int

const (
	Info Severity = iota
	Warning
	Error
)

func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	default:
		return "info"
	}
}

// Diagnostic locates a finding by byte offsets in the original SQL. Confidence expresses the
// reliability of the heuristic.
type Diagnostic struct {
	Code       string
	Severity   Severity
	Start, End int
	Message    string
	Evidence   string
	Suggestion string
	Confidence string
}

var (
	reUpdateDelete = regexp.MustCompile(`(?i)\b(update|delete\s+from|truncate)\b`)
	reLimit        = regexp.MustCompile(`(?i)\blimit\b`)
	reOrderBy      = regexp.MustCompile(`(?i)\border\s+by\b`)
	reNotIn        = regexp.MustCompile(`(?i)\bnot\s+in\s*\(`)
	reSelectStar   = regexp.MustCompile(`(?i)\bselect\s+\*`)
	reFrom         = regexp.MustCompile(`(?i)\bfrom\b`)
	reWhere        = regexp.MustCompile(`(?i)\bwhere\b`)
	reJoin         = regexp.MustCompile(`(?i)\bjoin\b`)
	reSubselect    = regexp.MustCompile(`(?i)\bnot\s+in\s*\(\s*select\b`)
)

// Analyze returns findings in source order. Locations use byte offsets in the original SQL.
func Analyze(sql string) []Diagnostic {
	var out []Diagnostic
	masked := sqlsplit.Mask(sql) // Masking preserves byte offsets for editor highlights.

	if stmts := sqlsplit.Split(sql); len(stmts) > 1 {
		out = append(out, Diagnostic{
			Code: "multi-statement", Severity: Info, Start: 0, End: 0,
			Message:    "input contains multiple statements",
			Evidence:   "found " + itoa(len(stmts)) + " top-level statements",
			Suggestion: "run them one at a time if you expected a single result set",
			Confidence: "high",
		})
	}

	if safety.AnyUnqualifiedWrite(sql) {
		// Highlight the offending statement rather than the first write in the script.
		s, e := 0, 0
		for _, rg := range stmtRanges(masked) {
			if !safety.IsUnqualifiedWrite(sql[rg[0]:rg[1]]) {
				continue
			}
			if loc := reUpdateDelete.FindStringIndex(masked[rg[0]:rg[1]]); loc != nil {
				s, e = rg[0]+loc[0], rg[0]+loc[1]
			}
			break
		}
		out = append(out, Diagnostic{
			Code: "unqualified-write", Severity: Error, Start: s, End: e,
			Message:    "statement modifies ALL rows (no top-level WHERE)",
			Evidence:   "UPDATE/DELETE without WHERE, or TRUNCATE",
			Suggestion: "add a WHERE clause, or confirm you intend to affect every row",
			Confidence: "high",
		})
	}

	for _, rg := range stmtRanges(masked) {
		seg := masked[rg[0]:rg[1]]
		loc := topLevelMatch(seg, reLimit)
		if loc == nil {
			continue
		}
		if topLevelMatch(seg, reOrderBy) != nil {
			continue
		}
		out = append(out, Diagnostic{
			Code: "limit-without-order-by", Severity: Warning, Start: rg[0] + loc[0], End: rg[0] + loc[1],
			Message:    "LIMIT without ORDER BY returns an arbitrary (non-deterministic) subset",
			Evidence:   "no top-level ORDER BY accompanies the LIMIT",
			Suggestion: "add ORDER BY for a stable result, or confirm any subset is acceptable",
			Confidence: "medium",
		})
	}

	// A NULL returned by the subquery can make NOT IN evaluate to unknown.
	if loc := reNotIn.FindStringIndex(masked); loc != nil {
		conf, msg := "low", "NOT IN with a nullable right-hand side has surprising NULL semantics"
		if reSubselect.MatchString(masked) {
			conf = "medium"
			msg = "NOT IN (subquery): a single NULL from the subquery makes the whole predicate return no rows"
		}
		out = append(out, Diagnostic{
			Code: "not-in-nullable", Severity: Warning, Start: loc[0], End: loc[1],
			Message:    msg,
			Evidence:   "NOT IN (...)",
			Suggestion: "prefer NOT EXISTS (or filter NULLs) when the column/subquery can be NULL",
			Confidence: conf,
		})
	}

	if loc := reSelectStar.FindStringIndex(masked); loc != nil {
		out = append(out, Diagnostic{
			Code: "select-star", Severity: Info, Start: loc[0], End: loc[1],
			Message:    "SELECT * fetches every column and is fragile to schema changes",
			Evidence:   "leading SELECT *",
			Suggestion: "list the columns you need",
			Confidence: "low",
		})
	}

	for _, rg := range stmtRanges(masked) {
		seg := masked[rg[0]:rg[1]]
		loc := reFrom.FindStringIndex(seg)
		if loc == nil {
			continue
		}
		if commaBeforeClause(seg[loc[1]:]) && !reWhere.MatchString(seg) && !reJoin.MatchString(seg) {
			out = append(out, Diagnostic{
				Code: "cartesian-product", Severity: Warning, Start: rg[0] + loc[0], End: rg[0] + loc[1],
				Message:    "comma-separated FROM tables with no WHERE/JOIN condition — likely a Cartesian product",
				Evidence:   "FROM a, b … without a join condition",
				Suggestion: "add a join condition (WHERE a.x = b.y or an explicit JOIN ... ON)",
				Confidence: "medium",
			})
			break
		}
	}

	return out
}

// Masked semicolons cannot split a literal or a comment,
// and offsets still refer to the original SQL.
func stmtRanges(masked string) [][2]int {
	var ranges [][2]int
	start := 0
	for i := 0; i < len(masked); i++ {
		if masked[i] == ';' {
			ranges = append(ranges, [2]int{start, i})
			start = i + 1
		}
	}
	if start < len(masked) {
		ranges = append(ranges, [2]int{start, len(masked)})
	}
	return ranges
}

func topLevelMatch(seg string, re *regexp.Regexp) []int {
	for _, loc := range re.FindAllStringIndex(seg, -1) {
		if parenDepthAt(seg, loc[0]) == 0 {
			return loc
		}
	}
	return nil
}

func parenDepthAt(seg string, idx int) int {
	depth := 0
	for i := 0; i < idx && i < len(seg); i++ {
		switch seg[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
	}
	return depth
}

func commaBeforeClause(fromTail string) bool {
	depth := 0
	low := strings.ToLower(fromTail)
	for i := 0; i < len(low); i++ {
		switch low[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				return true
			}
		}
		if depth == 0 {
			for _, kw := range []string{"where", "group", "order", "having", "limit", "union"} {
				if strings.HasPrefix(low[i:], kw) && isWordBoundary(low, i, len(kw)) {
					return false
				}
			}
		}
	}
	return false
}

func isWordBoundary(s string, i, n int) bool {
	if i > 0 && isWordByte(s[i-1]) {
		return false
	}
	if i+n < len(s) && isWordByte(s[i+n]) {
		return false
	}
	return true
}

func isWordByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
