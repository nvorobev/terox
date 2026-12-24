package repl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"terox/internal/complete"
	"terox/internal/export"
	"terox/internal/store"
)

func TestLiveNinthCLI(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	r, err := newSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	if err = r.applyTarget("svc/local/0"); err != nil {
		t.Fatal(err)
	}
	if err = r.runStatement("select 1 as n"); err != nil {
		t.Fatal(err)
	}

	t.Run("export", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "existing")
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, arg := range []string{`"` + path + `" other.csv`, `"` + path, `'` + path} {
			_, err := r.runMeta(`\export csv ` + arg)
			data, e := os.ReadFile(path)
			if err == nil || e != nil || string(data) != "original" {
				t.Errorf("arg=%s err=%v read=%v data=%q", arg, err, e, data)
			}
		}
		if _, err := r.runMeta(`\export csv "` + path + ` with space.csv"`); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("file_quotes", func(t *testing.T) {
		if err := validateGUIReadOnlyCommand(`\i "file.sql`); err == nil {
			t.Error("Desktop accepted an unfinished filename")
		}
		path := filepath.Join(t.TempDir(), "copy.csv")
		if _, err := r.runMeta(`\copy (select 1) to "` + path); err == nil {
			t.Error("copy started without a closing quote")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Error("unexpected output", err)
		}
	})
	t.Run("saved", func(t *testing.T) {
		if _, err := r.runMeta(`\save report select 99`); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range []string{`\run report other`, `\unsave report other`} {
			if _, err := r.runMeta(cmd); err == nil {
				t.Errorf("%s unexpectedly succeeded", cmd)
			}
		}
		saved, err := store.LoadQueries()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := saved.Get("report"); !ok || r.lastQuery == "select 99" {
			t.Fatal("saved query was run or removed")
		}
	})
	t.Run("quoted_name", func(t *testing.T) {
		const name = `daily "summary"`
		const ref = `"daily \"summary\""`
		const sql = `select 'a  b' as "column name"`
		if err := r.queries.Set(name, sql); err != nil {
			t.Fatal(err)
		}
		if _, err := r.runMeta(`\run ` + ref); err != nil || r.lastQuery != sql {
			t.Errorf("%v: %s", err, r.lastQuery)
		}
		if _, err := r.runMeta(`\unsave ` + ref); err != nil {
			t.Error(err)
		}
		if _, exists := r.queries.Get(name); exists {
			t.Error("name was not removed")
		}
		if _, err := r.runMeta(`\save ` + ref + " " + sql); err != nil {
			t.Fatal(err)
		}
		if saved, ok := r.queries.Get(name); !ok || saved != sql {
			t.Error(r.queries.M)
		}
		if _, err := r.runMeta(`\save "unfinished select 1`); err == nil {
			t.Error("saved malformed name")
		}
		c := newCompleter(r)
		if tail, ok := c.metaSQLTail(`\save ` + ref + " " + sql); !ok || tail != sql {
			t.Errorf("SQL tail: %q", tail)
		}
		if _, err := r.runMeta(`\unsave absent`); err == nil {
			t.Error("reported removal of a missing query")
		}
	})
	t.Run("limits", func(t *testing.T) {
		r.stmtTimeout = "1s"
		r.maxRows = 10
		for _, cmd := range []string{`\timeout off extra`, `\maxrows 0 extra`} {
			if _, err := r.runMeta(cmd); err == nil || r.stmtTimeout != "1s" || r.maxRows != 10 {
				t.Errorf("%s err=%v timeout=%s rows=%d", cmd, err, r.stmtTimeout, r.maxRows)
			}
		}
	})
	query := func(t *testing.T, sql string) export.Envelope {
		t.Helper()
		var b bytes.Buffer
		if err := Query(cfg, "svc/local/0", sql, QueryOptions{Format: "envelope"}, &b); err != nil {
			t.Fatal(err, b.String())
		}
		var data export.Envelope
		if err := json.Unmarshal(b.Bytes(), &data); err != nil || len(data.Rows) != 1 {
			t.Fatal(err, b.String())
		}
		if len(data.Schema) > 0 && data.Schema[0].Synthetic {
			data.Schema = data.Schema[1:]
			data.Rows[0] = data.Rows[0][1:]
		}
		return data
	}
	t.Run("modifiers", func(t *testing.T) {
		data := query(t, "select interval '2 seconds' day to second(3),interval '1 year' year to month,interval(4) '1 day','{a}'::varchar(6)[]")
		for i, want := range []string{"interval day to second(3)", "interval year to month", "interval(4)", "varchar(6)[]"} {
			if len(data.Schema) <= i || data.Schema[i].TypeName != want {
				t.Errorf("column %d want %s, got %+v", i, want, data.Schema)
			}
		}
	})
	for name, tc := range map[string]struct{ sql, want string }{
		"bits":          {`select B'1010',B'0001'::varbit,array[B'010',null]`, `["1010","0001",["010",null]]`},
		"ranges":        {`select int4range(1,4),int8range(2,null),numrange(0.1,0.2),array['empty'::daterange,null]`, `["[1,4)","[2,)","[0.1,0.2)",["empty",null]]`},
		"multiranges":   {`select '{[1,2),[4,5)}'::int4multirange,array['{}'::datemultirange]`, `["{[1,2),[4,5)}",["{}"]]`},
		"extended_date": {`select array[daterange('10000-01-01','10001-01-01')]`, `[["[10000-01-01,10001-01-01)"]]`},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "multiranges" && query(t, "select current_setting('server_version_num')::int >= 140000").Rows[0][0] == false {
				t.Log("PG13 has no multirange type")
				return
			}
			row := query(t, tc.sql).Rows[0]
			got, err := json.Marshal(row)
			if err != nil || string(got) != tc.want {
				t.Fatal(err, string(got))
			}
		})
	}
	t.Run("date_style", func(t *testing.T) {
		t.Setenv("PGOPTIONS", "-c datestyle=SQL,DMY")
		row := query(t, `select date '01/02/2025',array[timestamp '01/02/2025 13:15']`).Rows[0]
		if fmt.Sprint(row) != "[01/02/2025 [01/02/2025 13:15:00]]" {
			t.Fatal(row)
		}
	})
	t.Run("bytea_escape", func(t *testing.T) {
		t.Setenv("PGOPTIONS", "-c bytea_output=escape")
		row := query(t, `select decode('005cff61','hex'),array[decode('005cff61','hex'),null]`).Rows[0]
		if fmt.Sprint(row) != `[\x005cff61 [\x005cff61 <nil>]]` {
			t.Fatal(row)
		}
	})
	t.Run("interval_style", func(t *testing.T) {
		t.Setenv("PGOPTIONS", "-c intervalstyle=iso_8601")
		row := query(t, `select interval '1 day',array[interval '1 hour']`).Rows[0]
		if fmt.Sprint(row) != "[P1D [PT1H]]" {
			t.Fatal(row)
		}
	})
}

