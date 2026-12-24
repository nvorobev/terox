package guiapp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"terox/internal/repl"
)

func TestFirstRegistrationAndPGDurations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.yaml")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Bootstrap().Services == nil {
		t.Fatal("missing service list")
	}
	preview, err := s.AddCluster(ClusterRegistration{Service: "test", Storage: "local", FirstHost: "pg-node001", LastHost: "pg-node002", Port: 5432, User: "test", Database: "test", SSLMode: "disable", Confirmation: "add"})
	if err != nil || preview.BackupPath != "" {
		t.Fatalf("%+v %v", preview, err)
	}
	settings, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"90s", "60s", "2min"} {
		settings.StatementTimeout = value
		settings.LockTimeout = value
		if _, err = s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings, Persist: true}); err != nil {
			t.Fatal(err)
		}
		boot, err := s.Reload()
		if err != nil || boot.StatementTimeout != value {
			t.Fatal(boot, err)
		}
	}
	before, _ := os.ReadFile(path)
	for _, invalid := range []string{"1m30s", "365d", "2147483648ms"} {
		bad := settings
		bad.StatementTimeout = invalid
		if _, err = s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: bad, Persist: true}); err == nil {
			t.Fatalf("accepted statement_timeout %s", invalid)
		}
		bad = settings
		bad.LockTimeout = invalid
		if _, err = s.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: bad, Persist: true}); err == nil {
			t.Fatalf("accepted lock_timeout %s", invalid)
		}
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) || s.Bootstrap().StatementTimeout != "2min" {
		t.Fatal("rejected settings published")
	}
	if err = os.WriteFile(path, []byte("services: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = New(path); err == nil {
		t.Fatal("invalid YAML treated as first run")
	}
}

func TestAllCatalogPathsGateInvalidConfig(t *testing.T) {
	svc := testService(t, "5m")
	n := -1
	svc.cfg.MaxRows = &n
	p := CatalogRequest{Service: "item", Storage: "prod_demo", Selector: "0"}
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "config error") {
			t.Fatalf("expected preflight, got %v", err)
		}
	}
	_, err := svc.ShardHealth(p)
	check(err)
	_, err = svc.WarmCatalog(p)
	check(err)
	_, err = svc.RelationColumns(p, "public", "t")
	check(err)
	_, err = svc.TableDDL(p, "public", "t")
	check(err)
	_, err = svc.ForeignKeys(p, "public", "t")
	check(err)
	_, err = svc.Complete(CompletionRequest{CatalogRequest: p})
	check(err)
	_, err = svc.ImpactPreview(QueryRequest{})
	check(err)
	if _, err = svc.Settings(); err != nil {
		t.Fatal(err)
	}
}

