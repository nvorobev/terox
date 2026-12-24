package guiapp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"terox/internal/filelock"
	"terox/internal/repl"
)

func TestFifthAuditLibraryConflict(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, b := testService(t, "5s"), testService(t, "5s")
	if err := a.SaveQuery("q", "select 1", ""); err != nil {
		t.Fatal(err)
	}
	list, err := b.SavedQueries()
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if err = a.SaveQuery("q", "select 2", "select 1"); err != nil {
		t.Fatal(err)
	}
	if err = b.DeleteSavedQuery("q", list[0].SQL); err == nil {
		t.Fatal("deleted newer version")
	}
	for _, expected := range []string{"", list[0].SQL} {
		if err = b.SaveQuery("q", "select 3", expected); err == nil {
			t.Fatal("overwrote newer version")
		}
	}
	got, err := a.SavedQueries()
	if err != nil || len(got) != 1 || got[0].SQL != "select 2" {
		t.Fatal(got, err)
	}
	if err = b.DeleteSavedQuery("q", got[0].SQL); err != nil {
		t.Fatal(err)
	}
}

// The parent owns a disposable cluster. Use our own service, pools, and ledger.
func checkFifthAudit(t *testing.T, ctx context.Context, body, dsn string, admin *pgx.Conn) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	svc, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	const service, storage = "gui_fixture", "local"
	if err = svc.EnableWrite(service, storage); err != nil {
		t.Fatal(err)
	}
	query := func(selector, sql string) QueryResponse {
		t.Helper()
		r, e := svc.Execute(ctx, QueryRequest{Service: service, Storage: storage, Selector: selector, SQL: sql}, nil)
		if e != nil || len(r.Shards) == 0 {
			t.Fatal(r, e)
		}
		for _, s := range r.Shards {
			if s.State != "ok" {
				t.Fatal(s)
			}
		}
		return r
	}
	exec := func(i int, sql string) {
		t.Helper()
		c, e := pgx.Connect(ctx, dsn+fmt.Sprintf("gui_shard_%d?sslmode=disable", i))
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = c.Close(ctx) }()
		if _, e = c.Exec(ctx, sql); e != nil {
			t.Fatal(e)
		}
	}
	apply := func(p MigrationPreviewRequest) MigrationApplyResponse {
		t.Helper()
		plan, e := svc.MigrationStages(p)
		if e != nil {
			t.Fatal(e)
		}
		result, e := svc.ApplyMigration(ctx, MigrationApplyRequest{Service: service, Storage: storage, Selector: p.Selector, Name: p.Name, SQL: p.SQL, Canary: p.Canary, Resume: p.Resume, Force: p.Force, WriteMode: true, Confirmation: plan.Confirmation, PlanToken: plan.PlanToken}, nil)
		if e != nil {
			t.Fatal(e, result)
		}
		return result
	}

	t.Run("raw_file_preview_matches_applied_bytes", func(t *testing.T) {
		sqlFile := filepath.Join(t.TempDir(), "change me.sql")
		put := func(sql string) {
			t.Helper()
			if e := os.WriteFile(sqlFile, []byte(sql), 0600); e != nil {
				t.Fatal(e)
			}
		}
		exec(0, "create table fifth_raw as select 41 as v")
		put("update fifth_raw set v=v+1")
		preview := func() string {
			t.Helper()
			r, e := svc.RunTool(ToolRequest{Service: service, Storage: storage, Selector: "0", Command: fmt.Sprintf(`\i "%s"`, sqlFile)})
			if e != nil || len(r.FileChecksum) != 64 {
				t.Fatal(r, e)
			}
			return r.FileChecksum
		}
		run := func(sum string) error {
			_, e := svc.GuardedCommand(GuardedCommandRequest{Service: service, Storage: storage, Selector: "0", WriteMode: true, Confirmation: "include", Command: fmt.Sprintf(`\i --allowed --expect %s "%s"`, sum, sqlFile)})
			return e
		}
		sum := preview()
		put("update fifth_raw set v=v+100")
		if e := run(sum); e == nil || !strings.Contains(e.Error(), "changed since preview") {
			t.Fatal(e)
		}
		if got := query("0", "select v from fifth_raw").Rows[0][0]; got != "41" {
			t.Fatal(got)
		}
		if e := run(preview()); e != nil {
			t.Fatal(e)
		}
		if got := query("0", "select v from fifth_raw").Rows[0][0]; got != "141" {
			t.Fatal(got)
		}
	})

	t.Run("failed_canary_does_not_forget_A", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			exec(i, "create table fifth_cycle as select 41 as v")
		}
		const a = "update fifth_cycle set v=v+10"
		p := MigrationPreviewRequest{Service: service, Storage: storage, Selector: "1", SQL: a, Name: "fifth.sql", Resume: true}
		if r := apply(p); r.Applied != 1 {
			t.Fatal(r)
		}
		p.SQL, p.Resume, p.Selector, p.Canary = "update fifth_cycle set v=1/0", false, "0..1", true
		if _, e := svc.PreviewMigration(p); e == nil || !strings.Contains(e.Error(), "checksum mismatch") {
			t.Fatal(e)
		}
		p.Force = true
		if _, e := svc.PreviewMigration(p); e != nil {
			t.Fatal(e)
		}
		if r := apply(p); r.Failed != 1 || r.Remaining != 2 || r.Shards[0].SQLState != "22012" {
			t.Fatal(r)
		}
		// A failed B on shard 0 must not hide a second application of A on shard 1.
		p.SQL, p.Selector, p.Canary = a, "1", false
		if plan, e := svc.MigrationStages(p); e != nil || !plan.Changed || len(plan.Applied) != 1 || plan.Applied[0] != "gui_shard_1" {
			t.Fatal(e, plan)
		}
		p.Selector = "2"
		if r := apply(p); r.Applied != 1 {
			t.Fatal(r)
		}
		p.Selector, p.Resume, p.Force = "all", true, false
		if r := apply(p); r.Applied != 1 || r.Skipped != 2 || !r.Completed {
			t.Fatal(r)
		}
		rows := query("all", "select v from fifth_cycle").Rows
		if len(rows) != 3 || rows[0][1] != "51" || rows[1][1] != "51" || rows[2][1] != "51" {
			t.Fatal(rows)
		}
	})

	t.Run("partial_script_and_invalid_index", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			coll := "C"
			if i == 1 {
				coll = "POSIX"
			}
			exec(i, fmt.Sprintf(`create table fifth_names(v text collate "%s");
 create table fifth_id(i int generated always as identity(increment by %d));
 create table fifth_v(v int); insert into fifth_v values (1),(%d);
 create table fifth_p(i int) partition by range(i);
 create table fifth_ch partition of fifth_p for values from (0) to (100);
 alter table fifth_ch add constraint positive check(i>%d)`, coll, i+1, i+1, (i+1)*10))
		}
		exec(1, "create unique index fifth_ui on fifth_v(v)")
		w := QueryRequest{Service: service, Storage: storage, Selector: "0", WriteMode: true, Confirmation: "apply", SQL: "create index concurrently fifth_one on gui_items(id);create index concurrently fifth_two on gui_items(missing)"}
		r, e := svc.Execute(ctx, w, nil)
		if e != nil || !r.Partial || len(r.Shards) != 1 || r.Shards[0].SQLState != "42703" || !strings.Contains(r.Shards[0].Error, "1 of 2 statements committed") {
			t.Fatal(e, r)
		}
		if query("0", "select to_regclass('fifth_one')::text").Rows[0][0] != "fifth_one" {
			t.Fatal("index missing")
		}
		w.SQL = "create unique index concurrently if not exists fifth_ui on fifth_v(v)"
		if r, e := svc.Execute(ctx, w, nil); e != nil || !r.Partial || r.Shards[0].SQLState != "23505" || !strings.Contains(r.Shards[0].Error, "INVALID") {
			t.Fatal(e, r)
		}
		p := MigrationPreviewRequest{Service: service, Storage: storage, Selector: "0", Name: "fifth_ix.sql", SQL: "create unique index if not exists fifth_ui on fifth_v(v)", Force: true}
		for i := 0; i < 2; i++ {
			if r := apply(p); r.Completed || r.Failed != 1 || !strings.Contains(r.Shards[0].Error, "INVALID") {
				t.Fatal(r)
			}
			p.Resume, p.Force = true, false
		}
		for name, part := range map[string]string{"fifth_names": "COLLATE", "fifth_id": "INCREMENT BY 1", "fifth_ch": "CHECK", "fifth_v": "INVALID"} {
			list, e := svc.TableDDL(CatalogRequest{Service: service, Storage: storage, Selector: "0..1"}, "public", name)
			if e != nil || len(list) != 2 || list[0].Error != "" || list[1].Error != "" || list[0].DDL == list[1].DDL || !strings.Contains(list[0].DDL, part) {
				t.Fatal(name, list, e)
			}
		}
		exec(0, "drop index fifth_ui; truncate fifth_v")
		if r := apply(p); !r.Completed || r.Applied != 1 {
			t.Fatal(r)
		}
	})

	t.Run("sixth_ddl", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			exec(i, fmt.Sprintf("create table sixth_parent(id int,x int) partition by list(id); create table sixth_child partition of sixth_parent for values in (1); alter table sixth_child alter column x set default %d", i+1))
		}
		items, e := svc.TableDDL(CatalogRequest{Service: service, Storage: storage, Selector: "0..1"}, "public", "sixth_child")
		if e != nil || len(items) != 2 {
			t.Fatal(e, items)
		}
		for i, item := range items {
			if item.Error != "" || !strings.Contains(item.DDL, fmt.Sprintf("WITH OPTIONS DEFAULT %d", i+1)) {
				t.Fatal(item)
			}
			exec(i, "drop table sixth_child; "+item.DDL)
		}
		p := MigrationPreviewRequest{Service: service, Storage: storage, Selector: "0", Name: "sixth_ix.sql", SQL: "create unique index if not exists tmp6 on sixth_child(x); alter table sixth_child add constraint final6 unique using index tmp6"}
		if r := apply(p); !r.Completed || r.Applied != 1 {
			t.Fatal(r)
		}
		if got := query("0", "select to_regclass('final6')::text").Rows[0][0]; got != "final6" {
			t.Fatal(got)
		}
	})
	t.Run("jsonb_representation", func(t *testing.T) {
		const sql = `select case when current_database()='gui_shard_0' then '1.0'::jsonb else '1.00'::jsonb end as j order by j`
		rows := query("0..1", sql).Rows
		if len(rows) != 2 || rows[0][1] != "1.0" || rows[1][1] != "1.00" {
			t.Fatal(rows)
		}
		var b bytes.Buffer
		err := repl.Query(svc.cfg, "gui_fixture/local/0..1", sql, repl.QueryOptions{Mode: "quorum", Format: "json"}, &b)
		if err == nil || !strings.Contains(err.Error(), "no majority") {
			t.Fatal(err, b.String())
		}
	})

	t.Run("time_zones_and_arrays", func(t *testing.T) {
		for i, zone := range []string{"Asia/Kathmandu", "UTC"} {
			db := fmt.Sprintf("gui_shard_%d", i)
			if _, e := admin.Exec(ctx, "alter database "+db+" set timezone='"+zone+"'"); e != nil {
				t.Fatal(e)
			}
			defer func() {
				if _, e := admin.Exec(ctx, "alter database "+db+" reset timezone"); e != nil {
					t.Error(e)
				}
			}()
		}
		if _, e := svc.Reload(); e != nil {
			t.Fatal(e)
		}
		t.Run("multirange", func(t *testing.T) {
			if strings.HasPrefix(admin.PgConn().ParameterStatus("server_version"), "13.") {
				t.Log("PG13 has no multirange type")
				return
			}
			const sql = `select tstzmultirange(tstzrange('10000-01-01 01:00Z',null)) as t,array[tstzmultirange(tstzrange(null,'2024-01-01 01:00Z'))] as a order by t`
			rows := query("0..1", sql).Rows
			if len(rows) != 2 || rows[0][1] != rows[1][1] || rows[0][2] != rows[1][2] || !strings.Contains(fmt.Sprint(rows), "10000-01-01T01:00:00Z") {
				t.Fatal(rows)
			}
			var b bytes.Buffer
			if e := repl.Query(svc.cfg, "gui_fixture/local/0..1", sql, repl.QueryOptions{Mode: "quorum", Format: "json"}, &b); e != nil {
				t.Fatal(e, b.String())
			}
		})
		t.Run("sixth_time", func(t *testing.T) {
			for _, test := range []struct{ expr, want string }{
				{"timestamptz '1900-01-01 01:00Z'", "1900-01-01 01:00:00+00:00"},
				{"timestamptz '10000-01-01 01:00Z'", "10000-01-01 01:00:00+00:00"},
				{"array[timestamptz '10000-01-01 00:00Z']", "10000-01-01T00:00:00Z"},
				{"tstzrange('2024-01-01 01:00Z','2024-01-01 02:00Z','[)')", "[2024-01-01T01:00:00Z,2024-01-01T02:00:00Z)"},
				{"tstzrange(null,'2024-01-01 02:00Z','(]')", "(,2024-01-01T02:00:00Z]"},
				{"'empty'::tstzrange", "empty"},
				{"timestamptz '2024-01-01 01:00Z'", "2024-01-01 06:45:00+05:45"},
			} {
				sql := "select " + test.expr + " as t order by t"
				rows := query("0..1", sql).Rows
				if len(rows) != 2 || !strings.Contains(fmt.Sprint(rows[0][1]), test.want) || (!strings.Contains(test.want, "+05:45") && rows[0][1] != rows[1][1]) {
					t.Fatal(sql, rows)
				}
				for _, mode := range []string{"quorum", "aggregate"} {
					var out bytes.Buffer
					e := repl.Query(svc.cfg, "gui_fixture/local/0..1", sql, repl.QueryOptions{Format: "json", Mode: mode}, &out)
					if e != nil || strings.Contains(out.String(), "null") || strings.Contains(out.String(), "+05:41") || !strings.Contains(out.String(), `"t"`) {
						t.Fatal(sql, mode, e, out.String())
					}
				}
			}
		})
		const ts = "timestamptz '2024-01-01 01:00:00Z'"
		rows := query("0..1", "select "+ts+",array["+ts+"],array[date '10000-01-01'],array[time '01:02:03.1234'],array[interval '1 day']").Rows
		if len(rows) != 2 || rows[0][1] != "2024-01-01 06:45:00+05:45" || rows[0][2] != rows[1][2] || !strings.Contains(fmt.Sprint(rows[0][3]), "10000-01-01") || !strings.Contains(fmt.Sprint(rows[0][4]), "01:02:03.1234") || strings.Contains(fmt.Sprint(rows), "Microseconds") {
			t.Fatal(rows)
		}
		for _, sql := range []string{"select " + ts + " as t order by t", "select array[" + ts + "] as t order by t"} {
			var b bytes.Buffer
			if e := repl.Query(svc.cfg, "gui_fixture/local/0..1", sql, repl.QueryOptions{Mode: "quorum", Format: "json"}, &b); e != nil {
				t.Fatal(e, b.String())
			}
		}
		var b bytes.Buffer
		sql := "select t,extract(epoch from t) as ep from (select case when current_database()='gui_shard_0' then " + ts + " else timestamptz '2024-01-01 02:00:00Z' end as t) a order by t"
		if e := repl.Query(svc.cfg, "gui_fixture/local/0..1", sql, repl.QueryOptions{Mode: "merge-sort", OrderBy: "t:asc", Format: "csv"}, &b); e != nil {
			t.Fatal(e)
		}
		if x, y := strings.Index(b.String(), "1704070800"), strings.Index(b.String(), "1704074400"); x < 0 || y <= x {
			t.Fatal(b.String())
		}
	})

	t.Run("reload_during_save", func(t *testing.T) {
		settings, e := svc.Settings()
		if e != nil {
			t.Fatal(e)
		}
		settings.StatementTimeout = "120ms"
		unlock, e := filelock.Acquire(path+".lock", true)
		if e != nil {
			t.Fatal(e)
		}
		saved, loaded := make(chan error, 1), make(chan error, 1)
		go func() {
			_, e := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings, Persist: true})
			saved <- e
		}()
		deadline := time.Now().Add(2 * time.Second)
		for svc.mu.TryLock() {
			svc.mu.Unlock()
			if time.Now().After(deadline) {
				unlock()
				t.Fatal("save did not reach config lock")
			}
			time.Sleep(time.Millisecond)
		}
		go func() { _, e := svc.Reload(); loaded <- e }()
		// Give the concurrent reader a chance to take a stale snapshot.
		time.Sleep(50 * time.Millisecond)
		unlock()
		if e = <-saved; e != nil {
			t.Fatal(e)
		}
		if e = <-loaded; e != nil {
			t.Fatal(e)
		}
		got, e := svc.Settings()
		if e != nil || got.StatementTimeout != "120ms" || query("0", "show statement_timeout").Rows[0][0] != "120ms" {
			t.Fatal(e, got)
		}
	})
}
