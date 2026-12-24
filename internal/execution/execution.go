// Package execution applies shared SQL risk and execution policies across interfaces.
package execution

import (
	"regexp"
	"strings"

	"terox/internal/safety"
	"terox/internal/sqlsplit"
)

// RiskLevel classifies potential effects, including writes hidden in read-shaped queries.
type RiskLevel = safety.RiskLevel

const (
	RiskReadOnly           = safety.RiskReadOnly
	RiskVolatileSideEffect = safety.RiskVolatileSideEffect
	RiskWrite              = safety.RiskWrite
	// Unknown statements cannot be assumed safe to read.
	RiskUnknown          = safety.RiskUnknown
	RiskUnqualifiedWrite = safety.RiskUnqualifiedWrite
)

// Decision pairs a statement's risk with the reasons for that classification.
type Decision = safety.Decision

// Classify evaluates SQL using the shared safety rules.
func Classify(sql string) Decision { return safety.Classify(sql) }

// IsWrite reports whether SQL may modify state.
func IsWrite(sql string) bool { return safety.IsWrite(sql) }

// AnyUnqualifiedWrite looks for writes without a qualifying condition anywhere in the script.
func AnyUnqualifiedWrite(script string) bool { return safety.AnyUnqualifiedWrite(script) }

var (
	selectLeadRe = regexp.MustCompile(`^(select|with|table|values)\b`)
	orderByRe    = regexp.MustCompile(`order\s+by\b`)
)

// LacksTopLevelOrderBy flags SELECT queries whose row order can invalidate positional quorum
// comparisons. Sorting inside a subquery or window does not order the final result.
func LacksTopLevelOrderBy(sql string) bool {
	clean := strings.TrimSpace(strings.ToLower(sqlsplit.Mask(sql)))
	for strings.HasPrefix(clean, "(") {
		clean = strings.TrimSpace(clean[1:])
	}
	if !selectLeadRe.MatchString(clean) {
		return false
	}
	return !orderByRe.MatchString(stripParenGroups(clean))
}

func stripParenGroups(s string) string {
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
