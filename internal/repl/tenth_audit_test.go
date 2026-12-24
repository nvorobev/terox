package repl

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/explain"
)

const tenthPlan = `[{"Plan":{"Node Type":"Result"}}]`

func TestTenthPlanFiles(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := plansDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("shape", func(t *testing.T) {
		for _, s := range []string{`[null]`, `[{}]`, `[{"Plan":null}]`, `[{"Plan":{"Node Type":"Result"}},{}]`} {
			if _, err := explain.Parse(s); err == nil {
				t.Errorf("accepted %s", s)
			}
		}
	})
	t.Run("query", func(t *testing.T) {
		for _, s := range []string{"", "-- comment", "select 1; select 2"} {
			if err := GUISavePlanBaseline(GUISaveBaselineRequest{Name: "bad", SQL: s, PlanJSON: tenthPlan, Overwrite: true}); err == nil {
				t.Errorf("saved %q", s)
			}
		}
	})
	t.Run("orphan", func(t *testing.T) {
		path := filepath.Join(dir, "orphan.sql")
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := GUISavePlanBaseline(GUISaveBaselineRequest{Name: "orphan", SQL: "select 2", PlanJSON: tenthPlan}); err == nil {
			t.Error("overwrote orphan")
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "original" {
			t.Fatal(string(b), err)
		}
	})
	t.Run("partial", func(t *testing.T) {
		path := filepath.Join(dir, "partial")
		if err := os.WriteFile(path+".sql", []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path+".env", 0700); err != nil {
			t.Fatal(err)
		}
		if err := GUISavePlanBaseline(GUISaveBaselineRequest{Name: "partial", SQL: "select 1", PlanJSON: tenthPlan, Overwrite: true}); err == nil {
			t.Fatal("missing error")
		}
		if b, err := os.ReadFile(path + ".sql"); err != nil || string(b) != "original" {
			t.Fatal(string(b), err)
		}
		if _, err := os.Stat(path + ".json"); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	})
	t.Run("concurrent", func(t *testing.T) {
		done := make(chan error, 12)
		for i := 0; i < cap(done); i++ {
			go func() {
				done <- GUISavePlanBaseline(GUISaveBaselineRequest{Name: "one", SQL: "select 1", PlanJSON: tenthPlan})
			}()
		}
		successes := 0
		for i := 0; i < cap(done); i++ {
			if err := <-done; err == nil {
				successes++
			} else if !strings.Contains(err.Error(), "already exists") {
				t.Fatal(err)
			}
		}
		if successes != 1 {
			t.Fatalf("saved %d times", successes)
		}
	})
	t.Run("missingSQL", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "missing.json"), []byte(tenthPlan), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := GUIComparePlanBaseline("missing", tenthPlan); err == nil {
			t.Fatal("missing SQL treated as empty")
		}
	})
	t.Run("legacy", func(t *testing.T) {
		for _, name := range []string{"legacy", "broken"} {
			if err := os.WriteFile(filepath.Join(dir, name+".sql"), []byte("select 42"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "legacy.json"), []byte(`[{"Plan":{"Node Type":"Result","Actual Total Time":0}}]`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("[null]"), 0600); err != nil {
			t.Fatal(err)
		}
		list, err := GUIPlanBaselines()
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, b := range list {
			switch b.Name {
			case "legacy":
				found = b.Analyzed
			case "broken", "missing":
				t.Error("incomplete plan listed", b.Name)
			}
		}
		if !found {
			t.Fatal("missing legacy ANALYZE marker")
		}
	})
	t.Run("fileAlias", func(t *testing.T) {
		if err := validateGUIReadOnlyCommand(`\explain --file plan.json`); err == nil {
			t.Fatal("file alias accepted")
		}
	})
}

func TestLiveTenthCLI(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var out bytes.Buffer
	r.out = &out
	if err = r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	run := func(cmd string) error { out.Reset(); _, e := r.runMeta(cmd); return e }
	dir, err := plansDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("shard", func(t *testing.T) {
		label := r.targets[1].Label
		mustExec(t, r.mgr, r.targets[1], "create view public._terox_tenth_only as select 1 as n")
		defer cleanupExec(r.mgr, r.targets[1], "drop view public._terox_tenth_only")
		if err := run(`\explain save target --shard ` + label + ` select * from public._terox_tenth_only`); err != nil {
			t.Fatal(err)
		}
		if err := run(`\explain save target --shard ` + label + ` select 'a  b'`); err != nil {
			t.Fatal(err)
		}
		saved, e := loadBaseline("target")
		if e != nil || saved.query != "select 'a  b'" {
			t.Fatal(saved.query, e)
		}
		env := readBaselineEnvelope(dir, "target")
		if env.Target != label || env.DB != r.targets[1].DB {
			t.Fatal(env)
		}
		if err := run(`\explain compare target`); err != nil || !strings.Contains(out.String(), "environmental") {
			t.Fatal(err, out.String())
		}
	})
	t.Run("flags", func(t *testing.T) {
		for _, cmd := range []string{`\explain save unexpected --all select 1`, `\explain save unexpected --shard unknown select 1`, `\explain save unexpected analyze --generic-plan select 1`, `\explain --first --all select 1`, `\explain save unexpected --sample 2 select 1`} {
			if err := run(cmd); err == nil {
				t.Error(cmd)
			}
		}
	})
	t.Run("files", func(t *testing.T) {
		if err := run(`\explain save good select 1`); err != nil {
			t.Fatal(err)
		}
		for _, ext := range []string{".json", ".sql", ".env"} {
			if info, e := os.Stat(filepath.Join(dir, "good"+ext)); e != nil || info.Mode().Perm()&0077 != 0 {
				t.Error(info, e)
			}
		}
		p := filepath.Join(dir, "my plan.json")
		if err := os.WriteFile(p, []byte(tenthPlan), 0600); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range []string{`\explain --file "` + p + `"`, `\explain diff "` + p + `" "` + p + `"`} {
			if err := run(cmd); err != nil {
				t.Error(cmd, err)
			}
		}
		for _, cmd := range []string{`\explain compare good extra`, `\explain -f ` + filepath.Join(dir, "good.json") + " extra"} {
			if err := run(cmd); err == nil {
				t.Error(cmd)
			}
		}
	})
	t.Run("partial", func(t *testing.T) {
		if err := os.Mkdir(filepath.Join(dir, "blocked.env"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := run(`\explain save blocked select 1`); err == nil {
			t.Fatal("ignored env write failure")
		}
		if _, err := os.Stat(filepath.Join(dir, "blocked.json")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	})
	t.Run("errors", func(t *testing.T) {
		if err := run(`\explain select * from missing_tenth_relation`); err == nil || !strings.Contains(err.Error(), "missing_tenth_relation") {
			t.Fatal(err)
		}
	})
	t.Run("count", func(t *testing.T) {
		for _, cmd := range []string{`\count items.users where true group by id`, `\find items.users true limit 0`, `\count missing_tenth_relation`} {
			if err := run(cmd); err == nil {
				t.Error(cmd, out.String())
			}
		}
	})
	t.Run("quoted", func(t *testing.T) {
		for _, sh := range r.targets {
			if _, err := r.mgr.Exec(context.Background(), sh, `create view public."a ""quoted"" table" as select 'a  b'::text as value`, false); err != nil {
				t.Fatal(err)
			}
			defer func() { _, _ = r.mgr.Exec(context.Background(), sh, `drop view public."a ""quoted"" table"`, false) }()
		}
		for _, cmd := range []string{`\count `, `\find `} {
			if err := run(cmd + "public.\"a \"\"quoted\"\" table\" WHERE\tvalue = 'a  b'"); err != nil {
				t.Fatal(err, out.String())
			}
			if cmd == `\count ` && !strings.Contains(out.String(), "TOTAL: 3") {
				t.Fatal(out.String())
			}
		}
	})
	t.Run("pkey", func(t *testing.T) {
		s := r.targets[0]
		mustExec(t, r.mgr, s, `create table public._terox_tenth_composite(a int,b int,primary key(a,b))`)
		defer cleanupExec(r.mgr, s, "drop table public._terox_tenth_composite")
		if err := run(`\count public._terox_tenth_composite 42`); err == nil {
			t.Fatal("guessed composite primary key")
		}
		mustExec(t, r.mgr, s, `create table public._terox_tenth_pk("item key" int, note text,primary key ("item key") include (note)); insert into public._terox_tenth_pk values(42,'hello')`)
		defer cleanupExec(r.mgr, s, "drop table public._terox_tenth_pk")
		if err := r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := r.applyTarget("svc/local/all"); err != nil {
				t.Error(err)
			}
		}()
		if err := run(`\count public._terox_tenth_pk.note='hello'`); err == nil {
			t.Error("INCLUDE column accepted as part of primary key")
		}
		if err := run(`\count public._terox_tenth_pk 42`); err != nil || !strings.Contains(out.String(), "TOTAL: 1") {
			t.Fatal(err, out.String())
		}
	})
	t.Run("timeout", func(t *testing.T) {
		s := r.targets[0]
		mustExec(t, r.mgr, s, `create function public._terox_tenth_delay() returns int language plpgsql immutable as $$begin perform pg_sleep(0.25); return 42; end$$`)
		defer cleanupExec(r.mgr, s, "drop function public._terox_tenth_delay()")
		old := r.stmtTimeout
		defer func() { r.stmtTimeout = old }()
		r.stmtTimeout = "40ms"
		if err := run(`\explain --first select public._terox_tenth_delay()`); err == nil || !strings.Contains(err.Error(), "statement timeout") {
			t.Fatal(err)
		}
		if err := run(`\explain --first select 1`); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("workloadArgs", func(t *testing.T) {
		for _, cmd := range []string{`\statements --db --calls`, `\statements snapshot extra`, `\workload --unknown`, `\statements 0`} {
			if err := run(cmd); err == nil {
				t.Error(cmd)
			}
		}
	})
}

func TestLiveTenthSkew(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	st := cfg.Services["svc"].Storages["local"]
	st.DBTemplate = "terox_test"
	st.Port = 5433
	st.Count = 1
	r, err := newSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var out bytes.Buffer
	r.out = &out
	if err := r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"select 1", "select 1,2", "select 1,2,3"} {
		if _, err := r.mgr.Exec(context.Background(), r.targets[0], sql, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.runMeta(`\statements --skew 1`); err != nil || !strings.Contains(out.String(), "1 queryid(s) by cross-shard skew") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	r.targets = append(r.targets, r.targets[0])
	r.targets[1].DB = "missing_tenth_db"
	if _, err := r.runMeta(`\statements --skew 2`); err == nil || !strings.Contains(out.String(), "missing_tenth_db") {
		t.Fatal(out.String(), err)
	}
}
