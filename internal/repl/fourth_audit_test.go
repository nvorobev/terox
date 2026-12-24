package repl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/db"
	"terox/internal/export"
	"terox/internal/store"
)

func TestCopyUnconfirmedDoesNotPromiseRollback(t *testing.T) {
	err := copyFromError("input.csv", fmt.Errorf("commit: %w", db.ErrUnconfirmed))
	if strings.Contains(err.Error(), "rolled back") || !strings.Contains(err.Error(), "before retrying") {
		t.Fatal(err)
	}
	if !strings.Contains(copyFromError("input.csv", io.EOF).Error(), "rolled back") {
		t.Fatal("missing rollback for failed input")
	}
}

func TestSavingFromStaleSession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	q, err := store.LoadQueries()
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Set("desktop", "select 12"); err != nil {
		t.Fatal(err)
	}
	if _, err = r.runMeta(`\save terminal select 23`); err != nil {
		t.Fatal(err)
	}
	if err = q.Set("desktop", "select 42"); err != nil {
		t.Fatal(err)
	}
	if _, err = r.runMeta(`\run desktop`); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal(err)
	}
	if err = r.queries.Delete("desktop"); err == nil {
		t.Fatal("stale delete")
	}
	if err = r.queries.Set("desktop", "select 13"); err == nil {
		t.Fatal("stale update")
	}
	if _, err = r.runMeta(`\queries`); err != nil || r.queries.M["desktop"] != "select 42" {
		t.Fatal(err)
	}
	fresh, err := store.LoadQueries()
	if err != nil || fresh.M["desktop"] != "select 42" || fresh.M["terminal"] != "select 23" {
		t.Fatal(fresh, err)
	}
}