func TestLiveNinthCLIInterrupt(t *testing.T) {
	checkCLIInterrupt(t, false)
}

func TestLiveTenthExplainInterrupt(t *testing.T) {
	checkCLIInterrupt(t, true)
}

func checkCLIInterrupt(t *testing.T, plan bool) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	if err = r.applyTarget("svc/local/0"); err != nil {
		t.Fatal(err)
	}
	// Send SIGINT only to the child, once PostgreSQL is executing its statement.
	const key = "TEROX_TEST_SIGINT_CHILD"
	if os.Getenv(key) == "1" {
		sql := fmt.Sprintf("select pg_sleep(30) /* interrupt_%d */", os.Getpid())
		if plan {
			_, err = r.runMeta(`\explain analyze ` + sql)
		} else {
			err = r.runStatement(sql)
		}
		if err == nil {
			t.Fatal("not cancelled")
		}
		if err = r.runStatement("select 42"); err != nil {
			t.Fatal(err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), key+"=1")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	probe := fmt.Sprintf("select 1 from pg_stat_activity where pid<>pg_backend_pid() and state='active' and query like '%%select pg_sleep(30) /* interrupt_%d */'", cmd.Process.Pid)
	for {
		rows, e := r.mgr.Exec(ctx, r.targets[0], probe, true)
		if e != nil {
			cancel()
			_ = cmd.Wait()
			t.Fatal(e, out.String())
		}
		if len(rows.Rows) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err = cmd.Process.Signal(os.Interrupt); err != nil {
		t.Error(err)
	}
	if err = cmd.Wait(); err != nil {
		t.Fatal(err, out.String())
	}
}

func TestNinthUnicodeCompletion(t *testing.T) {
	for _, tc := range []struct{ word, candidate, want string }{
		{"k", "Key", "ey"}, {"K", "key", "ey"}, {"i", "İd", "d"}, {"İ", "id", "d"},
	} {
		got := suffixes(tc.word, [][]string{{tc.candidate}})
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%q => %q", tc.word, got)
		}
		var hint string
		filterCandidates([]complete.Candidate{{Insert: tc.candidate}}, tc.word, func(_ complete.Candidate, s string) bool { hint = s; return true })
		if hint != tc.want {
			t.Errorf("hint %q => %q", tc.word, hint)
		}
	}
}

func TestNinthCompletionCursor(t *testing.T) {
	c := testCompleter()
	t.Run("terminal", func(t *testing.T) {
		got, n := c.Do([]rune(`\cou`), -1)
		if len(got) != 0 || n != 0 {
			t.Fatal(got, n)
		}
	})
	t.Run("desktop", func(t *testing.T) {
		s := GUICommandSession{r: c.r}
		got, n, err := s.Complete("", `\cou`, -1, nil)
		if err != nil || len(got) != 0 || n != 0 {
			t.Fatal(got, n, err)
		}
	})
}
