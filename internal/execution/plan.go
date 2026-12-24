package execution

import (
	"terox/internal/migration"
	"terox/internal/safety"
)

// Refusal codes let callers distinguish policy failures without parsing messages.
const (
	RefuseReadOnly     = "read-only"
	RefuseTxControl    = "tx-control"
	RefuseSessionState = "session-state"
)

// Refusal explains why a statement was rejected before execution.
type Refusal struct {
	Code    string
	Message string
}

// Request combines one statement with its execution settings.
type Request struct {
	SQL       string
	WriteMode bool
}

// Plan records the execution decision, including refusals and nonblocking warnings.
type Plan struct {
	Decision safety.Decision
	IsWrite  bool
	Refusal  *Refusal
	Warnings []string
}

// Refused reports whether execution is blocked.
func (p Plan) Refused() bool { return p.Refusal != nil }

// Planner applies the same execution policy to interactive and scripted requests.
type Planner struct{}

// Plan evaluates one request without executing SQL.
func (Planner) Plan(req Request) Plan {
	d := safety.Classify(req.SQL)
	p := Plan{Decision: d, IsWrite: d.Write}
	if !d.Write {
		return p
	}
	if !req.WriteMode {
		p.Refusal = &Refusal{
			Code:    RefuseReadOnly,
			Message: "read-only mode: this looks like a write. Enable with \\write on",
		}
		return p
	}
	// User transaction or role changes could override the migration wrapper.
	if migration.HasTxControl(req.SQL) {
		p.Refusal = &Refusal{
			Code:    RefuseTxControl,
			Message: "statement carries its own BEGIN/COMMIT/ROLLBACK or SET ROLE",
		}
		return p
	}
	// Session state survives COMMIT and can leak to the next pool user.
	if reason := migration.SessionStateViolation(req.SQL); reason != "" {
		p.Refusal = &Refusal{Code: RefuseSessionState, Message: reason}
		return p
	}
	// A SELECT can still call functions with side effects.
	if d.Level == safety.RiskVolatileSideEffect && len(d.Reasons) > 0 {
		p.Warnings = append(p.Warnings, d.Reasons...)
	}
	return p
}