func checkDesktopRegression(t *testing.T, ctx context.Context, configPath, dsn string, admin *pgx.Conn) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	svc, err := New(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	tool := func(selector, command string) (ToolResponse, error) {
		return svc.RunTool(ToolRequest{Service: "gui_fixture", Storage: "local", Selector: selector, Command: command})
	}
	read := func(selector, sql string) QueryResponse {
		t.Helper()
		r, err := svc.Execute(ctx, QueryRequest{Service: "gui_fixture", Storage: "local", Selector: selector, SQL: sql}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range r.Shards {
			if s.State != "ok" {
				t.Fatal(s)
			}
		}
		return r
	}
	t.Run("plain_explain_and_guarded_analyze", func(t *testing.T) {
		sql := "select 1; select 1/0"
		if err := repl.Plan(svc.cfg, "gui_fixture/local/0", sql, false, io.Discard); err == nil || !strings.Contains(err.Error(), "one SQL") {
			t.Fatal(err)
		}
		if _, err := tool("0", "\\explain "+sql); err == nil {
			t.Fatal("multi-statement explain accepted")
		}
		if _, err := svc.Execute(ctx, QueryRequest{Service: "gui_fixture", Storage: "local", Selector: "0", SQL: sql}, nil); err == nil {
			t.Fatal("multi-statement read accepted")
		}
		opt := GuardedCommandRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Command: "\\explain analyze --all select 1", Confirmation: "execute"}
		result, err := svc.GuardedCommand(opt)
		if err != nil || strings.Contains(result.Text, "cancelled") || !strings.Contains(result.Text, "3 shards") {
			t.Fatal(result.Text, err)
		}
	})
	t.Run("preserve_target_and_json", func(t *testing.T) {
		res, err := tool("0..1", "\\find public.gui_items id=1")
		if err != nil || res.Selector != "" {
			t.Fatal(res, err)
		}
		res, err = tool("0..1", "\\find public.gui_items 1/(case when current_database()='gui_shard_1' then 0 else 1 end)=1")
		if err == nil || res.Selector != "" || !strings.Contains(res.Text, "gui_shard_1") {
			t.Fatal(res, err)
		}
		result := read("0", `select '{"id":9007199254740993}'::jsonb,9007199254740993::bigint, null::text,''::text,true`)
		if !strings.Contains(result.Rows[0][0].(string), "9007199254740993") || result.Rows[0][2] != nil || result.JSONKinds[0] != "jjssj" {
			t.Fatal(result)
		}
	})
	t.Run("timeout_isolation", func(t *testing.T) {
		ch := make(chan error, 1)
		go func() { _, e := tool("0", "\\count public.gui_items pg_sleep(0.25) is not null"); ch <- e }()
		var active bool
		for i := 0; i < 100 && !active; i++ {
			if err := admin.QueryRow(ctx, "select exists(select 1 from pg_stat_activity where datname='gui_shard_0' and state='active' and query like '%pg_sleep%')").Scan(&active); err != nil {
				t.Fatal(err)
			}
			if !active {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if !active {
			t.Fatal("count did not start")
		}
		original, err := svc.Settings()
		if err != nil {
			t.Fatal(err)
		}
		settings := original
		settings.StatementTimeout = "100ms"
		if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
			t.Fatal(err)
		}
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
		if v := read("1", "show statement_timeout").Rows[0][0]; v != "100ms" {
			t.Fatal(v)
		}
		if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: original}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("migration_revision_confirmation_and_catalog", func(t *testing.T) {
		if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
			t.Fatal(err)
		}
		defer svc.DisableWrite("gui_fixture", "local")
		req := MigrationApplyRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Name: "revision.sql", SQL: "create table public.gui_revision as select 41 as v", WriteMode: true, Confirmation: "apply"}
		p := CatalogRequest{Service: req.Service, Storage: req.Storage, Selector: "0"}
		before, err := svc.WarmCatalog(p)
		if err != nil {
			t.Fatal(err)
		}
		confirm := func() {
			stages, err := svc.MigrationStages(MigrationPreviewRequest{Service: req.Service, Storage: req.Storage, Selector: req.Selector, Name: req.Name, SQL: req.SQL, Canary: req.Canary, Batch: req.Batch, Resume: req.Resume, Force: req.Force})
			if err != nil {
				t.Fatal(err)
			}
			req.PlanToken = stages.PlanToken
		}
		apply := func() MigrationApplyResponse {
			t.Helper()
			confirm()
			r, err := svc.ApplyMigration(ctx, req, nil)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		confirm()
		req.Selector = "1"
		if _, err := svc.ApplyMigration(ctx, req, nil); err == nil || !strings.Contains(err.Error(), "plan changed") {
			t.Fatal(err)
		}
		req.Selector = "all"
		if _, err := svc.Reload(); err != nil {
			t.Fatal(err)
		}
		if err := svc.EnableWrite(req.Service, req.Storage); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ApplyMigration(ctx, req, nil); err == nil {
			t.Fatal("confirmation survived config reload")
		}
		before, err = svc.WarmCatalog(p)
		if err != nil {
			t.Fatal(err)
		}
		if r := apply(); r.Applied != 3 {
			t.Fatal(r)
		}
		after, err := svc.WarmCatalog(p)
		if err != nil || after.Relations <= before.Relations {
			t.Fatal(before, after, err)
		}
		req.SQL = "update public.gui_revision set v=42"
		req.Canary = true
		req.Force = true
		if r := apply(); r.Applied != 1 || r.Remaining != 2 || r.Completed {
			t.Fatal(r)
		}
		if _, err := svc.ApplyMigration(ctx, req, nil); err == nil {
			t.Fatal("stale ledger confirmation accepted")
		}
		// An independent CLI reader must see only the new canary.
		file := filepath.Join(t.TempDir(), req.Name)
		if err := os.WriteFile(file, []byte(req.SQL), 0600); err != nil {
			t.Fatal(err)
		}
		var preview strings.Builder
		if err := repl.MigratePreview(svc.cfg, "gui_fixture/local/all", file, repl.MigrateOptions{Resume: true}, &preview); err != nil || !strings.Contains(preview.String(), "2 pending, 1 skipped") {
			t.Fatal(err, preview.String())
		}
		req.Resume = true
		req.Canary = false
		req.Force = false
		if r := apply(); r.Applied != 2 || r.Skipped != 1 || !r.Completed {
			t.Fatal(r)
		}
		for _, row := range read("all", "select v from public.gui_revision").Rows {
			if row[1] != "42" {
				t.Fatal(row)
			}
		}
		req.SQL = "select 1/0"
		req.Canary = true
		req.Force = true
		req.Resume = false
		if r := apply(); r.Failed != 1 || r.Applied != 0 || r.Remaining != 3 || r.Completed {
			t.Fatal(r)
		}
	})
	t.Run("manual_catalog_refresh", func(t *testing.T) {
		req := CatalogRequest{Service: "gui_fixture", Storage: "local", Selector: "0"}
		before, err := svc.WarmCatalog(req)
		if err != nil {
			t.Fatal(err)
		}
		c, err := pgx.Connect(ctx, dsn+"gui_shard_0?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := c.Close(ctx); err != nil {
				t.Error(err)
			}
		}()
		if _, err = c.Exec(ctx, "create table public.external_table(id int)"); err != nil {
			t.Fatal(err)
		}
		req.Refresh = true
		if _, err = svc.DatabaseTree(req); err != nil {
			t.Fatal(err)
		}
		req.Refresh = false
		after, err := svc.WarmCatalog(req)
		if err != nil || after.Relations <= before.Relations {
			t.Fatal(before, after, err)
		}
	})
	t.Run("active_index_is_not_a_heal_candidate", func(t *testing.T) {
		connect := func() *pgx.Conn {
			c, err := pgx.Connect(ctx, dsn+"gui_shard_0?sslmode=disable")
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		block := connect()
		defer func() {
			if err := block.Close(ctx); err != nil {
				t.Error(err)
			}
		}()
		ddl := connect()
		defer func() {
			if err := ddl.Close(ctx); err != nil {
				t.Error(err)
			}
		}()
		// Building an index updates pg_class.reltuples. Keep the table used by
		// EXPLAIN fixtures untouched, including its initial planner estimates.
		if _, err := ddl.Exec(ctx, "create table public.heal_fixture(id int, value int); insert into public.heal_fixture values (1,1)"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := ddl.Exec(ctx, "drop table public.heal_fixture"); err != nil {
				t.Error(err)
			}
		}()
		if _, err := block.Exec(ctx, "begin; update public.heal_fixture set value=2 where id=1"); err != nil {
			t.Fatal(err)
		}
		ch := make(chan error, 1)
		go func() {
			_, e := ddl.Exec(ctx, "CREATE INDEX CONCURRENTLY idx_inprogress ON public.heal_fixture(value)")
			ch <- e
		}()
		defer func() {
			_, _ = block.Exec(ctx, "rollback")
			if err := <-ch; err != nil {
				t.Error(err)
			}
			_, _ = ddl.Exec(ctx, "drop index if exists idx_inprogress")
		}()
		var active bool
		for i := 0; i < 150 && !active; i++ {
			if err := admin.QueryRow(ctx, "select exists(select 1 from pg_stat_progress_create_index where datname='gui_shard_0' and phase like 'waiting%')").Scan(&active); err != nil {
				t.Fatal(err)
			}
			if !active {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if !active {
			t.Fatal("no active build observed")
		}
		if v := read("0", "select indisvalid from pg_index where indexrelid='idx_inprogress'::regclass").Rows[0][0]; v != "false" {
			t.Fatal(v)
		}
		res, err := tool("0", "\\heal")
		if err != nil || strings.Contains(res.Text, "idx_inprogress") || !strings.Contains(res.Text, "no invalid indexes") {
			t.Fatal(res.Text, err)
		}
	})
}

func TestSettingsCannotRemoveAnotherClientsCluster(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(`services:
  test:
    storages:
      initial:
        host_template: localhost
        db_template: test
        port: 5432
        user: postgres
        sslmode: disable
        count: 1
`), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	req := ClusterRegistration{Service: "test", Storage: "local", FirstHost: "pg-node001", LastHost: "pg-node002", Port: 5432, User: "test", Database: "test", SSLMode: "disable", Confirmation: "add"}
	if _, err = a.AddCluster(req); err != nil {
		t.Fatal(err)
	}
	settings, err := b.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.StatementTimeout = "3s"
	update := SettingsUpdateRequest{RuntimeSettings: settings, Persist: true}
	if _, err = b.UpdateSettings(update); err == nil || !strings.Contains(err.Error(), "changed on disk") {
		t.Fatal(err)
	}
	req.Storage = "another"
	if _, err = b.AddCluster(req); err == nil || !strings.Contains(err.Error(), "changed on disk") {
		t.Fatal(err)
	}
	if _, err = b.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err = b.UpdateSettings(update); err != nil {
		t.Fatal(err)
	}
	cfg, err := a.Reload()
	if err != nil || cfg.StatementTimeout != "3s" || len(cfg.Services) != 1 || len(cfg.Services[0].Storages) != 2 || cfg.Services[0].Storages[1].Name != "local" {
		t.Fatal(cfg, err)
	}
}
