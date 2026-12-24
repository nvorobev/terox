package safety

import (
	"strings"

	"terox/internal/sqlsplit"
)

// RiskLevel estimates the effects of SQL for warnings and execution policy. It is not a security
// boundary: PostgreSQL privileges and READ ONLY transactions enforce access.
type RiskLevel int

const (
	RiskReadOnly RiskLevel = iota
	// RiskVolatileSideEffect covers read-shaped statements that can still change state.
	RiskVolatileSideEffect
	RiskWrite
	// RiskUnknown means the statement cannot be classified as read-only.
	RiskUnknown
	// RiskUnqualifiedWrite flags potentially unbounded changes.
	RiskUnqualifiedWrite
)

func (r RiskLevel) String() string {
	switch r {
	case RiskReadOnly:
		return "read-only"
	case RiskVolatileSideEffect:
		return "volatile-side-effect"
	case RiskWrite:
		return "write"
	case RiskUnknown:
		return "unknown"
	case RiskUnqualifiedWrite:
		return "unqualified-write"
	default:
		return "unknown"
	}
}

// Decision describes the highest risk found and the reasons for it.
type Decision struct {
	Level       RiskLevel
	Write       bool
	Unqualified bool
	Reasons     []string
}

// Classify evaluates all statements in a script, retaining the most restrictive decision.
func Classify(sql string) Decision {
	level, reasons := riskLevel(sql)
	return Decision{
		Level:       level,
		Write:       IsWrite(sql),
		Unqualified: AnyUnqualifiedWrite(sql),
		Reasons:     reasons,
	}
}

func riskLevel(sql string) (RiskLevel, []string) {
	stmts := sqlsplit.Split(sql)
	if len(stmts) == 0 {
		stmts = []string{sql}
	}
	level := RiskReadOnly
	var reasons []string
	for _, s := range stmts {
		l, rs := classifyOne(s)
		if l > level {
			level = l
		}
		reasons = append(reasons, rs...)
	}
	return level, reasons
}

func classifyOne(s string) (RiskLevel, []string) {
	clean := sanitize(s)
	if clean == "" {
		return RiskReadOnly, nil
	}
	for strings.HasPrefix(clean, "(") {
		clean = strings.TrimSpace(clean[1:])
	}
	if !isWriteSingle(s) {
		if fn := sideEffectMatch(s, clean); fn != "" {
			return RiskVolatileSideEffect, []string{"calls volatile side-effecting function " + fn + "() — a read-only transaction does NOT block it"}
		}
		return RiskReadOnly, nil
	}
	first := leadingWord.FindString(clean)
	if IsUnqualifiedWrite(s) {
		switch first {
		case "truncate":
			return RiskUnqualifiedWrite, []string{"TRUNCATE removes ALL rows"}
		default:
			return RiskUnqualifiedWrite, []string{first + " affects ALL rows — no top-level WHERE"}
		}
	}
	if fn := sideEffectMatch(s, clean); fn != "" {
		return RiskVolatileSideEffect, []string{"calls volatile side-effecting function " + fn + "() — a read-only transaction does NOT block it"}
	}
	if first == "" {
		return RiskUnknown, []string{"statement is not provably read-only"}
	}
	if writeKeywords[first] || first == "with" || first == "select" || first == "explain" || first == "merge" {
		return RiskWrite, []string{first + " modifies data or schema"}
	}
	return RiskUnknown, []string{first + " is not provably read-only — treated as a potential write"}
}

func sideEffectMatch(raw, clean string) string {
	if m := sideEffectRe.FindString(clean); m != "" {
		return trimFnName(m)
	}
	if m := sideEffectRe.FindString(strings.ToLower(sqlsplit.MaskKeepQuoted(raw))); m != "" {
		return trimFnName(m)
	}
	return ""
}

func trimFnName(m string) string {
	m = strings.TrimSpace(m)
	m = strings.TrimSuffix(m, "(")
	return strings.TrimSpace(m)
}
