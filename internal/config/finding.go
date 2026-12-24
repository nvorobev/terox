package config

// Severity determines whether a preflight finding blocks execution.
type Severity int

const (
	SeverityWarning Severity = iota
	SeverityError
)

func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	default:
		return "unknown"
	}
}

// Finding carries a stable machine-readable code and a human-readable diagnostic.
type Finding struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Path     string   `json:"path,omitempty"`
	Message  string   `json:"message"`
}

// IsError reports whether the finding blocks execution.
func (f Finding) IsError() bool { return f.Severity == SeverityError }

func splitFindings(fs []Finding) (errs, warns []string) {
	for _, f := range fs {
		if f.IsError() {
			errs = append(errs, f.Message)
		} else {
			warns = append(warns, f.Message)
		}
	}
	return errs, warns
}
