package repl

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/cluster"
	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/migration"
	"terox/internal/render"
)

func TestHistoryRoundTripAcrossEditors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	r := &REPL{histDir: filepath.Join(dir, "terox"), out: io.Discard}
	sql := "UPDATE t SET v='a\nb' -- comment\nWHERE id=1;"
	if err := RecordGUIHistory("test", sql); err != nil {
		t.Fatal(err)
	}
	if err := r.switchHistory("test"); err != nil {
		t.Fatal(err)
	}
	r.recordHistory(sql + "\n-- saved")
	r.recordHistory("alter role u password 'secret'")
	hist, err := GUIHistory("test", 10)
	if err != nil || len(hist) != 2 || hist[1] != sql || hist[0] != sql+"\n-- saved" {
		t.Fatalf("%q %v", hist, err)
	}
	if got := decodeHistory("select 1;"); got != "select 1;" {
		t.Fatal(got)
	}
}
func TestNumericShardAndCatalogReset(t *testing.T) {
	shards, err := cluster.Expand(&config.Storage{HostTemplate: "pg-{p1}", Count: 3})
	if err != nil {
		t.Fatal(err)
	}
	r := &REPL{out: io.Discard, shards: shards, targets: shards[1:2], serverVer: 140000}
	if err = r.retarget(r.currentSelector()); err != nil || r.targets[0].Position != 1 || r.serverVer != 0 {
		t.Fatal(err, r.targets)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r.service = "s"
	r.storage = "db"
	if err = r.doShardSets([]string{"save", "second"}); err != nil {
		t.Fatal(err)
	}
	if err = r.retarget("@second"); err != nil || r.targets[0].Host != shards[1].Host {
		t.Fatal(err, r.targets)
	}
	r.shards = shards[:1]
	if r.resolveTargets("998") == nil {
		t.Fatal("invalid selector accepted")
	}
}
func TestQuorumDoesNotCountTruncationOrAmbiguousCells(t *testing.T) {
	results := []db.ShardResult{}
	for _, pair := range [][]any{{"a b", "c"}, {"a", "b c"}, {"a", "b c"}} {
		results = append(results, db.ShardResult{Result: &db.Result{Columns: []string{"x", "y"}, Rows: [][]any{pair}}})
	}
	results[2].Result.Truncated = true
	if _, agree, ok := quorumAgreement(results); agree != 1 || ok != 2 {
		t.Fatal(agree, ok)
	}
	results[2].Result.Truncated = false
	if _, agree, _ := quorumAgreement(results); agree != 2 {
		t.Fatal(agree)
	}
}
func regressionConfig() *config.Config {
	cfg := &config.Config{}
	cfg.Defaults()
	cfg.Services["svc"] = &config.Service{Storages: map[string]*config.Storage{"local": {HostTemplate: auditHost(), DBTemplate: "shard_{p}", Port: 55432, User: "postgres", Password: "secret", SSLMode: "disable", Count: 3}}}
	return cfg
}
func TestPreviewRejectsUnboundedProdAndBrokenLedger(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg := regressionConfig()
	cfg.MigrationTimeout = 0
	st := cfg.Services["svc"].Storages["local"]
	st.Prod = true
	path := filepath.Join(dir, "prod.sql")
	if err := os.WriteFile(path, []byte("CREATE INDEX CONCURRENTLY ix ON t(id)"), 0600); err != nil {
		t.Fatal(err)
	}
	preview := func() error { return MigratePreview(cfg, "svc/local/all", path, MigrateOptions{}, io.Discard) }
	if err := preview(); err == nil || !strings.Contains(err.Error(), "time bound") {
		t.Fatal(err)
	}
	st.Prod = false
	if err := preview(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terox", "applied.json"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := preview(); err == nil {
		t.Fatal("broken ledger accepted")
	}
}
func TestLiveCLIRevisionExportAndPrecision(t *testing.T) {
	auditLive(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg := regressionConfig()
	r, err := newSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	r.writeMode = true
	if err = r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	for _, s := range r.targets {
		mustExec(t, r.mgr, s, "create table public._terox_audit_revision(v integer)")
		defer cleanupExec(r.mgr, s, "drop table public._terox_audit_revision")
	}
	file := filepath.Join(dir, "once.sql")
	migrate := func(value int, force, canary, resume bool) {
		t.Helper()
		if err := os.WriteFile(file, []byte(fmt.Sprintf("insert into public._terox_audit_revision values (%d)", value)), 0600); err != nil {
			t.Fatal(err)
		}
		err := r.runMigrationFile(true, migrateOpts{path: file, force: force, canary: canary, resume: resume})
		if canary {
			if err == nil || !strings.Contains(err.Error(), "2 pending") {
				t.Fatalf("expected paused canary: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
	migrate(41, false, false, false)
	migrate(42, true, true, false)
	migrate(42, false, false, true)
	var out bytes.Buffer
	if err := Query(cfg, "svc/local/all", "select sum(v) from public._terox_audit_revision", QueryOptions{Format: "csv"}, &out); err != nil || strings.Count(out.String(), "83") != 3 {
		t.Fatal(err, out.String())
	}
	if err := Query(cfg, "svc/local/0..1", "select case when current_database()='shard_0' then 'a b' else 'a' end, case when current_database()='shard_0' then 'c' else 'b c' end", QueryOptions{Mode: "quorum"}, io.Discard); err == nil || !strings.Contains(err.Error(), "no majority") {
		t.Fatalf("ambiguous quorum: %v", err)
	}
	out.Reset()
	if err = Query(cfg, "svc/local/0..1", "select case when current_database()='shard_0' then 9007199254740993 else 9007199254740992 end as id", QueryOptions{Format: "csv", Mode: "merge-sort", OrderBy: "id:asc"}, &out); err != nil || !strings.Contains(out.String(), "9007199254740992") || strings.Index(out.String(), "9007199254740992") >= strings.Index(out.String(), "9007199254740993") {
		t.Fatal(err, out.String())
	}
	if err := r.execRead("select 1/(case when current_database()='shard_1' then 0 else 1 end) as id"); err == nil {
		t.Fatal("expected partial failure")
	}
	path := filepath.Join(dir, "test.csv")
	if err = r.doExport([]string{"csv", path}); err == nil || !strings.Contains(err.Error(), "shard_1") {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("partial file created")
	}
	sql := `select '{"id":9007199254740993}'::jsonb as payload`
	out.Reset()
	if err = Query(cfg, "svc/local/0", sql, QueryOptions{Format: "json"}, &out); err != nil || !strings.Contains(out.String(), `"id": 9007199254740993`) {
		t.Fatal(err, out.String())
	}
	ctx, cancel := auditCtx()
	defer cancel()
	for _, typ := range []string{"json", "jsonb"} {
		var got string
		arraySQL := `select array['{"n":9007199254740993}'::` + typ + `]`
		err = r.mgr.StreamRead(ctx, r.targets[0], arraySQL, func([]db.Column) {}, func(row []any) error { got = render.FormatValue(row[0]); return nil })
		if err != nil || !strings.HasPrefix(got, "[{") || !strings.Contains(got, "9007199254740993") {
			t.Fatal(got, err)
		}
	}
	var streamed string
	err = r.mgr.StreamRead(ctx, r.targets[0], sql, func([]db.Column) {}, func(row []any) error { streamed = render.FormatValue(row[0]); return nil })
	if err != nil || !strings.Contains(streamed, "9007199254740993") {
		t.Fatal(err, streamed)
	}
}

func TestTimeoutRejectsOverflowBeforeChangingSession(t *testing.T) {
	r := &REPL{out: io.Discard, stmtTimeout: "2min"}
	for _, v := range []string{"08", "08s", "08ms", "09min", "010s", "365d", "2147483648", "2147483648000us", "999999999999h"} {
		if err := r.setTimeout([]string{v}); err == nil || r.stmtTimeout != "2min" {
			t.Fatalf("timeout %s: %v %q", v, err, r.stmtTimeout)
		}
		if _, err := migration.BuildTransactional("select 1", "", v, ""); err == nil {
			t.Fatalf("migration accepted %s", v)
		}
	}
	if err := r.setTimeout([]string{"2147483647ms"}); err != nil {
		t.Fatal(err)
	}
}

func TestLiveCLIUnconfirmedStages(t *testing.T) {
	auditLive(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	r.writeMode = true
	if err = r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	for _, sh := range r.targets {
		mustExec(t, r.mgr, sh, "create table _reaudit(v int); insert into _reaudit values(41)")
		defer cleanupExec(r.mgr, sh, "drop table _reaudit")
	}
	sql := "update _reaudit set v=v+1"
	file := filepath.Join(dir, "once.sql")
	if err = os.WriteFile(file, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	if err = r.applied.StartStage("svc/local", "once.sql", migration.Checksum(sql), nil, r.targets[2:]); err != nil {
		t.Fatal(err)
	}
	mustExec(t, r.mgr, r.targets[2], sql)
	if err = r.retarget("0"); err != nil {
		t.Fatal(err)
	}
	if err = r.runMigrationFile(true, migrateOpts{path: file, force: true}); err != nil {
		t.Fatal(err)
	}
	if err = r.retarget("all"); err != nil {
		t.Fatal(err)
	}
	if err = r.runMigrationFile(true, migrateOpts{path: file, resume: true}); err == nil || !strings.Contains(err.Error(), "shard_2") {
		t.Fatal(err)
	}
	var result bytes.Buffer
	if err = Query(r.cfg, "svc/local/2", "select v from _reaudit", QueryOptions{Format: "csv"}, &result); err != nil || !strings.Contains(result.String(), "42") {
		t.Fatal(result.String(), err)
	}

	if err = r.retarget("0"); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(dir, "partial.sql")
	if err = os.WriteFile(file, []byte("create index concurrently reaudit_idx on _reaudit(v);create index concurrently missing_idx on _reaudit(missing)"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = r.runMigrationFile(true, migrateOpts{path: file}); err == nil || !strings.Contains(err.Error(), "1 of 2 statements committed") {
		t.Fatal(err)
	}
	if err = r.runMigrationFile(true, migrateOpts{path: file, resume: true}); err == nil || !strings.Contains(err.Error(), "unconfirmed migration") {
		t.Fatal(err)
	}
}

func TestSavedPositionBeforeLabelCollision(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r := &REPL{out: io.Discard, service: "svc", storage: "local"}
	var err error
	r.shards, err = cluster.Expand(&config.Storage{HostTemplate: "pg-node{p1}", Count: 3})
	if err != nil {
		t.Fatal(err)
	}
	r.targets = r.shards[1:2]
	if err = r.doShardSets([]string{"save", "second"}); err != nil {
		t.Fatal(err)
	}
	r.shards, err = cluster.Expand(&config.Storage{HostTemplate: "pg-{p1}", Count: 3})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.retarget("@second"); err != nil || r.targets[0].Position != 1 {
		t.Fatal(err, r.targets)
	}
}

func TestLiveCLIRebindAndStreamSchema(t *testing.T) {
	auditLive(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg := regressionConfig()
	r, err := newSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	r.writeMode = true
	const target = "svc/local/0"
	if err = r.applyTarget(target); err != nil {
		t.Fatal(err)
	}
	shard := r.targets[0]
	mustExec(t, r.mgr, shard, "create table _terox_stream(x int);insert into _terox_stream values(41),(51)")
	defer cleanupExec(r.mgr, shard, "drop table _terox_stream")
	file := filepath.Join(dir, "inc.sql")
	if err = os.WriteFile(file, []byte("update _terox_stream set x=x+1"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if i == 1 {
			st := cfg.Services["svc"].Storages["local"]
			st.DBTemplate = "shard_0"
			st.Count = 1
			if err = r.applyTarget(target); err != nil {
				t.Fatal(err)
			}
			if r.targets[0].Label == shard.Label {
				t.Fatal("expected relabel")
			}
		}
		if err = r.runMigrationFile(true, migrateOpts{path: file, resume: true}); err != nil {
			t.Fatal(err)
		}
	}
	r.maxRows = 1
	if err := r.execRead("select * from _terox_stream order by 1"); err != nil {
		t.Fatal(err)
	}
	if !r.lastTruncated {
		t.Fatal("expected truncation")
	}
	path := filepath.Join(dir, "rows.json")
	if err = r.doExport([]string{"json", path}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("42")) || !bytes.Contains(data, []byte("52")) {
		t.Fatal(err, string(data))
	}
	for _, ddl := range []string{"alter table _terox_stream alter x type bigint", "alter table _terox_stream rename column x to new_x;alter table _terox_stream add column extra int default 10"} {
		if err := r.execRead("select * from _terox_stream order by 1"); err != nil {
			t.Fatal(err)
		}
		mustExec(t, r.mgr, r.targets[0], ddl)
		for _, format := range []string{"json", "csv"} {
			if err = r.doExport([]string{format, path}); err == nil || !strings.Contains(err.Error(), "schema changed") {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
				t.Fatal(err, string(got))
			}
		}
	}
}

func TestLiveCLIMergeSpecialAndExactAggregate(t *testing.T) {
	auditLive(t)
	cfg := regressionConfig()
	for _, tc := range []struct{ sql, want string }{
		{"select '001'::text as n", "001"},
		{"select 9007199254740993.1::numeric as n", "18014398509481986.2"},
		{"select 9223372036854775807::bigint as n", "18446744073709551614"},
	} {
		for _, format := range []string{"csv", "json"} {
			var out bytes.Buffer
			if err := Query(cfg, "svc/local/0..1", tc.sql, QueryOptions{Mode: "aggregate", Format: format}, &out); err != nil || !strings.Contains(out.String(), tc.want) {
				t.Fatal(err, out.String())
			}
		}
	}
	for _, typ := range []string{"float8", "numeric"} {
		sql := "select case when current_database()='shard_0' then '-Infinity'::" + typ + " else 1::" + typ + " end as n"
		for _, order := range []string{"asc", "desc"} {
			var out bytes.Buffer
			if err := Query(cfg, "svc/local/0..1", sql, QueryOptions{Mode: "merge-sort", OrderBy: "n:" + order, Format: "csv"}, &out); err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			if len(lines) != 3 || strings.Contains(lines[1], "-Inf") != (order == "asc") {
				t.Fatal(typ, order, out.String())
			}
		}
	}
}
