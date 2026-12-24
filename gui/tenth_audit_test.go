package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/guiapp"
	"terox/internal/repl"
)

func testDesktopApp(t *testing.T) *App {
	t.Helper()
	if os.Getenv("TEROX_LIVE") == "" {
		t.Skip("requires local PostgreSQL")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	t.Setenv("TEROX_CONFIG", path)
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.WriteFile(path, []byte(`services:
  audit:
    storages:
      local:
        host_template: localhost
        db_template: shard_{p}
        port: 55432
        user: postgres
        sslmode: disable
        count: 3
`), 0600); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	ctx := context.Background()
	a.startup(ctx)
	t.Cleanup(func() { a.shutdown(ctx) })
	if _, err := a.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	if shards, err := a.Shards("audit", "local"); err != nil || len(shards) != 3 {
		t.Fatal(shards, err)
	}
	return a
}

func TestLiveTenthDesktop(t *testing.T) {
	a := testDesktopApp(t)
	t.Run("plan", func(t *testing.T) {
		const sql = "select :n::int as answer"
		names, err := a.QueryParams(sql)
		if err != nil || len(names) != 1 || names[0] != "n" {
			t.Fatal(names, err)
		}
		bound, err := a.BindQuery(guiapp.BindQueryRequest{SQL: sql, Values: map[string]string{"n": "42"}})
		if err != nil || bound != "select 42::int as answer" {
			t.Fatal(bound, err)
		}
		q, err := a.PlanQuery(guiapp.QueryRequest{Service: "audit", Storage: "local", Selector: "all", SQL: bound})
		if err != nil || q.IsWrite || q.Refused {
			t.Fatal(q, err)
		}
		req := guiapp.ExplainRequest{Service: "audit", Storage: "local", Selector: "all", SQL: bound}
		plan, err := a.ExplainPlan(req)
		if err != nil || len(plan.Groups) != 1 || len(plan.Groups[0].Shards) != 3 {
			t.Fatal(plan, err)
		}
		group := plan.Groups[0]
		if err := a.SavePlanBaseline(repl.GUISaveBaselineRequest{Name: "answer", PlanJSON: group.PlanJSON, SQL: bound, Target: group.Representative}); err != nil {
			t.Fatal(err)
		}
		if list, err := a.PlanBaselines(); err != nil || len(list) != 1 || list[0].SQL != bound {
			t.Fatal(list, err)
		}
		req.Analyze = true
		if _, err := a.ExplainPlan(req); err == nil {
			t.Fatal("missing confirmation")
		}
		req.Confirmation = "execute"
		analyzed, err := a.ExplainPlan(req)
		if err != nil || !analyzed.Analyzed || analyzed.ShardCount != 1 {
			t.Fatal(analyzed, err)
		}
		cmp, err := a.ComparePlanBaseline("answer", analyzed.Groups[0].PlanJSON)
		if err != nil || cmp.Before.Analyzed || !cmp.After.Analyzed || cmp.Baseline.SQL != bound {
			t.Fatal(cmp, err)
		}
	})
	t.Run("tools", func(t *testing.T) {
		req := guiapp.ToolRequest{Service: "audit", Storage: "local", Selector: "all", Command: `\count items.users`}
		if res, err := a.RunTool(req); err != nil || !strings.Contains(res.Text, "TOTAL: 150") {
			t.Fatal(res.Text, err)
		}
		for _, cmd := range []string{`\count items.users true limit 0`, `\statements --db --calls`, `\explain --file missing`} {
			req.Command = cmd
			if res, err := a.RunTool(req); err == nil {
				t.Error(cmd, res.Text)
			}
		}
	})
	t.Run("quickID", func(t *testing.T) {
		for _, cmd := range []string{`\find "items"."users" 42`, `\count items.users 42`} {
			res, err := a.RunTool(guiapp.ToolRequest{Service: "audit", Storage: "local", Selector: "all", Command: cmd})
			if err != nil || !strings.Contains(res.Text, "shard_2") {
				t.Fatal(cmd, res.Text, err)
			}
			if strings.HasPrefix(cmd, `\count`) && !strings.Contains(res.Text, "TOTAL: 3") {
				t.Fatal(res.Text)
			}
		}
	})
	t.Run("reload", func(t *testing.T) {
		if err := a.SaveQuery("answer", "select :n", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := a.ReloadConfig(); err != nil {
			t.Fatal(err)
		}
		if saved, err := a.SavedQueries(); err != nil || len(saved) != 1 {
			t.Fatal(saved, err)
		}
		if err := a.DeleteSavedQuery("answer", "select :n"); err != nil {
			t.Fatal(err)
		}
		if saved, err := a.SavedQueries(); err != nil || len(saved) != 0 {
			t.Fatal(saved, err)
		}
	})
}
