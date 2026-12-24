package guiapp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/store"
)

func fourteenthService(t *testing.T) *Service {
	t.Helper()
	if os.Getenv("TEROX_LIVE") == "" {
		t.Skip("local PostgreSQL required")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	file := filepath.Join(t.TempDir(), "config.yaml")
	err := os.WriteFile(file, []byte(`services:
  audit:
    storages:
      local:
        host_template: localhost
        db_template: shard_{p}
        port: 55432
        user: postgres
        password: secret
        sslmode: disable
        count: 3
      offline:
        host_template: localhost
        db_template: absent_terox_14
        port: 55432
        user: postgres
        sslmode: disable
`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.EnableWrite("audit", "local"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLiveFourteenthMigrationCancel(t *testing.T) {
	s := fourteenthService(t)
	req := MigrationPreviewRequest{Service: "audit", Storage: "local", Selector: "all", Name: "noop.sql", SQL: "select 42"}
	build := func() MigrationApplyRequest {
		t.Helper()
		stages, err := s.MigrationStages(req)
		if err != nil {
			t.Fatal(err)
		}
		return MigrationApplyRequest{Service: req.Service, Storage: req.Storage, Name: req.Name, Selector: req.Selector, SQL: req.SQL, PlanToken: stages.PlanToken, WriteMode: true, Confirmation: stages.Confirmation, RunID: "stage"}
	}
	apply := build()
	calls := 0
	result, err := s.ApplyMigration(t.Context(), apply, func(p QueryProgress) {
		calls++
		if p.RunID != "stage" || p.Done != calls || p.Total != 3 || p.Failed != 0 {
			t.Error(p)
		}
	})
	if err != nil || calls != 3 || result.Applied != 3 || !result.Completed {
		t.Fatal(result, calls, err)
	}
	retry := build()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.ApplyMigration(ctx, retry, nil); !errors.Is(err, context.Canceled) {
		t.Error("expected cancellation", err)
	}
	req.Resume = true
	stages, err := s.MigrationStages(req)
	if err != nil || len(stages.Skipped) != 3 || len(stages.Stages) != 0 {
		t.Fatal("cancelled restart lost previously committed stage", stages, err)
	}
}

func TestLiveFourteenthWriteProgress(t *testing.T) {
	s := fourteenthService(t)
	req := QueryRequest{Service: "audit", Storage: "local", Selector: "all", SQL: "update items.users set status=status where false", WriteMode: true, Confirmation: "apply", RunID: "progress"}
	_, finish, err := s.beginRun(t.Context(), "other", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Execute(t.Context(), req, nil); err == nil {
		t.Error("concurrent write allowed")
	}
	finish()
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if cancelled {
			cancel()
		}
		events := 0
		result, err := s.Execute(ctx, req, func(p QueryProgress) {
			events++
			if p.RunID != req.RunID || p.Done != events || p.Total != 3 || p.Shard == "" || p.Failed != 0 {
				t.Error(p)
			}
		})
		cancel()
		if err != nil || events != 3 || result.Cancelled != cancelled {
			t.Fatal(err, events, result)
		}
		for _, shard := range result.Shards {
			if (shard.State == "cancelled") != cancelled || shard.Affected != 0 {
				t.Fatal(shard)
			}
		}
	}
	// A genuine SQL error must still be counted, unlike a cancellation.
	req.Selector = "0"
	req.SQL = "update items.users set terox_missing_column = 1 where false"
	var last QueryProgress
	result, err := s.Execute(t.Context(), req, func(p QueryProgress) { last = p })
	if err != nil || result.Cancelled || last.Done != 1 || last.Failed != 1 ||
		len(result.Shards) != 1 || result.Shards[0].State != "error" || result.Shards[0].SQLState != "42703" {
		t.Fatal(err, last, result)
	}
}

func TestLiveFourteenthCatalog(t *testing.T) {
	s := fourteenthService(t)
	bad := CatalogRequest{Service: "audit", Storage: "offline", Selector: "0"}
	health, err := s.ShardHealth(bad)
	if err != nil || len(health) != 1 || health[0].OK || health[0].Error == "" {
		t.Fatal(health, err)
	}
	if _, err := s.WarmCatalog(bad); err == nil {
		t.Error("loaded unavailable catalog")
	}
	if _, err := s.Complete(CompletionRequest{CatalogRequest: bad, SQL: "select x"}); err == nil {
		t.Error("completed offline")
	}
	req := CatalogRequest{Service: "audit", Storage: "local", Selector: "0"}
	for _, sql := range []string{"select ", "select abs", "select * from pub", "select * from items.users where id is "} {
		c, err := s.Complete(CompletionRequest{CatalogRequest: req, SQL: sql, Cursor: len(sql)})
		if err != nil || len(c.Candidates) == 0 || len(c.Candidates) > 100 {
			t.Error(sql, len(c.Candidates), err)
		}
	}
	s.invalidateCatalogs()
	_, err = s.DatabaseTree(req)
	if err != nil {
		t.Fatal(err)
	}
}

func TestFourteenthInvalidRequests(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := testService(t, "5s")
	bad := CatalogRequest{Service: "missing", Storage: "none"}
	for i, fn := range []func() error{
		func() error { _, err := s.ShardHealth(bad); return err },
		func() error { _, err := s.WarmCatalog(bad); return err },
		func() error { _, err := s.RelationColumns(bad, "public", "test"); return err },
		func() error { _, err := s.DatabaseTree(bad); return err },
		func() error { _, err := s.PlanQuery(QueryRequest{Service: "missing"}); return err },
		func() error {
			_, err := s.PreviewCluster(ClusterRegistration{Service: "x", Storage: "s", FirstHost: "host1", LastHost: "other"})
			return err
		},
	} {
		if err := fn(); err == nil {
			t.Error(i)
		}
	}
	if err := s.EnableWrite("item", "prod_demo"); err != nil {
		t.Fatal(err)
	}
	if got := writeConfirmation("prod_demo", true, true); got != "unprotected" {
		t.Error(got)
	}
	base := MigrationApplyRequest{Service: "item", Storage: "prod_demo", Selector: "0", WriteMode: true, Name: "test.sql", SQL: "select 1", Confirmation: "prod_demo"}
	for _, tc := range []struct{ name, selector, sql, confirmation, want string }{
		{"", "0", "select 1", "prod_demo", "name"}, {"q.sql", "1000", "select 1", "prod_demo", "range"},
		{"q.sql", "0", "drop database cant", "prod_demo", "forbidden"}, {"q.sql", "0", "select 1", "wrong", "confirmation"},
	} {
		r := base
		r.Name, r.Selector, r.SQL, r.Confirmation = tc.name, tc.selector, tc.sql, tc.confirmation
		if _, err := s.ApplyMigration(t.Context(), r, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Error(tc, err)
		}
	}
	ledger, err := store.LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := ledger.Lock("item/prod_demo", base.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := s.ApplyMigration(t.Context(), base, nil); err == nil {
		t.Fatal("concurrent apply")
	}
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", blocked)
	for i, fn := range []func() error{
		func() error { _, err := s.SavedQueries(); return err },
		func() error { return s.SaveQuery("s", "select 1", "") },
		func() error { return s.DeleteSavedQuery("s", "select 1") },
		func() error { _, err := s.ApplyMigration(t.Context(), base, nil); return err },
		func() error { _, err := s.RunTool(ToolRequest{Command: `\statements`}); return err },
	} {
		if err := fn(); err == nil {
			t.Error(i)
		}
	}
}
