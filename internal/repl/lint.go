package repl

import (
	"fmt"
	"strings"

	"terox/internal/complete"
	"terox/internal/diag"
	"terox/internal/ui"
)

func (r *REPL) doLint(raw string) error {
	query := strings.TrimSpace(rawTail(raw, 1))
	if query == "" {
		return fmt.Errorf("usage: \\lint <sql> — static pre-execution diagnostics (no DB)")
	}
	ds := diag.Analyze(query)
	// Static lint must not trigger a catalog load.
	r.catalogMu.Lock()
	rel := complete.LintRelations(query, r.catalog)
	r.catalogMu.Unlock()
	if len(ds) == 0 && len(rel) == 0 {
		r.output().Println("no static issues found (heuristic check — not a guarantee; run \\explain for a measured plan)")
		return nil
	}
	for _, ri := range rel {
		msg := fmt.Sprintf("  [error/high] %s %q not found in catalog", lintReason(ri.Reason), ri.Qualified())
		r.output().Println(ui.Danger.Render(msg))
		r.output().Printf("     fix:      check the name/schema, or reload the catalog (\\completion reload) if it changed\n")
	}
	for _, d := range ds {
		head := fmt.Sprintf("  [%s/%s] %s", d.Severity, d.Confidence, d.Message)
		switch d.Severity {
		case diag.Error:
			r.output().Println(ui.Danger.Render(head))
		default:
			r.output().Println(head)
		}
		if d.Evidence != "" {
			r.output().Printf("     evidence: %s\n", d.Evidence)
		}
		if d.Suggestion != "" {
			r.output().Printf("     fix:      %s\n", d.Suggestion)
		}
	}
	r.output().Println(ui.Dim.Render("static heuristics — not a substitute for EXPLAIN or actually running the query"))
	return nil
}

func lintReason(code string) string {
	switch code {
	case "unknown-schema":
		return "schema of"
	default:
		return "relation"
	}
}
