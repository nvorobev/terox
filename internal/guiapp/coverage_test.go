package guiapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"terox/internal/db"
)

func TestCoverageSettingsAndLifecycle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := testService(t, "5s")
	settings, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	cases := []func(*RuntimeSettings){
		func(r *RuntimeSettings) { r.StatementTimeout = " " },
		func(r *RuntimeSettings) { r.QueryTimeout = "no" },
		func(r *RuntimeSettings) { r.QueryTimeout = "0s" },
		func(r *RuntimeSettings) { r.MigrationTimeout = "-2s" },
		func(r *RuntimeSettings) { r.MaxRows = -1 },
		func(r *RuntimeSettings) { r.FanoutConcurrency = -1 },
		func(r *RuntimeSettings) { r.FanoutMode = "no" },
		func(r *RuntimeSettings) { r.WriteErrorMode = "no" },
	}
	for i, change := range cases {
		next := settings
		change(&next)
		if _, err := s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: next}); err == nil {
			t.Errorf("%d accepted", i)
		}
		if got, err := s.Settings(); err != nil || got != settings {
			t.Fatal(got, err)
		}
	}
	if _, err := s.Shards("missing", "storage"); err == nil {
		t.Error("unknown service")
	}
	if all, err := s.Shards("item", "prod_demo"); err != nil || len(all) != 4 || all[3].Database != "shard_3" {
		t.Fatal(all, err)
	}
	if len(s.Capabilities()) == 0 || len(s.QueryParams("select :q::int, :q")) != 1 {
		t.Fatal("missing API results")
	}
	if err := s.SaveQuery("", "select 1", ""); err == nil {
		t.Fatal("empty name")
	}
	if _, err := s.History("", 5); err == nil {
		t.Fatal("missing service")
	}
	if history, err := s.History("item", 5); err != nil || len(history) > 0 {
		t.Fatal(history, err)
	}
	req := ClusterRegistration{Service: "item", Storage: "new", FirstHost: "localhost", Database: "postgres", User: "reader", SSLMode: "disable", Port: 5432, Confirmation: "add"}
	if p, err := s.PreviewCluster(req); err != nil || p.Count != 1 {
		t.Fatal(p, err)
	}
	for _, change := range []func(*ClusterRegistration){
		func(r *ClusterRegistration) { r.Service = "" },
		func(r *ClusterRegistration) { r.Port = 65536 },
		func(r *ClusterRegistration) { r.FirstHost = "db02"; r.LastHost = "db03" },
		func(r *ClusterRegistration) { r.Confirmation = "" },
		func(r *ClusterRegistration) { r.SSLMode = "wrong" },
		func(r *ClusterRegistration) { r.Storage = "prod_demo" },
	} {
		invalid := req
		change(&invalid)
		if _, err := s.AddCluster(invalid); err == nil {
			t.Fatal("invalid cluster accepted")
		}
	}
	_, finish, err := s.beginRun(t.Context(), "coverage", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err == nil {
		t.Error("changed settings mid-run")
	}
	if _, err := s.AddCluster(req); err == nil {
		t.Error("changed cluster mid-run")
	}
	finish()
	settings.WriteErrorMode = "continue"
	settings.MigrationTimeout = ""
	if got, err := s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil || got.Settings.WriteErrorMode != "continue" {
		t.Fatal(got, err)
	}
	s.Close()
	if len(s.Bootstrap().Services) != 0 {
		t.Error("closed service retained credentials")
	}
	if _, err := s.AddCluster(req); err == nil {
		t.Error("configuration changed after close")
	}
	if _, err := s.Reload(); err == nil {
		t.Error("reload revived closed service")
		s.Close()
	}
	for i, call := range []func() error{
		func() error { _, err := s.Shards("item", "prod_demo"); return err },
		func() error { _, err := s.Settings(); return err },
		func() error { _, err := s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); return err },
		func() error { _, err := s.ShardHealth(CatalogRequest{}); return err },
		func() error { _, err := s.PlanQuery(QueryRequest{SQL: "select 1"}); return err },
		func() error { _, err := s.RunTool(ToolRequest{}); return err },
		func() error { _, err := s.GuardedCommand(GuardedCommandRequest{}); return err },
		func() error { _, err := s.ExplainPlan(t.Context(), ExplainRequest{}); return err },
		func() error { _, err := s.CompleteCommand(CommandCompletionRequest{}); return err },
		func() error { return s.EnableWrite("item", "prod_demo") },
	} {
		if err := call(); err == nil {
			t.Errorf("operation %d accepted after close", i)
		}
	}
}
func TestCoveragePartialProgress(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status string
	}{{context.Canceled, "cancelled"}, {errors.New("bad"), "error"}, {nil, "ok"}} {
		st, cols, rows := partialShard(db.ShardResult{Err: tc.err})
		if st.State != tc.status || cols != nil || rows != nil {
			t.Fatal(st)
		}
	}
	r := &db.Result{Columns: []string{"n"}, Rows: make([][]any, partialRowLimit+1)}
	if _, cols, rows := partialShard(db.ShardResult{Result: r}); cols != nil || rows != nil {
		t.Fatal("not a select")
	}
	r.IsSelect = true
	st, cols, rows := partialShard(db.ShardResult{Result: r})
	if len(rows) != partialRowLimit || st.Rows != partialRowLimit+1 || len(cols) != 1 {
		t.Fatal(st)
	}
}
func TestCoverageInvalidOperations(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	svc := testService(t, "20s")
	for _, q := range []QueryRequest{{}, {Service: "missing", SQL: "select 1"}} {
		if _, err := svc.Execute(t.Context(), q, nil); err == nil {
			t.Fatal("bad query")
		}
	}
	for _, req := range []MigrationApplyRequest{{}, {SQL: "select 1"}, {SQL: "select 1", Name: "missing.sql", Service: "none"}} {
		if _, err := svc.ApplyMigration(t.Context(), req, nil); err == nil {
			t.Fatal("bad migration")
		}
	}
	if _, err := svc.PreviewMigration(MigrationPreviewRequest{}); err == nil {
		t.Error("empty preview")
	}
	if _, err := svc.PreviewMigration(MigrationPreviewRequest{SQL: "select 1", Service: "missing"}); err == nil {
		t.Error("missing target")
	}
	for _, q := range []string{"vacuum; update x set a=2", "drop database bad"} {
		plan, err := svc.PlanQuery(QueryRequest{Service: "item", Storage: "prod_demo", Selector: "0", SQL: q, WriteMode: true})
		if err == nil && (!plan.Refused || strings.TrimSpace(plan.Refusal) == "") {
			t.Fatal(q, plan)
		}
	}
}

