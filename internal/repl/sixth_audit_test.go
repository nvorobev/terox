package repl

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/cluster"
	"terox/internal/config"
	"terox/internal/store"
)

func TestSixthAuditConfig(t *testing.T) {
	for _, ends := range [][2]string{{"pg-1", "pg-003"}, {"pg-001", "pg-3"}} {
		if _, err := cluster.DeriveHostTemplate(ends[0], ends[1]); err == nil {
			t.Fatal(ends)
		}
	}
	if _, err := cluster.DeriveHostTemplate("pg-01", "pg-100"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := "services: {}\n---\nservices: {lost_service: {storages: {}}}\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err == nil || !strings.Contains(err.Error(), "multiple YAML") {
		t.Fatal(err)
	}
}

func TestSixthAuditReview(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var log bytes.Buffer
	r.out = &log
	const before = "update s6 set v=v+100 --\nwhere false"
	if err = r.queries.Set("q", before); err != nil {
		t.Fatal(err)
	}
	if err = r.doQueries(); err != nil || !strings.Contains(log.String(), `--\nwhere false`) {
		t.Fatal(err, log.String())
	}
	original := log.String()
	other, err := store.LoadQueries()
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Set("q", strings.ReplaceAll(before, "\n", " ")); err != nil {
		t.Fatal(err)
	}
	closed, err := os.CreateTemp(t.TempDir(), "closed")
	if err != nil {
		t.Fatal(err)
	}
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	r.out = closed
	if err = r.doQueries(); !errors.Is(err, os.ErrClosed) || r.queries.M["q"] != before {
		t.Fatal(err)
	}
	r.out = &log
	if err = r.doRun([]string{"q"}); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal(err)
	}
	log.Reset()
	if err = r.doQueries(); err != nil || log.String() == original || !strings.Contains(log.String(), "-- where false") {
		t.Fatal(err, log.String())
	}
}

