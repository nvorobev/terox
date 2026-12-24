package main

import (
	"os"
	"strings"
	"testing"

	"terox/internal/guiapp"
)

func TestLiveEleventhDesktop(t *testing.T) {
	a := testDesktopApp(t)
	req := guiapp.CatalogRequest{Service: "audit", Storage: "local", Selector: "all"}
	t.Run("catalog", func(t *testing.T) {
		if status, err := a.WarmCatalog(req); err != nil || !status.Ready {
			t.Fatal(err, status)
		}
		tree, err := a.DatabaseTree(req)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, s := range tree.Schemas {
			for _, r := range s.Relations {
				if r.Kind == "i" || r.Kind == "S" {
					t.Error("non-table offered for browsing", r.Name)
				}
				if s.Name == "items" && r.Name == "users" {
					found = true
				}
			}
		}
		if !found {
			t.Fatal("users missing")
		}
		if cols, err := a.RelationColumns(req, "items", "users"); err != nil || len(cols) < 2 {
			t.Fatal(cols, err)
		}
		if ddl, err := a.TableDDL(req, "items", "users"); err != nil || len(ddl) != 3 {
			t.Fatal(ddl, err)
		}
		if _, err := a.ForeignKeys(req, "items", "users"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("commands", func(t *testing.T) {
		if c, e := a.Capabilities(); e != nil || len(c) == 0 {
			t.Fatal(e)
		}
		if s, e := a.ShardHealth(req); e != nil || len(s) != 3 {
			t.Fatal(e, s)
		}
		if c, e := a.CompleteCommand(guiapp.CommandCompletionRequest{CatalogRequest: req, Line: `\act`, Cursor: 4}); e != nil || len(c.Suffixes) == 0 {
			t.Fatal(e, c)
		}
		if c, e := a.CompleteSQL(guiapp.CompletionRequest{CatalogRequest: req, SQL: "sel", Cursor: 3}); e != nil || len(c.Candidates) == 0 {
			t.Fatal(e, c)
		}
		if d, e := a.DiagnoseSQL(guiapp.DiagnoseRequest{CatalogRequest: req, Statements: []string{"delete from items.users"}}); e != nil || len(d) != 1 || len(d[0]) == 0 {
			t.Fatal(e, d)
		}
		if _, e := a.History("audit", 5); e != nil {
			t.Fatal(e)
		}
		for _, cmd := range []string{`\locks`, `\blockers`, `\activity --all`, `\longtx 30s`, `\sizes 1`, `\ping`} {
			res, err := a.RunTool(guiapp.ToolRequest{Service: req.Service, Storage: req.Storage, Selector: "all", Command: cmd})
			if err != nil || strings.TrimSpace(res.Text) == "" {
				t.Error(cmd, err)
			}
		}
	})
	t.Run("settings", func(t *testing.T) {
		settings, err := a.Settings()
		if err != nil {
			t.Fatal(err)
		}
		settings.MaxRows = 17
		if res, err := a.UpdateSettings(guiapp.SettingsUpdateRequest{RuntimeSettings: settings}); err != nil || res.Settings.MaxRows != 17 {
			t.Fatal(err, res)
		}
		if err := a.EnableWrite("audit", "local"); err != nil {
			t.Fatal(err)
		}
		a.DisableWrite("audit", "local")
		if a.CancelQuery("missing") {
			t.Fatal("cancelled missing run")
		}
		if _, err := a.Execute(guiapp.QueryRequest{}); err == nil {
			t.Fatal("empty request")
		}
		if _, err := a.GuardedCommand(guiapp.GuardedCommandRequest{}); err == nil {
			t.Fatal("empty operation")
		}
	})
	t.Run("migration", func(t *testing.T) {
		m := guiapp.MigrationPreviewRequest{Service: req.Service, Storage: req.Storage, Selector: req.Selector, Name: "audit_11.sql", SQL: "create table eleventh_preview(id int)", Canary: true, Batch: 1}
		if _, err := a.MigrationStages(m); err != nil {
			t.Fatal(err)
		}
		if _, err := a.PreviewMigration(m); err != nil {
			t.Fatal(err)
		}
		if _, err := a.ImpactPreview(guiapp.QueryRequest{Service: req.Service, Storage: req.Storage, Selector: req.Selector, SQL: "delete from items.users where id=42"}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestLiveEleventhPartialDesktop(t *testing.T) {
	a := testDesktopApp(t)
	path := os.Getenv("TEROX_CONFIG")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The fourth shard intentionally does not exist on the disposable server.
	if err = os.WriteFile(path, []byte(strings.Replace(string(data), "count: 3", "count: 4", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.ReloadConfig(); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{`\ping`, `\sizes 1`, `\doctor --all`} {
		req := guiapp.ToolRequest{Service: "audit", Storage: "local", Selector: "all", Command: cmd}
		res, err := a.RunTool(req)
		if err != nil || len(res.Blocks) < 2 || !strings.Contains(res.Blocks[0].Text, "Неполный результат") || !strings.Contains(res.Text, "shard_3") {
			t.Error(cmd, err, res.Text)
		}
		req.Selector = "3"
		if _, err := a.RunTool(req); err == nil {
			t.Error(cmd, "total failure not reported")
		}
	}
}
