package repl

import (
	"fmt"

	"terox/internal/migration"
	"terox/internal/ui"
)

func (r *REPL) printMigrationLint(content string) int {
	findings := migration.Lint(content)
	if len(findings) == 0 {
		r.output().Println(ui.Dim.Render("migration lint: no risky online-migration patterns (heuristic, no DB)"))
		return 0
	}
	r.output().Println(ui.Service.Render("migration lint:"))
	for _, f := range findings {
		head := fmt.Sprintf("  [%s] %s — %s", f.Severity, f.Stmt, f.Message)
		if f.Severity == "warning" {
			r.output().Println(ui.Danger.Render(head))
		} else {
			r.output().Println(head)
		}
		r.output().Printf("     fix: %s\n", f.Hint)
	}
	r.output().Println(ui.Dim.Render("static heuristics — not a substitute for testing the migration"))
	return len(findings)
}