func TestLiveSixthAuditCLI(t *testing.T) {
	auditLive(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var log bytes.Buffer
	r.out = &log
	r.writeMode = true
	if err = r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	run := func(command string) error { log.Reset(); _, e := r.runMeta(command); return e }
	target := func(sel string) {
		t.Helper()
		if e := r.retarget(sel); e != nil {
			t.Fatal(e)
		}
	}
	value := func(i int, sql string) string {
		t.Helper()
		res, bad := r.docQuery(r.shards[i], sql)
		if bad || res == nil || len(res.Rows) != 1 {
			t.Fatal(sql, res)
		}
		return fmt.Sprint(res.Rows[0][0])
	}
	for i, s := range r.shards {
		mustExec(t, r.mgr, s, fmt.Sprintf("create table sixth_find(id int,v int);insert into sixth_find values(%d,41)", i))
		defer cleanupExec(r.mgr, s, "drop table sixth_find")
	}
	t.Run("find_copyable_shard_numbers", func(t *testing.T) {
		original := r.shards
		r.shards = append([]cluster.Shard(nil), original...)
		defer func() { r.shards = original; target("all") }()
		r.shards[2].Label = "0"
		target("0..1")
		if e := run(`\find sixth_find where true`); e != nil {
			t.Fatal(e)
		}
		for pos, sel := range []string{"0..0", "1"} {
			hint := fmt.Sprintf("%s: \\s %s\n", r.shards[pos].Label, sel)
			if !strings.Contains(log.String(), hint) {
				t.Fatalf("missing hint %q in %q", hint, log.String())
			}
			target(sel)
			if len(r.targets) != 1 || r.targets[0].Position != pos {
				t.Fatalf("hint %q selected %v", hint, r.targets)
			}
		}
	})
	t.Run("find_only_matching_position", func(t *testing.T) {
		original := r.shards
		r.shards = append([]cluster.Shard(nil), original...)
		defer func() { r.shards = original; target("all") }()
		for i := range r.shards {
			r.shards[i].Label = fmt.Sprintf("0,%d", i)
		}
		target("all")
		if e := run(`\find sixth_find id=1`); e != nil || r.foundSelector != "1..1" || len(r.targets) != 1 || r.targets[0].Position != 1 {
			t.Fatal(e, r.foundSelector, log.String())
		}
		if sel := shardSelectorFromChoice(shardMenuLabels(r.shards)[1]); sel != r.foundSelector {
			t.Fatal(sel)
		}
		results, e := r.execWrite("update sixth_find set v=v+10", true)
		if e != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatal(e, results)
		}
		for i, want := range []string{"41", "51", "41"} {
			if got := value(i, "select v from sixth_find"); got != want {
				t.Fatal(i, got)
			}
		}
	})
	t.Run("review_changed_write", func(t *testing.T) {
		target("0")
		const old = "update sixth_find set v=v+100 --\nwhere false"
		if err := r.queries.Set("sixth", old); err != nil {
			t.Fatal(err)
		}
		if err := run(`\queries`); err != nil {
			t.Fatal(err)
		}
		before := log.String()
		other, err := store.LoadQueries()
		if err != nil {
			t.Fatal(err)
		}
		if err = other.Set("sixth", strings.ReplaceAll(old, "\n", " ")); err != nil {
			t.Fatal(err)
		}
		if err = run(`\run sixth`); err == nil || value(0, "select v from sixth_find") != "41" {
			t.Fatal(err, log.String())
		}
		if err = run(`\queries`); err != nil || before == log.String() {
			t.Fatal(err, log.String())
		}
		if err = run(`\run sixth`); err != nil || value(0, "select v from sixth_find") != "141" {
			t.Fatal(err, log.String())
		}
	})
	t.Run("index_renames", func(t *testing.T) {
		target("0")
		for i, tail := range []string{"alter table sixth_find add constraint final6 unique using index tmp6", "alter index tmp6 rename to final6", "alter index public.tmp6 rename to final6", `alter index "public"."tmp6" rename to "middle.6"; alter index "middle.6" rename to final6`} {
			sql := "create unique index if not exists tmp6 on public.sixth_find(v); " + tail
			path := filepath.Join(dir, fmt.Sprintf("rename%d.sql", i))
			if e := os.WriteFile(path, []byte(sql), 0600); e != nil {
				t.Fatal(e)
			}
			cmd := `\migrate --allowed `
			if i == 2 {
				cmd = `\i --allowed `
			}
			if e := run(cmd + `"` + path + `"`); e != nil || value(0, "select to_regclass('final6')::text") != "final6" {
				t.Fatal(e, log.String())
			}
			drop := "drop index final6"
			if i == 0 {
				drop = "alter table sixth_find drop constraint final6"
			}
			mustExec(t, r.mgr, r.shards[0], drop)
		}
	})
	t.Run("catalog_failures", func(t *testing.T) {
		target("0..1")
		for _, offline := range []bool{false, true} {
			if offline {
				for i := range r.targets {
					r.targets[i].DB = "sixth_no_such_db"
				}
			}
			if e := run(`\diff sixth_missing`); e == nil || strings.Contains(log.String(), "identical") {
				t.Fatal(e, log.String())
			}
		}
	})
	t.Run("drift_and_plans", func(t *testing.T) {
		target("0..1")
		for i, s := range r.targets {
			policy, labels := "permissive", "'a,b','c'"
			if i == 1 {
				policy, labels = "restrictive", "'a','b,c'"
			}
			mustExec(t, r.mgr, s, fmt.Sprintf(`create table sixth_pol(id int);
 alter table sixth_pol enable row level security;
 create policy access6 on sixth_pol as %s using (true);
 create table sixth_tr(id int);
 create function sixth_fn() returns trigger language plpgsql as $$begin return null;end$$;
 create trigger ignore6 before insert on sixth_tr for each row execute function sixth_fn();
 create procedure sixth_proc() language plpgsql as $$begin raise notice '%d';end$$;
 create type sixth_enum as enum(%s);
 create table sixth_plan as select generate_series(1,10000) as id; analyze sixth_plan`, policy, i, labels))
			defer cleanupExec(r.mgr, s, "drop table sixth_plan,sixth_tr,sixth_pol;drop function sixth_fn();drop procedure sixth_proc();drop type sixth_enum")
		}
		mustExec(t, r.mgr, r.targets[1], "alter table sixth_tr disable trigger ignore6")
		mustExec(t, r.mgr, r.targets[0], "create index on sixth_plan(id)")
		for _, name := range []string{"sixth_pol", "sixth_tr"} {
			if e := run(`\diff ` + name); e != nil || !strings.Contains(log.String(), "DRIFT") {
				t.Fatal(name, e, log.String())
			}
		}
		if e := run(`\explain --all select * from sixth_plan where id=12`); e != nil || strings.Count(log.String(), "(variant)") != 2 || strings.Contains(log.String(), "majority") || strings.Contains(log.String(), "(outlier)") {
			t.Fatal(e, log.String())
		}
		target("1")
		if e := run(`\compare svc/local`); e != nil || !strings.Contains(log.String(), "sixth_proc") || !strings.Contains(log.String(), "sixth_enum") {
			t.Fatal(e, log.String())
		}
	})
	t.Run("grep_and_output", func(t *testing.T) {
		target("0..1")
		if err := r.execRead("select 123.45::numeric as n, '2024-01-01'::date as d"); err != nil {
			t.Fatal(err)
		}
		for _, pat := range []string{"123.45", "2024-01-01"} {
			if e := run(`\grep ` + pat); e != nil || !strings.Contains(log.String(), "2 of 2") {
				t.Fatal(e, log.String())
			}
		}
		closed, e := os.CreateTemp(dir, "closed")
		if e != nil {
			t.Fatal(e)
		}
		if e = closed.Close(); e != nil {
			t.Fatal(e)
		}
		for _, format := range []string{"table", "csv", "json", "envelope"} {
			e = Query(r.cfg, "svc/local/0..1", "select 1/(current_database()='shard_0')::int", QueryOptions{Format: format}, closed)
			var partial *PartialError
			if !errors.Is(e, os.ErrClosed) || errors.As(e, &partial) {
				t.Fatal(format, e)
			}
		}
	})
}