func TestLiveFileRecoveryAndComparison(t *testing.T) {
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
	if err = r.applyTarget("svc/local/0"); err != nil {
		t.Fatal(err)
	}
	a, b := r.shards[0], r.shards[1]
	mustExec(t, r.mgr, a, `CREATE TABLE audit_values(v int); INSERT INTO audit_values VALUES(40);
 CREATE TABLE audit_compare(v int[], x int DEFAULT 1 CHECK(x>0));
 CREATE TABLE audit_csv(shard text,a text,b text)`)
	defer cleanupExec(r.mgr, a, "drop table audit_values,audit_compare,audit_csv")
	mustExec(t, r.mgr, b, "CREATE TABLE audit_compare(v text[], x int DEFAULT 2 CHECK(x<0))")
	defer cleanupExec(r.mgr, b, "drop table audit_compare")
	file := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return `"` + path + `"`
	}
	run := func(command string) error { _, err := r.runMeta(command); return err }
	value := func(sql string) string {
		t.Helper()
		res, failed := r.docQuery(a, sql)
		if failed || res == nil || len(res.Rows) != 1 {
			t.Fatal(sql, res)
		}
		return fmt.Sprint(res.Rows[0])
	}

	partial := file("partial.sql", "BEGIN; UPDATE audit_values SET v=v+1; COMMIT; SELECT 1/0;")
	for _, arg := range []string{"", "--resume "} {
		if err = run(`\i --allowed ` + arg + partial); err == nil || !strings.Contains(err.Error(), "unconfirmed") {
			t.Fatal(err)
		}
		if got := value("select v from audit_values"); got != "[41]" {
			t.Fatal(got)
		}
	}
	open := file("open.sql", "BEGIN; UPDATE audit_values SET v=v+10;")
	for _, arg := range []string{"", "--resume "} {
		if err = run(`\i --allowed ` + arg + open); err == nil || len(r.applied.Shards("svc/local", "open.sql")) > 0 {
			t.Fatal(err)
		}
		if got := value("select v from audit_values"); got != "[41]" {
			t.Fatal(got)
		}
	}

	for _, sql := range []string{"begin;select 1;commit", "set search_path to public"} {
		if err = run(`\migrate --allowed ` + file("refused.sql", sql)); err != errWriteRefused {
			t.Fatal(sql, err)
		}
	}
	procedure := file("implicit.sql", `/* no client-side COMMIT tag */ DO $$ BEGIN UPDATE audit_values SET v=v+1; COMMIT; PERFORM 1/0; END $$`)
	for _, arg := range []string{"", "--resume "} {
		if err = run(`\i --allowed ` + arg + procedure); err == nil || !strings.Contains(err.Error(), "unconfirmed") {
			t.Fatal(err)
		}
		if got := value("select v from audit_values"); got != "[42]" {
			t.Fatal(got)
		}
	}

	mustExec(t, r.mgr, a, "insert into audit_values values (42)")
	ix := file("bad.sql", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS "Audit index" ON public.audit_values(v)`)
	for _, arg := range []string{"", "--resume ", "--force "} {
		if err = run(`\migrate --allowed ` + arg + ix); err == nil || !strings.Contains(err.Error(), "unconfirmed") {
			t.Fatal(arg, err)
		}
		if got := value(`select indisvalid from pg_index where indexrelid='public."Audit index"'::regclass`); got != "[false]" {
			t.Fatal(got)
		}
	}
	mustExec(t, r.mgr, a, `drop index "Audit index";create index "Audit index" on audit_values(v)`)
	if err = run(`\migrate --allowed --force ` + ix); err == nil || !strings.Contains(err.Error(), "uniqueness") {
		t.Fatal(err)
	}
	mustExec(t, r.mgr, a, `drop index "Audit index";truncate audit_values`)
	if err = run(`\migrate --allowed --force ` + ix); err != nil {
		t.Fatal(err)
	}

	log.Reset()
	if err = r.retarget("1"); err != nil {
		t.Fatal(err)
	}
	if err = r.doCompare([]string{"svc/local"}); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"audit_compare.v", "integer[]", "text[]", "DEFAULT 1", "DEFAULT 2", "audit_compare_x_check"} {
		if !strings.Contains(log.String(), part) {
			t.Fatalf("missing %s: %s", part, log.String())
		}
	}
	if err = Query(r.cfg, "svc/local/0..1", "select v from audit_compare", QueryOptions{Mode: "aggregate"}, io.Discard); err == nil || !strings.Contains(err.Error(), "type drift") {
		t.Fatal(err)
	}
	if err = r.retarget("0"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = Query(r.cfg, "svc/local/0", "select ''::text as a,null::text as b", QueryOptions{Format: "csv"}, &out); err != nil {
		t.Fatal(err)
	}
	if err = run(`\copy audit_csv from ` + file("round.csv", out.String()) + " csv"); err != nil {
		t.Fatal(err)
	}
	if got := value("select a='',b is null from audit_csv"); got != "[true true]" {
		t.Fatal(got)
	}
}

func TestLiveQuorumAndAggregateTypes(t *testing.T) {
	auditLive(t)
	cfg := regressionConfig()
	run := func(target, mode, sql string) (export.Envelope, error) {
		t.Helper()
		var out bytes.Buffer
		var env export.Envelope
		err := Query(cfg, "svc/local/"+target, sql, QueryOptions{Format: "envelope", Mode: mode}, &out)
		if err == nil {
			dec := json.NewDecoder(&out)
			dec.UseNumber()
			err = dec.Decode(&env)
		}
		return env, err
	}
	for _, pair := range [][2]string{{"ARRAY[[1,2],[3,4]]", "ARRAY[1,2,3,4]"}, {"'[0:0]={1}'::int[]", "'{1}'::int[]"}, {"ARRAY['a b','c']", "ARRAY['a','b c']"}, {"ARRAY[NULL::text]", "ARRAY['NULL']"}} {
		sql := "select case when current_database()='shard_0' then " + pair[0] + " else " + pair[1] + " end as v order by 1"
		if _, err := run("0..1", "quorum", sql); err == nil || !strings.Contains(err.Error(), "no majority") {
			t.Fatal(sql, err)
		}
		if env, err := run("0..1", "aggregate", sql); err != nil || env.Rows[0][0] != nil {
			t.Fatal(sql, env, err)
		}
	}
	env, err := run("0..1", "quorum", `select n,array[n] as numbers,decode('ff','hex') as binary_value,decode('5c786666','hex') as literal,array['infinity'::date] as dates,'-infinity'::timestamp from (select case when current_database()='shard_0' then 1.0 else 1.00 end n) a order by 1`)
	if err != nil || env.Rows[0][3] != `\xff` || env.Rows[0][4] != `\x5c786666` || fmt.Sprint(env.Rows[0][5]) != "[infinity]" || env.Rows[0][6] != "-infinity" {
		t.Fatal(env, err)
	}
	env, err = run("0..1", "quorum", "select 'NaN'::float4,'NaN'::float8,ARRAY[[1,2],[3,4]] as v order by 1")
	if err != nil || env.Quorum == nil || env.Quorum.Agree != 2 || fmt.Sprint(env.Rows[0][3]) != "[[1 2] [3 4]]" {
		t.Fatal(env, err)
	}
	env, err = run("all", "quorum", "select current_database() <> 'shard_2' as flag order by 1")
	if err != nil || env.Quorum == nil || env.Quorum.Agree != 2 || env.Quorum.Responding != 3 || fmt.Sprint(env.Quorum.Diverged) != "[shard_2]" || len(env.Warnings) == 0 {
		t.Fatal(env, err)
	}
	env, err = run("0..1", "aggregate", "select case when current_database()='shard_0' then true end as flag, case when current_database()='shard_0' then 5 end as count")
	if err != nil || env.Rows[0][0] != nil || fmt.Sprint(env.Rows[0][1]) != "5" {
		t.Fatal(env, err)
	}
	env, err = run("0..1", "aggregate", "select 9223372036854775807::bigint as n,true as ok,99.99::numeric(4,2) as price")
	if err != nil || fmt.Sprint(env.Rows[0]) != "[18446744073709551614 true 199.98]" || env.Rows[0][1] != true || env.Schema[0].TypeName != "numeric" || env.Schema[1].TypeName != "bool" || env.Schema[2].TypeName != "numeric" {
		t.Fatal(env, err)
	}
}
