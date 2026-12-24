package guiapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"terox/internal/export"
	"terox/internal/migration"
	"terox/internal/repl"
	"terox/internal/store"
	targetpkg "terox/internal/target"
)

// Runs inside TestLiveGUI, on its isolated PostgreSQL, with a private config
// and ledger so reload and legacy imports cannot affect the other fixtures.
func checkReaudit(t *testing.T, ctx context.Context, body, dsn string) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(body)
	svc, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	const service, storage = "gui_fixture", "local"
	const key = service + "/" + storage
	enable := func() {
		t.Helper()
		if err := svc.EnableWrite(service, storage); err != nil {
			t.Fatal(err)
		}
	}
	enable()
	query := func(selector, sql string) QueryRequest {
		return QueryRequest{Service: service, Storage: storage, Selector: selector, SQL: sql}
	}
	read := func(t *testing.T, selector, sql string) QueryResponse {
		t.Helper()
		r, err := svc.Execute(ctx, query(selector, sql), nil)
		if err != nil || len(r.Shards) == 0 {
			t.Fatal(err, r)
		}
		for _, s := range r.Shards {
			if s.State != "ok" {
				t.Fatal(s)
			}
		}
		return r
	}
	exec := func(t *testing.T, i int, sql string) {
		t.Helper()
		c, err := pgx.Connect(ctx, dsn+fmt.Sprintf("gui_shard_%d?sslmode=disable", i))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := c.Close(ctx); err != nil {
				t.Error(err)
			}
		}()
		if _, err = c.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	request := func(name, sql string) MigrationPreviewRequest {
		return MigrationPreviewRequest{Service: service, Storage: storage, Selector: "0", Name: name, SQL: sql, Resume: true}
	}
	apply := func(req MigrationPreviewRequest) (MigrationApplyResponse, error) {
		req.Force = !req.Resume
		stage, err := svc.MigrationStages(req)
		if err != nil {
			return MigrationApplyResponse{}, err
		}
		return svc.ApplyMigration(ctx, MigrationApplyRequest{Service: service, Storage: storage, Selector: req.Selector,
			Name: req.Name, SQL: req.SQL, Resume: req.Resume, Force: !req.Resume, WriteMode: true, Confirmation: stage.Confirmation, PlanToken: stage.PlanToken}, nil)
	}
	blocked := func(t *testing.T, req MigrationPreviewRequest) {
		t.Helper()
		if _, err := svc.MigrationStages(req); err == nil || !strings.Contains(err.Error(), "unconfirmed migration") {
			t.Fatalf("resume not blocked: %v", err)
		}
		if _, err := svc.PreviewMigration(req); err == nil || !strings.Contains(err.Error(), "unconfirmed migration") {
			t.Fatalf("preview not blocked: %v", err)
		}
		if _, err := svc.ApplyMigration(ctx, MigrationApplyRequest{Service: service, Storage: storage, Selector: req.Selector, Name: req.Name, SQL: req.SQL, Resume: true, WriteMode: true, Confirmation: "apply"}, nil); err == nil || !strings.Contains(err.Error(), "unconfirmed migration") {
			t.Fatalf("apply not blocked: %v", err)
		}
	}
	t.Run("unwrapped_file_session_and_commit", func(t *testing.T) {
		dir := t.TempDir()
		exec(t, 0, "create schema isolated; create table isolated.file_target as select 77 as v; create table public.file_target as select 41 as v")
		include := func(name, sql string, resume bool) error {
			t.Helper()
			file := filepath.Join(dir, name)
			if err := os.WriteFile(file, []byte(sql), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := `\i --allowed `
			if resume {
				cmd += "--resume "
			}
			_, err := svc.GuardedCommand(GuardedCommandRequest{Service: service, Storage: storage, Selector: "0", WriteMode: true, Confirmation: "include", Command: cmd + `"` + file + `"`})
			return err
		}
		if err := include("state.sql", "set search_path to isolated,public; create temp table session_only(x int)", false); err != nil {
			t.Fatal(err)
		}
		w := query("0", "UPDATE file_target SET v=v+1")
		w.WriteMode = true
		w.Confirmation = "apply"
		if result, err := svc.Execute(ctx, w, nil); err != nil || result.Shards[0].Affected != 1 {
			t.Fatal(result, err)
		}
		if got := read(t, "0", "select (select v from public.file_target),(select v from isolated.file_target),to_regclass('session_only') is null"); fmt.Sprint(got.Rows) != "[[42 77 true]]" {
			t.Fatal(got)
		}
		for _, resume := range []bool{false, true} {
			if err := include("committed.sql", "begin; update file_target set v=v+1; commit; select 1/0", resume); err == nil || !strings.Contains(err.Error(), "unconfirmed") {
				t.Fatal(err)
			}
			if err := include("unfinished.sql", "begin; update file_target set v=v+10", resume); err == nil {
				t.Fatal("open transaction accepted")
			}
			if got := read(t, "0", "select v from public.file_target"); got.Rows[0][0] != "43" {
				t.Fatal(got)
			}
		}
		ledger, err := store.LoadApplied()
		if err != nil || len(ledger.Shards(key, "unfinished.sql")) > 0 {
			t.Fatal(err, ledger)
		}
	})
	t.Run("invalid_first_index", func(t *testing.T) {
		exec(t, 0, "create table invalid_ix_t as select 1 as v from generate_series(1,2)")
		req := request("invalid_ix.sql", `create unique index concurrently if not exists invalid_ix on invalid_ix_t(v)`)
		if r, err := apply(req); err == nil || r.Completed || r.Failed != 1 || r.Remaining != 1 || fmt.Sprint(r.PendingShards) != "[gui_shard_0]" || r.Shards[0].SQLState != "23505" {
			t.Fatal(r, err)
		}
		blocked(t, req)
		req.Resume = false
		if r, err := apply(req); err == nil || r.Completed {
			t.Fatal("force silently accepted invalid index", r, err)
		}
		if got := read(t, "0", "select indisvalid,indisready from pg_index where indexrelid='invalid_ix'::regclass"); fmt.Sprint(got.Rows) != "[[false false]]" {
			t.Fatal(got)
		}
		exec(t, 0, "drop index invalid_ix;truncate invalid_ix_t")
		if r, err := apply(req); err != nil || !r.Completed {
			t.Fatal(r, err)
		}
	})
	t.Run("legacy_relabel", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", dir)
		if _, err := store.LoadApplied(); err != nil {
			t.Fatal(err)
		}
		req := request("legacy_alias.sql", "update legacy_alias_t set v=v+1")
		exec(t, 0, "create table legacy_alias_t as select 41 as v;"+req.SQL)
		for name, value := range map[string]string{
			"applied.json":   `{"gui_fixture/local":{"legacy_alias.sql":{"gui_shard_0":"done"}}}`,
			"checksums.json": fmt.Sprintf(`{"gui_fixture/local":{"legacy_alias.sql":%q}}`, migration.Checksum(req.SQL)),
		} {
			if err := os.WriteFile(filepath.Join(dir, "terox", name), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
		reload := func(text string) {
			writeConfig(text)
			if _, err := svc.Reload(); err != nil {
				t.Fatal(err)
			}
			enable()
		}
		blocked(t, req)
		defer reload(body)
		reload(strings.ReplaceAll(strings.ReplaceAll(body, "gui_shard_{p}", "gui_shard_0"), "count: 3", "count: 1"))
		blocked(t, req)
		if got := read(t, "0", "select v from legacy_alias_t"); got.Rows[0][0] != "42" {
			t.Fatal(got)
		}
	})
	t.Run("non_json_arrays_and_binary_grid", func(t *testing.T) {
		multi := read(t, "0..1", `select case when current_database()='gui_shard_0' then array[[1,2],[3,4]] else array[1,2,3,4] end as v,
     case when current_database()='gui_shard_0' then array['a b','c'] else array['a','b c'] end as labels,
     case when current_database()='gui_shard_0' then '[0:0]={1}'::int[] else '{1}'::int[] end as bounds`)
		if multi.Rows[0][1] != "[[1,2],[3,4]]" || multi.Rows[0][2] == multi.Rows[1][2] || multi.ArrayInfo[0][3] == multi.ArrayInfo[1][3] || multi.JSONKinds[0] != "sjjj" {
			t.Fatal(multi)
		}
		for sql, want := range map[string]string{"select 1::int as v": "23:-1", "select '1'::text as v": "25:-1", "select '1'::varchar(4) as v": "1043:8", "select '1'::varchar(5) as v": "1043:9"} {
			result := read(t, "0", sql)
			if len(result.ColumnTypes) != 1 || result.ColumnTypes[0] != want {
				t.Fatal(result)
			}
		}
		r := read(t, "0", `select decode('ff','hex') as a,decode('fe','hex') as b,decode('00','hex') as c,decode('5c786666','hex') as d,''::text as e,null::text as f`)
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var grid struct{ Rows [][]*string }
		if err = json.Unmarshal(data, &grid); err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"csv", "json"} {
			dst := filepath.Join(t.TempDir(), "out."+format)
			if err = export.WriteGrid(dst, format, r.Columns, grid.Rows, r.JSONKinds); err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(dst)
			if err != nil {
				t.Fatal(err)
			}
			if format == "csv" {
				if string(out) != "a,b,c,d,e,f\n\\xff,\\xfe,\\x00,\\x5c786666,\"\",\n" {
					t.Fatalf("%q", out)
				}
			} else {
				var rows []map[string]any
				if err = json.Unmarshal(out, &rows); err != nil || rows[0]["a"] != `\xff` || rows[0]["b"] != `\xfe` || rows[0]["e"] != "" || rows[0]["f"] != nil {
					t.Fatal(err, string(out))
				}
			}
		}
	})
	t.Run("copy_to_confirmation", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "existing export.csv")
		if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		req := GuardedCommandRequest{Service: service, Storage: storage, Selector: "0", Command: `\copy gui_items(id,value) to "` + file + `" csv force`}
		if _, err := svc.GuardedCommand(req); err == nil {
			t.Fatal("missing confirmation")
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != "original" {
			t.Fatal(err, string(data))
		}
		req.Confirmation = "overwrite"
		if _, err := svc.GuardedCommand(req); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(file); err != nil || !bytes.HasPrefix(data, []byte("id,value\n")) {
			t.Fatal(err, string(data))
		}
	})
	t.Run("statement_boundaries", func(t *testing.T) {
		for _, sql := range []string{"select 1 --comment\r; select 1/0", "select 1 --comment\r\n; select 1/0", "select 1; -- end", "select 1; /* end */"} {
			blocked := strings.Contains(sql, "1/0")
			check := func(name string, err error) {
				t.Helper()
				if blocked && (err == nil || !strings.Contains(err.Error(), "one") || strings.Contains(err.Error(), "22012")) || !blocked && err != nil {
					t.Fatalf("%s %q: %v", name, sql, err)
				}
			}
			check("plan", repl.Plan(svc.cfg, key+"/0", sql, false, io.Discard))
			check("query", repl.Query(svc.cfg, key+"/0", sql, repl.QueryOptions{Format: "json"}, io.Discard))
			_, err := svc.RunTool(ToolRequest{Service: service, Storage: storage, Selector: "0", Command: "\\explain " + sql})
			check("tool", err)
			r, err := svc.Execute(ctx, query("0", sql), nil)
			check("execute", err)
			if !blocked && (len(r.Rows) != 1 || r.Rows[0][0] != "1") {
				t.Fatal(r)
			}
			p, err := svc.ExplainPlan(ctx, ExplainRequest{Service: service, Storage: storage, Selector: "0", SQL: sql})
			check("gui explain", err)
			if len(p.Failed) > 0 {
				t.Fatal(p.Failed)
			}
		}
	})
	t.Run("json_array_precision_and_quorum", func(t *testing.T) {
		for _, typ := range []string{"json", "jsonb"} {
			sql := `select array['{"n":9007199254740993}'::` + typ + `,null] as v`
			r := read(t, "0", sql)
			value := r.Rows[0][0].(string)
			if !json.Valid([]byte(value)) || !strings.Contains(value, "9007199254740993") || !strings.Contains(value, "null") || r.JSONKinds[0] != "j" {
				t.Fatal(r)
			}
			dest := filepath.Join(t.TempDir(), "v.json")
			if err := export.WriteGrid(dest, "json", r.Columns, [][]*string{{&value}}, r.JSONKinds); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(dest)
			if err != nil || !json.Valid(data) || !bytes.Contains(data, []byte("9007199254740993")) || bytes.Contains(data, []byte(`\"n\"`)) {
				t.Fatal(string(data), err)
			}
			var out bytes.Buffer
			if err := repl.Query(svc.cfg, key+"/0", sql, repl.QueryOptions{Format: "json"}, &out); err != nil || !strings.Contains(out.String(), "9007199254740993") {
				t.Fatal(err, out.String())
			}
			sql = "select array[json_build_object('n',case when current_database()='gui_shard_0' then 9007199254740993 else 9007199254740992 end)::" + typ + "] as v order by 1::int"
			if err := repl.Query(svc.cfg, key+"/0..1", sql, repl.QueryOptions{Mode: "quorum"}, io.Discard); err == nil || !strings.Contains(err.Error(), "no majority") {
				t.Fatalf("%s: %v", typ, err)
			}
		}
		for _, sql := range []string{
			"select array[case when current_database()='gui_shard_0' then null else 'null'::jsonb end] order by 1::int",
			"select case when current_database()='gui_shard_0' then '[0:0]={1}'::jsonb[] else '{1}'::jsonb[] end order by 1::int",
		} {
			r := read(t, "0..1", sql)
			if r.ArrayInfo[0][1] == r.ArrayInfo[1][1] {
				t.Fatalf("array metadata lost: %+v", r)
			}
			if err := repl.Query(svc.cfg, key+"/0..1", sql, repl.QueryOptions{Mode: "quorum"}, io.Discard); err == nil || !strings.Contains(err.Error(), "no majority") {
				t.Fatalf("%s: %v", sql, err)
			}
		}
		r := read(t, "0", `select array[['1'::jsonb,'2'],['3'::jsonb,'4']],array[]::json[],null::jsonb[]`)
		if row := r.Rows[0]; row[0] != "[[1,2],[3,4]]" || row[1] != "[]" || row[2] != nil {
			t.Fatal(row)
		}
	})
	t.Run("schema_before_merge", func(t *testing.T) {
		exec(t, 0, "create table unequal(id int, extra text);insert into unequal values(1,null)")
		exec(t, 1, "create table unequal(id int);insert into unequal values(1)")
		for _, sql := range []string{"select * from unequal", "select * from unequal where false"} {
			if r := read(t, "0..1", sql); !r.SchemaMismatch {
				t.Fatal(r)
			}
		}
		if r := read(t, "0..1", "select id from unequal"); r.SchemaMismatch {
			t.Fatal(r)
		}
		exec(t, 1, "alter table unequal alter column id type bigint")
		if r := read(t, "0..1", "select id from unequal"); !r.SchemaMismatch {
			t.Fatal(r)
		}
	})
	t.Run("timeout_range", func(t *testing.T) {
		original, err := svc.Settings()
		if err != nil {
			t.Fatal(err)
		}
		for _, val := range []string{"2147483647ms", "365d", "08", "08s", "08ms", "09min", "010s"} {
			next := original
			next.StatementTimeout = val
			_, err = svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: next, Persist: true})
			if (err == nil) != (val == "2147483647ms") {
				t.Fatalf("%s: %v", val, err)
			}
			if got := read(t, "0", "show statement_timeout").Rows[0][0]; got != "2147483647ms" {
				t.Fatal(got)
			}
		}
		if _, err = svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: original, Persist: true}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("read_migration_confirmation", func(t *testing.T) {
		req := request("read.sql", "select 123")
		if _, err := svc.PreviewMigration(req); err != nil {
			t.Fatal(err)
		}
		if r, err := apply(req); err != nil || !r.Completed || r.Applied != 1 {
			t.Fatal(r, err)
		}
	})
	t.Run("nontransactional_partial", func(t *testing.T) {
		req := request("two.sql", "create index concurrently first_idx on gui_items(value); create index concurrently next_idx on gui_items(missing)")
		r, err := apply(req)
		if err == nil || !strings.Contains(err.Error(), "1 of 2 statements committed") || len(r.Shards) != 1 || r.Shards[0].SQLState != "42703" || !strings.Contains(r.Shards[0].Error, "statement 2 failed") {
			t.Fatal(r, err)
		}
		if v := read(t, "0", "select to_regclass('public.first_idx') is not null").Rows[0][0]; v != "true" {
			t.Fatal(v)
		}
		blocked(t, req)
		req.Resume = false
		req.SQL = "create index concurrently if not exists first_idx on gui_items(value); create index concurrently next_idx on gui_items(id)"
		if _, err := svc.PreviewMigration(req); err == nil {
			t.Fatal("unconfirmed preview without force")
		}
		req.Force = true
		p, err := svc.PreviewMigration(req)
		if err != nil || !strings.Contains(p.Text, "WARNING") || !strings.Contains(p.Text, "1 pending") {
			t.Fatal(err, p)
		}
		if r, err := apply(req); err != nil || !r.Completed {
			t.Fatal(err, r)
		}
	})
	t.Run("unrelated_force_after_lost_reply", func(t *testing.T) {
		req := request("increment.sql", "update counter set v=v+1")
		for i := 0; i < 3; i++ {
			exec(t, i, "create table counter(v int);insert into counter values(41)")
		}
		ledger, err := store.LoadApplied()
		if err != nil {
			t.Fatal(err)
		}
		shards, err := targetpkg.Resolve(svc.cfg, key+"/2")
		if err != nil {
			t.Fatal(err)
		}
		if err = ledger.StartStage(key, req.Name, migration.Checksum(req.SQL), nil, shards); err != nil {
			t.Fatal(err)
		}
		exec(t, 2, req.SQL) // Committed, no FinishStage: simulate a crash before recording success.
		req.Selector = "all"
		blocked(t, req)
		req.Resume = false
		req.Selector = "0"
		if r, err := apply(req); err != nil || r.Applied != 1 {
			t.Fatal(r, err)
		}
		req.Selector = "all"
		req.Resume = true
		blocked(t, req)
		if v := read(t, "2", "select v from counter").Rows[0][0]; v != "42" {
			t.Fatal(v)
		}
	})
	t.Run("line_endings_in_literal", func(t *testing.T) {
		req := request("literal.sql", "create table newlines as select 'a\r\nb'::text as val")
		if r, err := apply(req); err != nil || r.Applied != 1 {
			t.Fatal(r, err)
		}
		req.SQL = strings.ReplaceAll(req.SQL, "\r\n", "\n")
		if s, err := svc.MigrationStages(req); err != nil || !s.Changed || len(s.Skipped) != 0 {
			t.Fatal(s, err)
		}
		if _, err := apply(req); err == nil || !strings.Contains(err.Error(), "changed") {
			t.Fatal(err)
		}
		if v := read(t, "0", "select octet_length(val) from newlines").Rows[0][0]; v != "4" {
			t.Fatal(v)
		}
	})
	t.Run("mixed_legacy_ledger", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", dir)
		if _, err := store.LoadApplied(); err != nil {
			t.Fatal(err)
		}
		req := request("old.sql", "update legacy_t set v=42")
		req.Selector = "all"
		for i, v := range []int{42, 41, 41} {
			exec(t, i, fmt.Sprintf("create table legacy_t as select %d as v", v))
		}
		for file, data := range map[string]string{
			"applied.json":   `{"gui_fixture/local":{"old.sql":{"gui_shard_0":"new","gui_shard_1":"old","gui_shard_2":"old"}}}`,
			"checksums.json": fmt.Sprintf(`{"gui_fixture/local":{"old.sql":"%s"}}`, migration.Checksum(req.SQL)),
		} {
			if err := os.WriteFile(filepath.Join(dir, "terox", file), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		blocked(t, req)
		if v := read(t, "1", "select v from legacy_t").Rows[0][0]; v != "41" {
			t.Fatal(v)
		}
	})
	t.Run("catalog_permission_denied", func(t *testing.T) {
		// Only this test suite's temporary cluster is touched.
		exec(t, 0, "create role compare_reader login; revoke select on information_schema.columns from public")
		defer exec(t, 0, "grant select on information_schema.columns to public")
		writeConfig(strings.ReplaceAll(body, "user: postgres", "user: compare_reader"))
		restricted, err := New(path)
		writeConfig(body)
		if err != nil {
			t.Fatal(err)
		}
		defer restricted.Close()
		_, err = repl.RunGUICommand(restricted.cfg, restricted.mgr, key+"/0", "\\compare "+key, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "incomplete comparison") {
			t.Fatal(err)
		}
	})
	t.Run("ddl_and_provenance", func(t *testing.T) {
		exec(t, 0, "create table audit_log(id int); create table parent_log(id int) partition by list(id); create table child_log partition of parent_log for values in (1)")
		exec(t, 1, "create unlogged table audit_log(id int)")
		req := CatalogRequest{Service: service, Storage: storage, Selector: "0..1"}
		ddls, err := svc.TableDDL(req, "public", "audit_log")
		if err != nil || len(ddls) != 2 || !strings.Contains(ddls[0].DDL, "CREATE TABLE ") || !strings.Contains(ddls[1].DDL, "CREATE UNLOGGED TABLE ") {
			t.Fatal(err, ddls)
		}
		req.Selector = "0"
		ddls, err = svc.TableDDL(req, "public", "child_log")
		if err != nil || !strings.Contains(ddls[0].DDL, "PARTITION OF public.parent_log") {
			t.Fatal(err, ddls)
		}
		if r := read(t, "0..1", "select 1 as shard, 2 as _terox_shard"); r.Columns[0] != "_terox_shard_" {
			t.Fatal(r)
		}
	})
	t.Run("late_columns_after_ddl", func(t *testing.T) {
		exec(t, 0, "create table delayed_cols(id int)")
		svc.invalidateCatalogs()
		req := CatalogRequest{Service: service, Storage: storage, Selector: "0"}
		if _, err := svc.WarmCatalog(req); err != nil {
			t.Fatal(err)
		}
		k := catalogKey(req)
		cat, epoch := svc.catalogs[k], svc.catalogEpoch
		targets, err := targetpkg.Resolve(svc.cfg, key+"/0")
		if err != nil {
			t.Fatal(err)
		}
		old, _ := repl.FetchCompletionColumns(svc.mgr, targets, 1, "public", "delayed_cols")
		if len(old) != 1 {
			t.Fatal(old)
		}
		q := query("0", "alter table delayed_cols add column after_ddl int")
		q.WriteMode = true
		q.Confirmation = "apply"
		if _, err := svc.Execute(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.WarmCatalog(req); err != nil {
			t.Fatal(err)
		}
		if svc.cacheColumns(k, cat, epoch, "public", "delayed_cols", old, nil) {
			t.Fatal("late columns published")
		}
		cols, err := svc.RelationColumns(req, "public", "delayed_cols")
		if err != nil || len(cols) != 2 {
			t.Fatal(err, cols)
		}
		tree, err := svc.DatabaseTree(req)
		if err != nil {
			t.Fatal(err)
		}
		for _, sch := range tree.Schemas {
			for _, rel := range sch.Relations {
				if rel.Name == "delayed_cols" {
					if len(rel.Columns) != 2 {
						t.Fatal(rel)
					}
					return
				}
			}
		}
		t.Fatal("missing table")
	})
	t.Run("revision_cycle_and_endpoint_alias", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			exec(t, i, "create table revision_cycle as select 41 as v")
		}
		req := request("cycle.sql", "update revision_cycle set v=v+10")
		for i, increment := range []int{10, 100, 10} {
			req.Selector = fmt.Sprint(i)
			req.SQL = fmt.Sprintf("update revision_cycle set v=v+%d", increment)
			req.Resume = i == 0
			if r, err := apply(req); err != nil || r.Applied != 1 {
				t.Fatal(r, err)
			}
		}
		req.Selector = "all"
		req.Resume = true
		if r, err := apply(req); err != nil || r.Applied != 1 || r.Skipped != 2 || !r.Completed {
			t.Fatal(r, err)
		}
		if v := read(t, "all", "select v from revision_cycle").Rows; len(v) != 3 || v[0][1] != "51" || v[1][1] != "151" || v[2][1] != "51" {
			t.Fatal(v)
		}
		req = request("once.sql", "update revision_cycle set v=v+1")
		if r, err := apply(req); err != nil || r.Applied != 1 {
			t.Fatal(r, err)
		}
		lost := request("lost.sql", req.SQL)
		ledger, err := store.LoadApplied()
		if err != nil {
			t.Fatal(err)
		}
		shards, err := targetpkg.Resolve(svc.cfg, key+"/0")
		if err != nil {
			t.Fatal(err)
		}
		if err = ledger.StartStage(key, lost.Name, migration.Checksum(lost.SQL), nil, shards); err != nil {
			t.Fatal(err)
		}
		exec(t, 0, lost.SQL)
		writeConfig(strings.ReplaceAll(strings.ReplaceAll(body, "gui_shard_{p}", "gui_shard_0"), "count: 3", "count: 1"))
		if _, err = svc.Reload(); err != nil {
			t.Fatal(err)
		}
		enable()
		if r, err := apply(req); err != nil || r.Applied != 0 || r.Skipped != 1 {
			t.Fatal(r, err)
		}
		blocked(t, lost)
		if v := read(t, "0", "select v from revision_cycle").Rows[0][0]; v != "53" {
			t.Fatal(v)
		}
	})
	t.Run("same_label_different_database", func(t *testing.T) {
		req := request("remap.sql", "create table remap_t (v int)")
		for i := 0; i < 2; i++ {
			name := fmt.Sprintf("gui_shard_%d", i)
			writeConfig(strings.ReplaceAll(strings.ReplaceAll(body, "gui_shard_{p}", name), "count: 3", "count: 1"))
			if _, err := svc.Reload(); err != nil {
				t.Fatal(err)
			}
			enable()
			if i == 0 {
				if r, err := apply(req); err != nil || r.Applied != 1 {
					t.Fatal(r, err)
				}
			} else {
				blocked(t, req)
				if v := read(t, "0", "select to_regclass('public.remap_t') is null").Rows[0][0]; v != "true" {
					t.Fatal(v)
				}
			}
		}
	})
}
