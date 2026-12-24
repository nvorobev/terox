package guiapp

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"terox/internal/repl"
	"terox/internal/target"
)

// TestLiveGUI starts its own PostgreSQL instance. It never reads the user's
// config, history or migration ledger and never connects outside loopback.
func TestLiveGUI(t *testing.T) {
	if os.Getenv("TEROX_GUI_LIVE") != "1" {
		t.Skip("set TEROX_GUI_LIVE=1; requires initdb and pg_ctl on PATH")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	for _, binary := range []string{"initdb", "pg_ctl"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp4", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().(*net.TCPAddr)
	_ = listener.Close()
	if !addr.IP.IsLoopback() {
		t.Fatal("isolated PostgreSQL requires a loopback listener")
	}
	host, port := addr.IP.String(), addr.Port
	data := filepath.Join(dir, "pgdata")
	run := func(binary string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if output, err := exec.CommandContext(ctx, binary, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", binary, err, output)
		}
	}
	run("initdb", "-D", data, "--auth=trust", "--username=postgres", "--no-locale", "--encoding=UTF8")
	options := fmt.Sprintf("-h %s -p %d -c unix_socket_directories=''", host, port)
	run("pg_ctl", "-D", data, "-l", filepath.Join(dir, "postgres.log"), "-o", options, "-w", "start")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if output, err := exec.CommandContext(ctx, "pg_ctl", "-D", data, "-m", "immediate", "-w", "stop").CombinedOutput(); err != nil {
			t.Errorf("stop isolated PostgreSQL: %v\n%s", err, output)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	dsn := "postgres://postgres@" + addr.String() + "/"
	admin, err := pgx.Connect(ctx, dsn+"postgres?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	var version string
	if err := admin.QueryRow(ctx, "select version()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	t.Logf("isolated PostgreSQL on %s: %s", addr, version)
	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("gui_shard_%d", i)
		if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
			t.Fatal(err)
		}
		conn, err := pgx.Connect(ctx, dsn+name+"?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.Exec(ctx, fmt.Sprintf("CREATE TABLE public.gui_items (id integer primary key, value integer not null); INSERT INTO public.gui_items VALUES (1, 10), (%d, 20)", 100+i))
		_ = conn.Close(ctx)
		if err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	body := fmt.Sprintf(`statement_timeout: 5s
lock_timeout: 100ms
query_timeout: 8s
migration_timeout: 8s
services:
  gui_fixture:
    storages:
      local:
        host_template: %s
        db_template: gui_shard_{p}
        port: %d
        user: postgres
        sslmode: disable
        count: 3
`, host, port)
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := New(configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	// TEROX_GUI_FIXTURES=<dir> saves real backend answers so the frontend tests
	// render exactly what a live PostgreSQL produces.
	fixture := func(name string, value any) {
		dir := os.Getenv("TEROX_GUI_FIXTURES")
		if dir == "" {
			return
		}
		body, err := json.MarshalIndent(value, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), append(body, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	query := func(selector, sql string) QueryRequest {
		return QueryRequest{Service: "gui_fixture", Storage: "local", Selector: selector, SQL: sql}
	}
	execute := func(t *testing.T, req QueryRequest) QueryResponse {
		t.Helper()
		result, err := svc.Execute(ctx, req, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, shard := range result.Shards {
			if shard.State != "ok" {
				t.Fatalf("unexpected shard failure: %+v", shard)
			}
		}
		return result
	}
	t.Run("ninth", func(t *testing.T) {
		t.Run("ranges", func(t *testing.T) {
			data := execute(t, query("0", `select int8range(2,null),array[int4range(1,3)],B'101',array[B'010']`))
			if fmt.Sprint(data.Rows) != `[[[2,) ["[1,3)"] 101 ["010"]]]` {
				t.Fatal(data.Rows)
			}
		})
		t.Run("date_range", func(t *testing.T) {
			data := execute(t, query("0", `select array[daterange('10000-01-01','10001-01-01')]`))
			if fmt.Sprint(data.Rows) != `[[["[10000-01-01,10001-01-01)"]]]` {
				t.Fatal(data.Rows)
			}
		})
		t.Run("write_status", func(t *testing.T) {
			if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
				t.Fatal(err)
			}
			defer svc.DisableWrite("gui_fixture", "local")
			req := query("all", "update public.gui_items set value=42 where false")
			req.WriteMode, req.Confirmation = true, "apply"
			result := execute(t, req)
			wire, err := json.Marshal(result)
			if err != nil || len(result.Rows) != 3 || !strings.Contains(string(wire), `"isWrite":true`) {
				t.Fatal(result, err)
			}
		})
		t.Run("script", func(t *testing.T) {
			if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
				t.Fatal(err)
			}
			defer svc.DisableWrite("gui_fixture", "local")
			p := MigrationPreviewRequest{Service: "gui_fixture", Storage: "local", Selector: "0", Name: "two_reads.sql", SQL: "select 1; select 2"}
			stages, err := svc.MigrationStages(p)
			if err != nil || stages.Confirmation != "apply" || len(stages.Stages) != 1 {
				t.Fatal(stages, err)
			}
			result, err := svc.ApplyMigration(ctx, MigrationApplyRequest{Service: p.Service, Storage: p.Storage, Selector: p.Selector, Name: p.Name, SQL: p.SQL, Confirmation: stages.Confirmation, PlanToken: stages.PlanToken, WriteMode: true}, nil)
			if err != nil || result.Applied != 1 {
				t.Fatal(result, err)
			}
			p.SQL = "begin;select 1;commit"
			p.Name = "invalid.sql"
			if _, err := svc.MigrationStages(p); err == nil {
				t.Error("offered a stage for an invalid script")
			}
		})
	})
	t.Run("eighth", func(t *testing.T) {
		t.Run("signed_parameter", func(t *testing.T) {
			sql := svc.BindQuery(BindQueryRequest{SQL: "select 10-:x, :x^2", Values: map[string]string{"x": "-2"}})
			result := execute(t, query("0", sql))
			if fmt.Sprint(result.Rows) != "[[12 4]]" {
				t.Fatal(sql, result.Rows)
			}
		})
		t.Run("zero_columns", func(t *testing.T) {
			for _, sel := range []string{"0", "all"} {
				result := execute(t, query(sel, "select from generate_series(1,2)"))
				if len(result.Rows) != len(result.Shards)*2 {
					t.Fatal(result)
				}
			}
		})
		t.Run("timestamps", func(t *testing.T) {
			result := execute(t, query("0", "select timestamp '10000-02-29', array[timestamp '10000-02-29'],timestamp '0001-02-29 BC',timestamptz '0001-02-29 00:00:00+00 BC'"))
			if len(result.Rows) != 1 || len(result.Rows[0]) != 4 {
				t.Fatal(result)
			}
			for i, want := range []string{"10000-02-29", "10000-02-29", "0000-02-29", "0000-02-29"} {
				if !strings.HasPrefix(strings.TrimLeft(fmt.Sprint(result.Rows[0][i]), "[\""), want) {
					t.Fatal(result)
				}
			}
		})
		t.Run("stale_plan", func(t *testing.T) {
			local, err := New(configPath)
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			req := query("0", "create table eighth_stale(x int)")
			req.WriteMode = true
			if err = local.EnableWrite(req.Service, req.Storage); err != nil {
				t.Fatal(err)
			}
			plan, err := local.PlanQuery(req)
			if err != nil || plan.Refused {
				t.Fatal(plan, err)
			}
			req.Confirmation = plan.Confirmation
			if plan.Generation == 0 {
				t.Fatal("missing generation")
			}
			req.Generation = plan.Generation
			if _, err = local.ImpactPreview(req); err != nil {
				t.Fatal(err)
			}
			if _, err = local.Reload(); err != nil {
				t.Fatal(err)
			}
			if err = local.EnableWrite(req.Service, req.Storage); err != nil {
				t.Fatal(err)
			}
			if _, err = local.ImpactPreview(req); err == nil {
				t.Error("stale preview accepted")
			}
			if _, err = local.Execute(ctx, req, nil); err == nil {
				t.Error("stale plan executed")
			}
			if result := execute(t, query("0", "select to_regclass('eighth_stale') is null")); fmt.Sprint(result.Rows) != "[[true]]" {
				t.Fatal(result)
			}
		})
		t.Run("negative_batch", func(t *testing.T) {
			req := MigrationPreviewRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Name: "batch.sql", SQL: "select 1", Batch: -1}
			if _, err := svc.MigrationStages(req); err == nil || !strings.Contains(err.Error(), "batch") {
				t.Error(err)
			}
			if _, err := svc.PreviewMigration(req); err == nil || !strings.Contains(err.Error(), "batch") {
				t.Error(err)
			}
		})
	})
	t.Run("migration_failures", func(t *testing.T) { checkMigrationFailures(t, dsn, body, admin) })
	t.Run("shared_endpoint", func(t *testing.T) { checkSharedEndpoint(t, host, port) })
	t.Run("audit_regressions", func(t *testing.T) { checkDesktopRegression(t, ctx, configPath, dsn, admin) })
	t.Run("read_and_guarded_write", func(t *testing.T) {
		read := execute(t, query("all", "select id, value from public.gui_items where id=1"))
		if len(read.Shards) != 3 || len(read.Rows) != 3 {
			t.Fatalf("fanout result: %+v", read)
		}
		req := query("1", "update public.gui_items set value=42 where id=1")
		if _, err := svc.Execute(ctx, req, nil); err == nil {
			t.Fatal("write without write mode was accepted")
		}
		req.WriteMode, req.Confirmation = true, "apply"
		if _, err := svc.Execute(ctx, req, nil); err == nil {
			t.Fatal("write flag without an enabled lease was accepted")
		}
		if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
			t.Fatal(err)
		}
		execute(t, req)
		svc.DisableWrite("gui_fixture", "local")
		for i, want := range []string{"10", "42", "10"} {
			read := execute(t, query(strconv.Itoa(i), "select value from public.gui_items where id=1"))
			if fmt.Sprint(read.Rows[0][0]) != want {
				t.Fatalf("shard %d: got %v, want %s", i, read.Rows, want)
			}
		}
	})
	t.Run("catalog_completion_and_find", func(t *testing.T) {
		req := CatalogRequest{Service: "gui_fixture", Storage: "local", Selector: "all"}
		catalog, err := svc.WarmCatalog(req)
		if err != nil || !catalog.Ready || catalog.Relations < 1 {
			t.Fatalf("catalog: %+v %v", catalog, err)
		}
		sql := "select * from public.gui_"
		completion, err := svc.Complete(CompletionRequest{CatalogRequest: req, SQL: sql, Cursor: len(sql)})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range completion.Candidates {
			if strings.Contains(item.Label, "gui_items") {
				found = true
			}
		}
		if !found {
			t.Fatalf("table missing from SQL completion: %+v", completion)
		}
		result, err := svc.RunTool(ToolRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Command: `\find public.gui_items id=101`})
		if err != nil {
			t.Fatal(err)
		}
		if result.Selector != "1..1" {
			t.Fatalf("find did not select the unique matching shard: %+v", result)
		}
		read := execute(t, query(result.Selector, "select id from public.gui_items where id=101"))
		if len(read.Rows) != 1 || fmt.Sprint(read.Rows[0][0]) != "101" {
			t.Fatalf("find target cannot be reused for SQL: %+v", read)
		}
	})
	t.Run("cli_headless_fanout", func(t *testing.T) {
		var out bytes.Buffer
		if err := repl.Query(svc.cfg, "gui_fixture/local/all", "select current_database(), id from public.gui_items where id=1", repl.QueryOptions{Format: "csv"}, &out); err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(&out).ReadAll()
		if err != nil || len(rows) != 4 {
			t.Fatalf("CLI CSV needs header and three shard rows: %v %v", rows, err)
		}
		for i := 0; i < 3; i++ {
			if !strings.Contains(fmt.Sprint(rows), fmt.Sprintf("gui_shard_%d", i)) {
				t.Fatalf("CLI output is missing shard %d: %v", i, rows)
			}
		}
	})
	t.Run("cancel_running_query", func(t *testing.T) {
		type outcome struct {
			response QueryResponse
			err      error
		}
		done := make(chan outcome, 1)
		go func() {
			response, err := svc.Execute(ctx, query("0", "select pg_sleep(10) /* terox_gui_cancel */"), func(p QueryProgress) {
				if p.Failed != 0 || p.Status == nil || p.Status.State != "cancelled" {
					t.Errorf("cancel progress: %+v", p)
				}
			})
			done <- outcome{response, err}
		}()
		deadline := time.Now().Add(2 * time.Second)
		for {
			var active bool
			err := admin.QueryRow(ctx, "select exists(select 1 from pg_stat_activity where datname='gui_shard_0' and state='active' and query like '%terox_gui_cancel%')").Scan(&active)
			if err != nil {
				t.Fatal(err)
			}
			if active {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("sleep query never reached PostgreSQL")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !svc.Cancel("") {
			t.Fatal("Cancel did not find the running query")
		}
		select {
		case result := <-done:
			if result.err != nil || !result.response.Cancelled {
				t.Fatalf("cancellation result: %+v, err=%v", result.response, result.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("cancelled query did not finish promptly")
		}
		execute(t, query("0", "select 1"))
	})
	t.Run("continued_escape_literal", func(t *testing.T) {
		res := execute(t, query("0", "select E'a'\n'b\\'c;d' as value;"))
		if len(res.Rows) != 1 || res.Rows[0][0] != "ab'c;d" {
			t.Fatal(res.Rows)
		}
	})
	t.Run("server_statement_timeout", func(t *testing.T) {
		settings, err := svc.Settings()
		if err != nil {
			t.Fatal(err)
		}
		settings.StatementTimeout = "100ms"
		if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		result, err := svc.Execute(ctx, query("0", "select pg_sleep(2)"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Shards) != 1 || result.Shards[0].SQLState != "57014" || !strings.Contains(result.Shards[0].Error, "statement timeout") {
			t.Fatalf("expected PostgreSQL statement_timeout, got %+v", result)
		}
		if time.Since(started) > time.Second {
			t.Fatal("server timeout was not enforced promptly")
		}
		settings.StatementTimeout = "5s"
		if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("migration_canary_and_resume", func(t *testing.T) {
		sql := "ALTER TABLE public.gui_items ADD COLUMN version integer; COMMENT ON COLUMN public.gui_items.version IS 'fixture';"
		preview, err := svc.PreviewMigration(MigrationPreviewRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Name: "version.sql", SQL: sql, Canary: true, Batch: 2})
		if err != nil || preview.Text == "" {
			t.Fatalf("preview: %+v %v", preview, err)
		}
		req := MigrationApplyRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Name: "version.sql", SQL: sql, Canary: true, Batch: 2, WriteMode: true, Confirmation: "apply"}
		if _, err := svc.ApplyMigration(ctx, req, nil); err == nil {
			t.Fatal("a migration ran with the write flag but without an enabled write lease")
		}
		if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
			t.Fatal(err)
		}
		defer svc.DisableWrite("gui_fixture", "local")
		confirm := func() {
			stages, err := svc.MigrationStages(MigrationPreviewRequest{Service: req.Service, Storage: req.Storage, Selector: req.Selector, Name: req.Name, SQL: req.SQL, Canary: req.Canary, Batch: req.Batch, Resume: req.Resume})
			if err != nil {
				t.Fatal(err)
			}
			req.PlanToken = stages.PlanToken
		}
		confirm()
		first, err := svc.ApplyMigration(ctx, req, nil)
		if err != nil || first.Applied != 1 || first.Remaining != 2 || first.Completed {
			t.Fatalf("canary: %+v %v", first, err)
		}
		for i := 0; i < 3; i++ {
			read := execute(t, query(strconv.Itoa(i), "select count(*) from information_schema.columns where table_name='gui_items' and column_name='version'"))
			want := "0"
			if i == 0 {
				want = "1"
			}
			if fmt.Sprint(read.Rows[0][0]) != want {
				t.Fatalf("canary changed wrong shard %d: %v", i, read.Rows)
			}
		}
		req.Canary, req.Resume = false, true
		confirm()
		second, err := svc.ApplyMigration(ctx, req, nil)
		if err != nil || second.Applied != 2 || second.Remaining != 0 || !second.Completed {
			t.Fatalf("resume: %+v %v", second, err)
		}
		confirm()
		third, err := svc.ApplyMigration(ctx, req, nil)
		if err != nil || third.Applied != 0 || !third.Completed {
			t.Fatalf("repeat resume must not reapply: %+v %v", third, err)
		}
	})
	t.Run("tools_return_tables_as_data", func(t *testing.T) {
		tool := func(command string) ToolResponse {
			t.Helper()
			result, err := svc.RunTool(ToolRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Command: command})
			if err != nil {
				t.Fatalf("%s: %v\n%s", command, err, result.Text)
			}
			return result
		}
		table := func(result ToolResponse, column string) *ToolBlock {
			for i := range result.Blocks {
				if result.Blocks[i].Kind != "table" {
					continue
				}
				for _, name := range result.Blocks[i].Columns {
					if name == column {
						return &result.Blocks[i]
					}
				}
			}
			return nil
		}
		count := tool(`\count public.gui_items`)
		counts := table(count, "count")
		if counts == nil || len(counts.Rows) != 3 || counts.Columns[0] != "shard" || counts.Rows[0][1] != "2" {
			t.Fatalf("count blocks: %+v", count.Blocks)
		}
		if !strings.Contains(count.Text, "TOTAL: 6") {
			t.Fatalf("plain transcript lost the footer:\n%s", count.Text)
		}
		// A pool may reuse its only backend; keep one real client open on shard 1.
		probe, err := pgx.Connect(ctx, dsn+"gui_shard_1?sslmode=disable&application_name=gui_activity_probe")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = probe.Close(ctx) }()
		activity := tool(`\activity --all`)
		pids := table(activity, "pid")
		if pids == nil {
			t.Fatalf("activity has no pid table: %+v", activity.Blocks)
		}
		matches := 0
		for _, row := range pids.Rows {
			if row[1] == strconv.Itoa(int(probe.PgConn().PID())) {
				matches++
				if !strings.HasPrefix(row[0], "gui_shard_1") {
					t.Fatal("wrong database", row)
				}
			}
		}
		if matches != 1 {
			t.Fatalf("expected one probe, got %v", pids.Rows)
		}
		fixture("tool-count.json", count)
		fixture("tool-describe.json", tool(`\d "public"."gui_items"`))
		fixture("tool-activity.json", activity)
		describe := tool(`\d "public"."gui_items"`)
		if len(describe.Blocks) == 0 || !strings.Contains(describe.Text, "value") {
			t.Fatalf("describe: %+v", describe)
		}
		// A single hit used to leave the shared session on that one shard.
		tool(`\find public.gui_items id=101`)
		if again := table(tool(`\count public.gui_items`), "count"); again == nil || len(again.Rows) != 3 {
			t.Fatalf("count after find ran on a narrowed target: %+v", again)
		}
	})
	t.Run("tools_do_not_wait_for_each_other", func(t *testing.T) {
		slow := make(chan error, 1)
		go func() {
			_, err := svc.RunTool(ToolRequest{Service: "gui_fixture", Storage: "local", Selector: "0", Command: `\count public.gui_items pg_sleep(1.5) is not null`})
			slow <- err
		}()
		time.Sleep(200 * time.Millisecond)
		started := time.Now()
		if _, err := svc.RunTool(ToolRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Command: `\count public.gui_items`}); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(started); waited > time.Second {
			t.Fatalf("a quick tool waited %s behind a slow one", waited)
		}
		if err := <-slow; err != nil {
			t.Fatal(err)
		}
	})
	t.Run("statement_timeout_survives_impact_preview", func(t *testing.T) {
		settings, err := svc.Settings()
		if err != nil {
			t.Fatal(err)
		}
		settings.StatementTimeout = "100ms"
		if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
			t.Fatal(err)
		}
		defer func() {
			settings.StatementTimeout = "5s"
			if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
				t.Fatal(err)
			}
		}()
		write := query("0", "update public.gui_items set value = value where id = 1")
		write.WriteMode = true
		if _, err := svc.ImpactPreview(write); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ExplainPlan(ctx, ExplainRequest{Service: "gui_fixture", Storage: "local", Selector: "0", SQL: "select 1", Analyze: true, Confirmation: "execute"}); err != nil {
			t.Fatal(err)
		}
		result, err := svc.Execute(ctx, query("0", "select pg_sleep(2)"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Shards) != 1 || result.Shards[0].SQLState != "57014" {
			t.Fatalf("reads lost the server statement_timeout after a borrowed-manager command: %+v", result.Shards)
		}
	})
	t.Run("runs_overlap_and_cancel_by_id", func(t *testing.T) {
		type outcome struct {
			response QueryResponse
			err      error
		}
		long := make(chan outcome, 1)
		slow := query("0", "select pg_sleep(4) /* terox_gui_parallel */")
		slow.RunID = "tab-slow"
		go func() {
			response, err := svc.Execute(ctx, slow, nil)
			long <- outcome{response, err}
		}()
		time.Sleep(300 * time.Millisecond)
		quick := query("all", "select count(*) from public.gui_items")
		quick.RunID = "tab-quick"
		started := time.Now()
		result := execute(t, quick)
		if len(result.Rows) != 3 || time.Since(started) > 2*time.Second {
			t.Fatalf("second tab did not run beside the first: rows=%d after %s", len(result.Rows), time.Since(started))
		}
		if svc.Cancel("tab-quick") {
			t.Fatal("a finished run reported as cancellable")
		}
		if !svc.Cancel("tab-slow") {
			t.Fatal("the slow run was not found by its id")
		}
		select {
		case done := <-long:
			if done.err != nil || !done.response.Cancelled {
				t.Fatalf("slow run: %+v err=%v", done.response, done.err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("cancel by id did not stop the run")
		}
	})
	t.Run("explain_plan_tree_findings_and_outliers", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			conn, err := pgx.Connect(ctx, fmt.Sprintf("%sgui_shard_%d?sslmode=disable", dsn, i))
			if err != nil {
				t.Fatal(err)
			}
			script := "CREATE TABLE public.gui_big AS SELECT g AS id, g % 500 AS grp, repeat('x', 40) AS payload FROM generate_series(1, 60000) g;"
			if i == 2 {
				script += " CREATE INDEX gui_big_grp ON public.gui_big (grp);"
			}
			_, err = conn.Exec(ctx, script+" ANALYZE public.gui_big;")
			_ = conn.Close(ctx)
			if err != nil {
				t.Fatal(err)
			}
		}
		base := ExplainRequest{Service: "gui_fixture", Storage: "local", Selector: "all", SQL: "select * from public.gui_big where grp = 7;"}
		estimate, err := svc.ExplainPlan(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		if estimate.Analyzed || estimate.ShardCount != 3 || len(estimate.Groups) != 2 {
			t.Fatalf("estimate: analyzed=%v shards=%d groups=%d", estimate.Analyzed, estimate.ShardCount, len(estimate.Groups))
		}
		majority, outlier := estimate.Groups[0], estimate.Groups[1]
		if len(majority.Shards) != 2 || len(outlier.Shards) != 1 || outlier.Shards[0] != outlier.Representative {
			t.Fatalf("groups: %+v / %+v", majority.Shards, outlier.Shards)
		}
		if majority.Tree.Type != "Seq Scan" || !strings.Contains(majority.Tree.Label, "gui_big") || len(majority.Tree.Conditions) == 0 || majority.Tree.Share <= 0 {
			t.Fatalf("majority tree: %+v", majority.Tree)
		}
		if outlier.Tree.Type != "Bitmap Heap Scan" || len(outlier.Tree.Children) != 1 || outlier.Tree.Children[0].Index != "gui_big_grp" {
			t.Fatalf("outlier must be the indexed shard: %+v", outlier.Tree)
		}

		analyze := base
		analyze.Analyze = true
		if _, err := svc.ExplainPlan(ctx, analyze); err == nil {
			t.Fatal("EXPLAIN ANALYZE ran without the confirmation phrase")
		}
		analyze.Confirmation = "execute"
		canary, err := svc.ExplainPlan(ctx, analyze)
		if err != nil {
			t.Fatal(err)
		}
		if !canary.Analyzed || canary.ShardCount != 1 || len(canary.Groups) != 1 {
			t.Fatalf("canary: %+v", canary)
		}
		node := canary.Groups[0].Tree
		if !node.Analyzed || node.ActualRows != 120 || node.RowsRemoved != 59880 || node.SelfMS <= 0 {
			t.Fatalf("analyzed node: %+v", node)
		}
		found := false
		for _, finding := range canary.Groups[0].Findings {
			t.Logf("finding %s [%s] on %q: %s; actions=%v", finding.RuleID, finding.Severity, finding.Node, finding.Title, finding.Actions)
			if finding.Node == node.Label {
				found = true
			}
		}
		if !found {
			t.Fatalf("no finding points at the filtering seq scan %q: %+v", node.Label, canary.Groups[0].Findings)
		}
		analyze.AllShards = true
		all, err := svc.ExplainPlan(ctx, analyze)
		if err != nil {
			t.Fatal(err)
		}
		fixture("plan-estimate.json", estimate)
		fixture("plan-analyze.json", all)
		join := base
		join.SQL = "select b.grp, count(*), max(i.value) from public.gui_big b left join public.gui_items i on i.id = b.id where b.payload like '%x%' group by b.grp order by 2 desc limit 20"
		join.Analyze, join.Confirmation = true, "execute"
		joined, err := svc.ExplainPlan(ctx, join)
		if err != nil {
			t.Fatal(err)
		}
		fixture("plan-join.json", joined)
		merged := execute(t, query("all", "select count(*) as n, max(id) as top from public.gui_big"))
		fixture("result-count.json", merged)
		times := 0
		for _, group := range all.Groups {
			times += len(group.Times)
		}
		if all.ShardCount != 3 || times != 3 {
			t.Fatalf("all-shard analyze: shards=%d times=%d", all.ShardCount, times)
		}
		write := analyze
		write.SQL = "update public.gui_big set payload = 'y' where id = 1"
		if _, err := svc.ExplainPlan(ctx, write); err == nil {
			t.Fatal("EXPLAIN ANALYZE of a write was accepted")
		}
		write.Analyze, write.Confirmation = false, ""
		if plan, err := svc.ExplainPlan(ctx, write); err != nil || plan.Groups[0].Tree.Type != "ModifyTable" {
			t.Fatalf("estimated plan of a write must not execute it: %+v %v", plan.Groups, err)
		}
		if got := execute(t, query("0", "select payload from public.gui_big where id = 1")); fmt.Sprint(got.Rows[0][0]) != strings.Repeat("x", 40) {
			t.Fatalf("an EXPLAIN changed data: %v", got.Rows)
		}
	})
	t.Run("explain_refuses_several_statements_and_can_be_stopped", func(t *testing.T) {
		if _, err := svc.ExplainPlan(ctx, ExplainRequest{Service: "gui_fixture", Storage: "local", Selector: "0", SQL: "select 1; select pg_sleep(5)"}); err == nil || !strings.Contains(err.Error(), "one statement") {
			t.Fatalf("several statements were explained: %v", err)
		}
		done := make(chan error, 1)
		started := time.Now()
		go func() {
			_, err := svc.ExplainPlan(ctx, ExplainRequest{Service: "gui_fixture", Storage: "local", Selector: "all", SQL: "select pg_sleep(4)", Analyze: true, AllShards: true, Confirmation: "execute", RunID: "plan-stop"})
			done <- err
		}()
		deadline := time.Now().Add(2 * time.Second)
		for !svc.Cancel("plan-stop") {
			if time.Now().After(deadline) {
				t.Fatal("the ANALYZE run was never registered")
			}
			time.Sleep(20 * time.Millisecond)
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("a stopped ANALYZE reported success")
			}
			if time.Since(started) > 3*time.Second {
				t.Fatalf("stop took %s", time.Since(started))
			}
		case <-time.After(4 * time.Second):
			t.Fatal("cancel did not stop EXPLAIN ANALYZE")
		}
	})
	t.Run("settings_change_while_tools_run", func(t *testing.T) {
		// Run with -race: tools read the config while settings swap it.
		stop := make(chan struct{})
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := svc.RunTool(ToolRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Command: `\ping`}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
		settings, err := svc.Settings()
		if err != nil {
			t.Fatal(err)
		}
		for i, value := range []string{"4s", "5s", "4s", "5s"} {
			settings.StatementTimeout = value
			if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
				t.Fatalf("update %d: %v", i, err)
			}
		}
		close(stop)
		<-finished
		if got, _ := svc.Settings(); got.StatementTimeout != "5s" {
			t.Fatalf("statement_timeout after swaps: %q", got.StatementTimeout)
		}
	})
	t.Run("write_lease_and_guarded_write", func(t *testing.T) {
		write := query("1", "update public.gui_items set value = value + 1 where id = 1")
		write.WriteMode = true
		if _, err := svc.Execute(ctx, write, nil); err == nil {
			t.Fatal("write flag alone executed a write")
		}
		if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
			t.Fatal(err)
		}
		if err := svc.EnableWrite("gui_fixture", "missing"); err == nil {
			t.Fatal("a lease was granted for an unknown storage")
		}
		plan, err := svc.PlanQuery(write)
		if err != nil || plan.Refused || plan.Confirmation != "apply" {
			t.Fatalf("leased write plan: %+v %v", plan, err)
		}
		if _, err := svc.Execute(ctx, write, nil); err == nil || !strings.Contains(err.Error(), "confirmation") {
			t.Fatalf("a leased write ran without the phrase: %v", err)
		}
		write.Confirmation = "apply"
		result, err := svc.Execute(ctx, write, nil)
		if err != nil || len(result.Shards) != 1 || result.Shards[0].Affected != 1 {
			t.Fatalf("guarded write: %+v %v", result, err)
		}
		svc.DisableWrite("gui_fixture", "local")
		if _, err := svc.Execute(ctx, write, nil); err == nil {
			t.Fatal("write still allowed after the lease was dropped")
		}
		if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Reload(); err != nil {
			t.Fatal(err)
		}
		if plan, _ := svc.PlanQuery(write); !plan.Refused {
			t.Fatal("reloading the config must drop write leases")
		}
	})
	t.Run("rows_stream_per_shard_before_the_merge", func(t *testing.T) {
		var mu sync.Mutex
		var events []QueryProgress
		result, err := svc.Execute(ctx, query("all", "select id, value from public.gui_items order by id"), func(p QueryProgress) {
			// Shards finish on their own goroutines.
			mu.Lock()
			events = append(events, p)
			mu.Unlock()
		})
		if err != nil {
			t.Fatal(err)
		}
		rows := 0
		for _, event := range events {
			if event.Status == nil || event.Status.State != "ok" || len(event.Columns) != 2 {
				t.Fatalf("progress without the shard answer: %+v", event)
			}
			rows += len(event.Rows)
		}
		if len(events) != 3 || rows != len(result.Rows) {
			t.Fatalf("streamed %d rows in %d events, merged %d", rows, len(events), len(result.Rows))
		}
		fixture("result-stream.json", events)
	})
	t.Run("shard_health_pings_targets_only", func(t *testing.T) {
		health, err := svc.ShardHealth(CatalogRequest{Service: "gui_fixture", Storage: "local", Selector: "0,2"})
		if err != nil {
			t.Fatal(err)
		}
		if len(health) != 2 || !health[0].OK || !health[1].OK || health[1].Position != 2 {
			t.Fatalf("health: %+v", health)
		}
	})
	t.Run("plan_baseline_save_and_compare", func(t *testing.T) {
		sqlText := "select * from public.gui_big where grp = 7"
		before, err := svc.ExplainPlan(ctx, ExplainRequest{Service: "gui_fixture", Storage: "local", Selector: "0", SQL: sqlText})
		if err != nil {
			t.Fatal(err)
		}
		save := repl.GUISaveBaselineRequest{Name: "gui_grp", SQL: sqlText, PlanJSON: before.Groups[0].PlanJSON, Service: "gui_fixture", Storage: "local", Target: "gui_shard_0"}
		if err := repl.GUISavePlanBaseline(save); err != nil {
			t.Fatal(err)
		}
		if err := repl.GUISavePlanBaseline(save); err == nil {
			t.Fatal("an existing baseline was overwritten without consent")
		}
		conn, err := pgx.Connect(ctx, dsn+"gui_shard_0?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.Exec(ctx, "CREATE INDEX gui_big_grp0 ON public.gui_big (grp); ANALYZE public.gui_big;")
		_ = conn.Close(ctx)
		if err != nil {
			t.Fatal(err)
		}
		after, err := svc.ExplainPlan(ctx, ExplainRequest{Service: "gui_fixture", Storage: "local", Selector: "0", SQL: sqlText})
		if err != nil {
			t.Fatal(err)
		}
		cmp, err := repl.GUIComparePlanBaseline("gui_grp", after.Groups[0].PlanJSON)
		if err != nil {
			t.Fatal(err)
		}
		if len(cmp.AccessChanges) == 0 || cmp.After.Cost >= cmp.Before.Cost || cmp.Baseline.Target != "gui_shard_0" {
			t.Fatalf("comparison: %+v", cmp)
		}
		list, err := repl.GUIPlanBaselines()
		if err != nil || len(list) != 1 || list[0].SQL != sqlText {
			t.Fatalf("baselines: %+v %v", list, err)
		}
		fixture("plan-compare.json", cmp)
	})
	t.Run("editor_help_ddl_fk_stages_and_command_completion", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			conn, err := pgx.Connect(ctx, fmt.Sprintf("%sgui_shard_%d?sslmode=disable", dsn, i))
			if err != nil {
				t.Fatal(err)
			}
			script := `CREATE TABLE public.gui_customers (id int PRIMARY KEY, name text NOT NULL DEFAULT 'x');
CREATE TABLE public.gui_orders (id int PRIMARY KEY, customer_id int REFERENCES public.gui_customers(id), amount numeric(12,2));`
			if i == 1 {
				script += ` CREATE INDEX gui_orders_amount ON public.gui_orders (amount);`
			}
			_, err = conn.Exec(ctx, script)
			_ = conn.Close(ctx)
			if err != nil {
				t.Fatal(err)
			}
		}
		target := CatalogRequest{Service: "gui_fixture", Storage: "local", Selector: "all"}
		if _, err := svc.WarmCatalog(target); err != nil {
			t.Fatal(err)
		}

		statements := []string{"select * from public.gui_orderz o join public.gui_customers c on c.id = o.customer_id", "update public.gui_orders set amount = 0"}
		diagnostics := svc.DiagnoseSQL(DiagnoseRequest{CatalogRequest: target, Statements: statements})
		var unknown *EditorDiagnostic
		for i := range diagnostics[0] {
			if diagnostics[0][i].Code == "unknown-relation" {
				unknown = &diagnostics[0][i]
			}
		}
		if unknown == nil || statements[0][unknown.Start:unknown.End] != "public.gui_orderz" {
			t.Fatalf("unknown table not located: %+v", diagnostics[0])
		}
		writeAll := false
		for _, item := range diagnostics[1] {
			writeAll = writeAll || item.Code == "unqualified-write"
		}
		if !writeAll {
			t.Fatalf("UPDATE without WHERE not reported: %+v", diagnostics[1])
		}
		fixture("editor-diagnostics.json", map[string]any{"statements": statements, "diagnostics": diagnostics})

		keys, err := svc.ForeignKeys(target, "public", "gui_orders")
		if err != nil || len(keys) != 1 || keys[0].RefTable != "gui_customers" || keys[0].Columns[0] != "customer_id" || keys[0].RefColumns[0] != "id" {
			t.Fatalf("foreign keys: %+v %v", keys, err)
		}

		ddl, err := svc.TableDDL(target, "public", "gui_orders")
		if err != nil || len(ddl) != 3 {
			t.Fatalf("ddl: %+v %v", ddl, err)
		}
		for _, want := range []string{`CREATE TABLE "public"."gui_orders"`, `"amount" numeric(12,2)`, `NOT NULL`, `REFERENCES gui_customers(id)`} {
			if !strings.Contains(ddl[0].DDL, want) {
				t.Fatalf("ddl misses %q:\n%s", want, ddl[0].DDL)
			}
		}
		if ddl[0].DDL != ddl[2].DDL || ddl[0].DDL == ddl[1].DDL || !strings.Contains(ddl[1].DDL, "gui_orders_amount") {
			t.Fatalf("the shard with an extra index must stand out:\n%s\n---\n%s", ddl[0].DDL, ddl[1].DDL)
		}
		fixture("table-ddl.json", ddl)

		stages, err := svc.MigrationStages(MigrationPreviewRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Name: "version.sql", Canary: true, Batch: 1, Resume: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(stages.Applied) != 3 || len(stages.Stages) != 0 || len(stages.Skipped) != 3 {
			t.Fatalf("stages after the finished version.sql rollout: %+v", stages)
		}
		fresh, err := svc.MigrationStages(MigrationPreviewRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Name: "next.sql", Canary: true, Batch: 1})
		if err != nil || len(fresh.Stages) != 3 || len(fresh.Stages[0]) != 1 || fresh.Stages[0][0] != "gui_shard_0" {
			t.Fatalf("fresh stages: %+v %v", fresh, err)
		}

		names, err := svc.CompleteCommand(CommandCompletionRequest{Line: `\cou`, Cursor: 4})
		if err != nil || len(names.Suffixes) == 0 || !strings.HasPrefix(names.Suffixes[0], "nt") {
			t.Fatalf("command name completion without a target: %+v %v", names, err)
		}
		tables, err := svc.CompleteCommand(CommandCompletionRequest{CatalogRequest: target, Line: `\count public.gui_ord`, Cursor: len(`\count public.gui_ord`)})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, suffix := range tables.Suffixes {
			found = found || strings.HasPrefix(suffix, "ers")
		}
		if !found {
			t.Fatalf("table completion after \\count: %+v", tables)
		}
	})
	t.Run("recheck", func(t *testing.T) { checkReaudit(t, ctx, body, dsn) })
	t.Run("seventh", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte("max_rows: 1\n"+body), 0600); err != nil {
			t.Fatal(err)
		}
		local, err := New(path)
		if err != nil {
			t.Fatal(err)
		}
		defer local.Close()
		t.Run("empty_migration", func(t *testing.T) {
			if err := local.EnableWrite("gui_fixture", "local"); err != nil {
				t.Fatal(err)
			}
			const sql = "; /* empty */ -- no SQL"
			p := MigrationPreviewRequest{Service: "gui_fixture", Storage: "local", Selector: "0", Name: "empty.sql", SQL: sql}
			if _, err := local.PreviewMigration(p); err == nil {
				t.Error("accepted empty preview")
			}
			if _, err := local.ApplyMigration(ctx, MigrationApplyRequest{Service: p.Service, Storage: p.Storage, Selector: p.Selector, Name: p.Name, SQL: p.SQL, WriteMode: true, Confirmation: "apply"}, nil); err == nil || !strings.Contains(err.Error(), "empty") {
				t.Errorf("empty apply: %v", err)
			}
		})
		t.Run("stale_write", func(t *testing.T) {
			if err := local.EnableWrite("gui_fixture", "local"); err != nil {
				t.Fatal(err)
			}
			cfg, mgr, err := local.dbSnapshot()
			if err != nil {
				t.Fatal(err)
			}
			targets, err := target.Resolve(cfg, "gui_fixture/local/0")
			if err != nil {
				t.Fatal(err)
			}
			req := query("0", "create table seventh_stale(id int)")
			req.WriteMode = true
			req.Confirmation = "apply"
			plan, err := local.PlanQuery(req)
			if err != nil || plan.Refused {
				t.Fatal(err, plan)
			}
			settings, err := local.Settings()
			if err != nil {
				t.Fatal(err)
			}
			settings.StatementTimeout = "100ms"
			if _, err := local.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
				t.Fatal(err)
			}
			if _, err := local.commandSession(cfg, mgr, &local.toolSession); err == nil {
				t.Error("stale session created")
			}
			if _, err := local.commandSession(cfg, mgr, &local.completeSession); err == nil {
				t.Error("stale completion created")
			}
			if _, err := local.executeWrite(ctx, cfg, mgr, targets, req, plan, nil); err == nil || !strings.Contains(err.Error(), "changed") {
				t.Errorf("stale write accepted: %v", err)
			}
			res, err := local.Execute(ctx, query("0", "select to_regclass('seventh_stale') is null"), nil)
			if err != nil || len(res.Rows) != 1 || fmt.Sprint(res.Rows[0][0]) != "true" {
				t.Errorf("stale write reached PostgreSQL: %v %+v", err, res)
			}
		})
		t.Run("dotted_identifiers", func(t *testing.T) {
			for i, sql := range []string{`create table public."seventh.dot"(v int)`, `create schema "public.seventh";create table "public.seventh".dot(v int)`} {
				conn, err := pgx.Connect(ctx, dsn+fmt.Sprintf("gui_shard_%d?sslmode=disable", i))
				if err != nil {
					t.Fatal(err)
				}
				_, err = conn.Exec(ctx, sql)
				_ = conn.Close(ctx)
				if err != nil {
					t.Fatal(err)
				}
			}
			req := CatalogRequest{Service: "gui_fixture", Storage: "local", Selector: "0..1", Refresh: true}
			tree, err := local.DatabaseTree(req)
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, schema := range tree.Schemas {
				for _, rel := range schema.Relations {
					if (rel.Schema == "public" && rel.Name == "seventh.dot") || (rel.Schema == "public.seventh" && rel.Name == "dot") {
						found++
						if rel.Coverage != "1/2" {
							t.Errorf("colliding coverage key: %+v", rel)
						}
					}
				}
			}
			if found != 2 {
				t.Fatal(found)
			}
		})
		t.Run("late_error", func(t *testing.T) {
			result, err := local.Execute(ctx, query("0..1", "select 100 / (i-4) from generate_series(1,5)i"), nil)
			if err != nil || len(result.Shards) != 2 {
				t.Fatal(err, result)
			}
			for _, s := range result.Shards {
				if s.State == "ok" || !strings.Contains(s.Error, "division by zero") {
					t.Errorf("lost server error: %+v", s)
				}
			}
		})
		c, err := pgx.Connect(ctx, dsn+"gui_shard_1?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close(ctx) }()
		if _, err = c.Exec(ctx, "create table seventh_partial(only_here int)"); err != nil {
			t.Fatal(err)
		}
		req := CatalogRequest{Service: "gui_fixture", Storage: "local", Selector: "0..1", Refresh: true}
		for _, preload := range []bool{false, true} {
			tree, err := local.DatabaseTree(req)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, schema := range tree.Schemas {
				for _, rel := range schema.Relations {
					if rel.Name == "seventh_partial" {
						found = true
						if rel.Coverage != "1/2" {
							t.Errorf("relation: %+v", rel)
						}
					}
				}
			}
			if !found {
				t.Fatal("missing table on second shard")
			}
			if preload {
				if _, err = local.RelationColumns(req, "public", "seventh_partial"); err != nil {
					t.Fatal(err)
				}
			}
			sql := "select x.onl from public.seventh_partial x"
			res, err := local.Complete(CompletionRequest{CatalogRequest: req, SQL: sql, Cursor: len("select x.onl")})
			found = false
			for _, item := range res.Candidates {
				if strings.Contains(item.Label, "only_here") && item.Coverage == "[1/2]" {
					found = true
				}
			}
			if err != nil || !found {
				t.Errorf("preload=%v: %v %+v", preload, err, res)
			}
		}
	})
	t.Run("sixth", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		for i := 0; i < 3; i++ {
			db := fmt.Sprintf("0,%d", i)
			if _, err := admin.Exec(ctx, `CREATE DATABASE "`+db+`"`); err != nil {
				t.Fatal(err)
			}
			c, e := pgx.Connect(ctx, dsn+db+"?sslmode=disable")
			if e != nil {
				t.Fatal(e)
			}
			_, e = c.Exec(ctx, fmt.Sprintf("create table sixth_find(id int, shard int, _terox_shard int); insert into sixth_find values (%d,2,1)", i))
			_ = c.Close(ctx)
			if e != nil {
				t.Fatal(e)
			}
		}
		path := filepath.Join(t.TempDir(), "config.yaml")
		content := strings.Replace(body, "gui_shard_{p}", `"0,{p}"`, 1)
		if e := os.WriteFile(path, []byte(content), 0600); e != nil {
			t.Fatal(e)
		}
		local, e := New(path)
		if e != nil {
			t.Fatal(e)
		}
		defer local.Close()
		req := ToolRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Command: `\find sixth_find id=1`}
		result, e := local.RunTool(req)
		if e != nil || result.Selector != "1..1" {
			t.Fatal(e, result)
		}
		read, e := local.Execute(ctx, query(result.Selector, "select current_database()"), nil)
		if e != nil || len(read.Rows) != 1 || read.Rows[0][0] != "0,1" {
			t.Fatal(e, read)
		}
		for _, column := range []string{"shard", "_terox_shard"} {
			data, e := local.Execute(ctx, query("all", "select * from sixth_find order by "+column), nil)
			if e != nil || len(data.Rows) != 3 || data.Columns[0] != "_terox_shard_" {
				t.Fatal(e, data)
			}
		}
		req.Command = `\activity --all`
		old, e := local.RunTool(req)
		if e != nil || old.Generation == 0 {
			t.Fatal(e, old)
		}
		if _, e = local.Reload(); e != nil {
			t.Fatal(e)
		}
		// The only signal permitted by this test is cancellation on our own
		// disposable PostgreSQL connection, never a PID from the host.
		probe, e := pgx.Connect(ctx, dsn+"0,1?sslmode=disable")
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = probe.Close(ctx) }()
		pid := strconv.Itoa(int(probe.PgConn().PID()))
		for _, verb := range []string{`\cancel`, `\terminate`} {
			_, e = local.GuardedCommand(GuardedCommandRequest{Service: req.Service, Storage: req.Storage, Selector: "1..1", Command: verb + " " + pid, Generation: old.Generation})
			if e == nil || !strings.Contains(e.Error(), "connection changed") {
				t.Fatal(e)
			}
		}
		fresh, e := local.RunTool(req)
		if e != nil || fresh.Generation == old.Generation {
			t.Fatal(e, fresh)
		}
		cancelled, e := local.GuardedCommand(GuardedCommandRequest{Service: req.Service, Storage: req.Storage, Selector: "1..1", Command: `\cancel ` + pid, Generation: fresh.Generation})
		if e != nil || !strings.Contains(cancelled.Text, "signal sent to pid "+pid) {
			t.Fatal(e, cancelled)
		}
		if _, e = local.AddCluster(ClusterRegistration{Service: "other", Storage: "new", FirstHost: "pg-1", LastHost: "pg-003", Port: 5432, User: "postgres", Database: "postgres"}); e == nil || !strings.Contains(e.Error(), "endpoints") {
			t.Fatal(e)
		}
		content += "\n---\nservices: {lost_service: {storages: {}}}\n"
		if e = os.WriteFile(path, []byte(content), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e = local.Reload(); e == nil {
			t.Fatal("multi-document YAML accepted")
		}
		settings, e := local.Settings()
		if e != nil {
			t.Fatal(e)
		}
		settings.StatementTimeout = "3s"
		if _, e = local.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings, Persist: true}); e == nil {
			t.Fatal("overwrote config")
		}
		if data, e := os.ReadFile(path); e != nil || string(data) != content {
			t.Fatal(e, string(data))
		}
	})
	t.Run("fifth", func(t *testing.T) { checkFifthAudit(t, ctx, body, dsn, admin) })
	t.Run("close_releases_connections", func(t *testing.T) {
		svc.Close()
		deadline := time.Now().Add(2 * time.Second)
		for {
			var count int
			if err := admin.QueryRow(ctx, "select count(*) from pg_stat_activity where datname like 'gui_shard_%'").Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d GUI connections remain after Close", count)
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}
