package migration

import (
	"regexp"
	"strings"

	"terox/internal/sqlsplit"
)

var (
	// Session advisory locks survive transaction boundaries; transaction locks do not.
	sessionAdvisoryLockRe = regexp.MustCompile(`(?is)\bpg_(try_)?advisory_(un)?lock\w*\s*\(`)
)

// SessionStateViolation explains which operation could leave state on a pooled connection. An
// empty string indicates no violation was detected.
func SessionStateViolation(script string) string {
	for _, stmt := range sqlsplit.Split(script) {
		if r := sessionStateViolationSingle(stmt); r != "" {
			return r
		}
	}
	return ""
}

const sessionStateAdvice = " It is session state that survives COMMIT and would leak to the next " +
	"client on the same pooled backend (PgBouncer transaction pooling). " +
	"Use a transaction-scoped form (e.g. SET LOCAL) in the body, or run the file " +
	"verbatim with \\i <file> where you own the session, role and timeouts."

func sessionStateViolationSingle(stmt string) string {
	clean := strings.ToLower(strings.TrimSpace(sqlsplit.Mask(stmt)))
	if clean == "" {
		return ""
	}
	for strings.HasPrefix(clean, "(") {
		clean = strings.TrimSpace(clean[1:])
	}
	words := strings.Fields(clean)
	if len(words) == 0 {
		return ""
	}
	first := trimWord(words[0])
	second := ""
	if len(words) > 1 {
		second = trimWord(words[1])
	}

	switch first {
	case "set":
		// SET LOCAL expires at the transaction boundary.
		switch second {
		case "local", "transaction", "constraints":
			return ""
		}
		name := second
		if name == "" || name == "=" {
			name = "session parameter"
		}
		return "refused: SET " + name + " is a session-level parameter." + sessionStateAdvice
	case "reset":
		return "refused: RESET " + second + " changes a session parameter." + sessionStateAdvice
	case "listen", "unlisten":
		return "refused: " + strings.ToUpper(first) + " binds to the backend session." + sessionStateAdvice
	case "prepare":
		// PREPARE TRANSACTION is two-phase commit, not a prepared statement.
		if second == "transaction" {
			return ""
		}
		return "refused: PREPARE creates a session prepared statement." + sessionStateAdvice
	case "deallocate":
		return "refused: DEALLOCATE manipulates session prepared statements." + sessionStateAdvice
	case "declare":
		return "refused: DECLARE … CURSOR creates a cursor bound to the session/transaction." + sessionStateAdvice
	case "discard":
		return "refused: DISCARD resets session state." + sessionStateAdvice
	case "create":
		if w := firstNonModifier(words[1:]); w == "temp" || w == "temporary" {
			return "refused: CREATE TEMP/TEMPORARY creates a temporary object bound to the backend session." + sessionStateAdvice
		}
	case "load":
		// LOAD affects the entire backend session.
		return "refused: LOAD loads a shared library into the backend session." + sessionStateAdvice
	}

	// Masking hides dollar-quoted bodies. Check the original procedural SQL, accepting false
	// positives rather than missing a session change.
	if first == "do" || first == "call" {
		raw := strings.ToLower(stmt)
		if sessionAdvisoryLockRe.MatchString(raw) {
			return "refused: a session-level advisory lock (pg_advisory_lock/…) inside a DO/CALL block is not released at transaction end." + sessionStateAdvice
		}
		if setConfigCallRe.MatchString(raw) {
			return "refused: set_config(...) inside a DO/CALL block can change a session parameter." + sessionStateAdvice
		}
	}

	// Advisory locks may occur inside expressions, not just at the start of SELECT.
	if sessionAdvisoryLockRe.MatchString(strings.ToLower(sqlsplit.MaskKeepQuoted(stmt))) {
		return "refused: a session-level advisory lock (pg_advisory_lock/…) is not released at transaction end." + sessionStateAdvice
	}
	return ""
}

func firstNonModifier(words []string) string {
	for _, w := range words {
		switch trimWord(w) {
		case "or", "replace", "global", "local":
			continue
		default:
			return trimWord(w)
		}
	}
	return ""
}

func trimWord(s string) string {
	return strings.TrimRight(s, ",;=()'\"")
}