func TestLiveCoverageDesktopSessions(t *testing.T) {
	if os.Getenv("TEROX_LIVE") == "" {
		t.Skip("live fixture")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "audit.yaml")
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
      stats:
        host_template: localhost
        db_template: terox_test
        port: 5433
        user: postgres
        sslmode: disable
        count: 1
`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := CatalogRequest{Service: "audit", Storage: "local", Selector: "all"}
	q := QueryRequest{Service: req.Service, Storage: req.Storage, Selector: req.Selector, RunID: "stream", SQL: "select generate_series(1,210)"}
	_, finish, err := s.beginRun(t.Context(), q.RunID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Execute(t.Context(), q, nil); err == nil {
		t.Error("duplicate run accepted")
	}
	finish()
	var mu sync.Mutex
	events := map[string]QueryProgress{}
	answer, err := s.Execute(t.Context(), q, func(e QueryProgress) {
		mu.Lock()
		defer mu.Unlock()
		events[e.Shard] = e
	})
	if err != nil || len(events) != 3 || len(answer.Rows) != 630 || answer.Truncated || answer.Partial {
		t.Fatal(err, len(events), len(answer.Rows))
	}
	for label, e := range events {
		if e.Status == nil || e.Status.Rows != 210 || len(e.Rows) != partialRowLimit || e.Total != 3 || e.Failed != 0 || e.RunID != q.RunID {
			t.Error(label, e.Status, len(e.Rows))
		}
	}
	stats := ToolRequest{Service: "audit", Storage: "stats", Selector: "all", Command: `\statements snapshot`}
	for _, change := range []string{"reload", "settings", "register"} {
		for _, sql := range []string{"select * from items.us", "select * from items.users u where u.sta"} {
			c, err := s.Complete(CompletionRequest{CatalogRequest: req, SQL: sql, Cursor: 99999})
			if err != nil || len(c.Candidates) == 0 || c.ReplaceStart >= len(sql) {
				t.Fatal(sql, c, err)
			}
		}
		if c, err := s.CompleteCommand(CommandCompletionRequest{CatalogRequest: req, Line: `\cou`, Cursor: 4}); err != nil || len(c.Suffixes) == 0 {
			t.Fatal(c, err)
		}
		if result, err := s.RunTool(stats); err != nil {
			t.Fatal(result.Text, err)
		}
		oldTool, oldCompletion := s.toolSession, s.completeSession
		diff := stats
		diff.Command = `\statements diff`
		if result, err := s.RunTool(diff); err != nil || s.toolSession != oldTool || oldTool == nil || oldCompletion == nil || oldCompletion == oldTool {
			t.Fatal(result.Text, err)
		}
		switch change {
		case "reload":
			_, err = s.Reload()
		case "settings":
			settings, e := s.Settings()
			if e != nil {
				t.Fatal(e)
			}
			settings.MaxRows = 777
			_, err = s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings})
		case "register":
			_, err = s.AddCluster(ClusterRegistration{Service: "audit", Storage: "another", FirstHost: "localhost", Database: "postgres", User: "postgres", SSLMode: "disable", Port: 55432, Confirmation: "add"})
		}
		if err != nil || s.toolSession != nil || s.completeSession != nil {
			t.Fatal(change, err, "stale sessions", s.toolSession != nil, s.completeSession != nil)
		}
		if _, err := s.RunTool(diff); err == nil {
			t.Fatal(change, "stale baseline after config change")
		}
	}
}

func TestCoverageDDLVariants(t *testing.T) {
	for _, tc := range []struct{ kind, persistence, expected string }{
		{"r", "u", "CREATE UNLOGGED TABLE t"}, {"r", "t", "CREATE TEMPORARY TABLE t"}, {"v", "p", "CREATE VIEW t AS\nSELECT 7;"}, {"m", "p", "CREATE MATERIALIZED VIEW t AS\nSELECT 7;"},
	} {
		sql, msg := buildDDL("t", [4][][]any{{{tc.kind, "SELECT 7;", "", "", "", tc.persistence}}, {{"id", "int", "true", "", "d", "", " (START WITH 10)"}}})
		if msg != "" || !strings.HasPrefix(sql, tc.expected) || tc.kind == "r" && !strings.Contains(sql, "GENERATED BY DEFAULT AS IDENTITY (START WITH 10) NOT NULL") {
			t.Fatal(sql, msg)
		}
	}
	parts := [4][][]any{{{"r", "", "", "DEFAULT", "", "p"}}, {{"id", "int", "true", "", "a", "", ""}, {"n", "int", "true", "5", "", "", ""}}, {{"inherited", "CHECK (n>0)", false}, {"local_check", "CHECK (n<10)", true}}}
	if sql, msg := buildDDL("child", parts); sql != "" || !strings.Contains(msg, "parent") {
		t.Fatal(sql, msg)
	}
	parts[0][0] = append(parts[0][0], "parent")
	sql, msg := buildDDL("child", parts)
	if msg != "" || !strings.Contains(sql, "PARTITION OF parent") || !strings.Contains(sql, "WITH OPTIONS DEFAULT 5 NOT NULL") || !strings.Contains(sql, "local_check") || strings.Contains(sql, "inherited") || strings.Contains(sql, "IDENTITY") {
		t.Fatal(sql, msg)
	}
}
