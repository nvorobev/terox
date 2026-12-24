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

	"github.com/chzyer/readline"

	"terox/internal/db"
)

func TestIncompleteBindingKeepsPlaceholder(t *testing.T) {
	if sql := GUIBindParams("select :x, :missing", map[string]string{"x": "1"}); sql != "select 1, :missing" {
		t.Fatal(sql)
	}
}

func TestEighthInterruptedPrompt(t *testing.T) {
	terminal := func(t *testing.T, input string) *REPL {
		rl, err := readline.NewEx(&readline.Config{
			Stdin: io.NopCloser(strings.NewReader(input)), Stdout: io.Discard, Stderr: io.Discard,
			DisableAutoSaveHistory: true, FuncIsTerminal: func() bool { return false },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rl.Close() })
		return &REPL{rl: rl, out: io.Discard}
	}
	t.Run("confirmation", func(t *testing.T) {
		if terminal(t, "yes\x03").confirmYes("continue?") {
			t.Error("Ctrl+C approved a write")
		}
		if !terminal(t, "yes\n").confirmYes("continue?") {
			t.Error("Enter did not approve")
		}
	})
	t.Run("required", func(t *testing.T) {
		for _, in := range []string{"all\x03", "  \n", ""} {
			if s, err := terminal(t, in).requiredAnswer("shards"); err == nil {
				t.Errorf("%q accepted: %s", in, s)
			}
		}
	})
	t.Run("bind", func(t *testing.T) {
		for _, in := range []string{"abc\x03", ""} {
			if sql, err := terminal(t, in).bindParams("select :x"); err == nil {
				t.Errorf("%q bound to %s", in, sql)
			}
		}
		if sql, err := terminal(t, "\n").bindParams("select :x"); err != nil || sql != "select ''" {
			t.Fatal(sql, err)
		}
	})
}

func TestEighthOptions(t *testing.T) {
	t.Run("per_shard_order", func(t *testing.T) {
		err := Query(regressionConfig(), "missing/db", "select 1", QueryOptions{Mode: "per-shard", OrderBy: "id"}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "--order-by") {
			t.Fatal(err)
		}
	})
	t.Run("empty_sort_key", func(t *testing.T) {
		err := Query(regressionConfig(), "missing/db", "select 1", QueryOptions{OrderBy: ":desc"}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "--order-by") {
			t.Fatal(err)
		}
	})
	t.Run("batch", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		if err := MigratePreviewSQL(regressionConfig(), "svc/local/all", "test.sql", "select 1", MigrateOptions{Batch: -1}, io.Discard); err == nil || !strings.Contains(err.Error(), "batch") {
			t.Fatal(err)
		}
	})
	t.Run("first_complete", func(t *testing.T) {
		results := []db.ShardResult{{Result: &db.Result{Truncated: true}}, {Result: &db.Result{}}}
		if firstSuccessResult(results) != &results[1] {
			t.Error("selected incomplete response despite a complete one")
		}
		if firstSuccessResult(results[:1]) != &results[0] {
			t.Error("must still report partial result if all capped")
		}
	})
}

func TestLiveEighthCLI(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	run := func(t *testing.T, sql, mode string) [][]any {
		t.Helper()
		var b bytes.Buffer
		err := Query(cfg, "svc/local/0..1", sql, QueryOptions{Mode: mode, Format: "envelope"}, &b)
		if err != nil {
			t.Fatal(err, b.String())
		}
		var data struct{ Rows [][]any }
		if err = json.Unmarshal(b.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Rows
	}
	t.Run("rollback_target", func(t *testing.T) {
		r, err := newSession(cfg, false)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		r.out = io.Discard
		if err = r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		r.maxRows = 1
		if err = r.runStatement("select generate_series(1,2) as v"); err != nil {
			t.Fatal(err)
		}
		base := &workloadSnapshot{}
		r.lastWorkload = base
		if _, err = r.runMeta(`\c local 99`); err == nil {
			t.Fatal("invalid position")
		}
		path := filepath.Join(t.TempDir(), "results.json")
		if err = r.doExport([]string{"json", path}); err != nil {
			t.Fatal(err)
		}
		result, err := os.ReadFile(path)
		if err != nil || strings.Count(string(result), `"v"`) != 2 || r.lastWorkload != base {
			t.Fatal(err, string(result))
		}
		if _, err = r.runMeta(`\c local 1`); err != nil || r.lastWorkload != nil || r.lastQuery != "" {
			t.Fatal(err, r.lastQuery)
		}
	})
	t.Run("zero_column_export", func(t *testing.T) {
		r, err := newSession(cfg, false)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		r.out = io.Discard
		if err = r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		for _, limit := range []int{1, 3} {
			r.maxRows = limit
			if err = r.runStatement("select from generate_series(1,2)"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "rows.json")
			if err = r.doExport([]string{"json", path}); err != nil {
				t.Fatal(err)
			}
			result, err := os.ReadFile(path)
			if err != nil || strings.Count(string(result), "{}") != 2 {
				t.Fatal(err, string(result))
			}
		}
	})
	t.Run("signed_parameter", func(t *testing.T) {
		r, err := newSession(cfg, false)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		r.promptOverride = func(string) string { return "-2" }
		sql, err := r.bindParams("select 10-:x, :x^2")
		if err != nil {
			t.Fatal(err)
		}
		rows := run(t, sql, "union")
		if len(rows) != 2 || fmt.Sprint(rows[0][1:]) != "[12 4]" {
			t.Fatal(sql, rows)
		}
	})
	t.Run("zero_columns", func(t *testing.T) {
		rows := run(t, "select from generate_series(1,2)", "union")
		if len(rows) != 4 || len(rows[0]) != 1 {
			t.Fatal(rows)
		}
	})
	for _, test := range []struct{ name, expr, want string }{
		{"timestamp", "timestamp '10000-02-29 12:34:56.000001'", "10000-02-29T12:34:56.000001"},
		{"bc_leap", "timestamptz '0001-02-29 00:00:00+00 BC'", "0000-02-29"},
		{"range", "tsrange(timestamp '10000-01-01',null)", "10000-01-01"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows := run(t, "select x,array[x] from (select "+test.expr+" x) t order by x", "quorum")
			if len(rows) != 1 || len(rows[0]) != 3 {
				t.Fatal(rows)
			}
			for _, v := range rows[0][1:] {
				if !strings.Contains(fmt.Sprint(v), test.want) {
					t.Error(rows)
				}
			}
		})
	}
}

func TestGUICommandSessionRestoresFailedTarget(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	other := *cfg.Services["svc"].Storages["local"]
	other.DBTemplate = "other_{p}"
	cfg.Services["svc"].Storages["other"] = &other
	mgr := db.NewManager()
	defer mgr.Close()
	for _, method := range []string{"run", "complete"} {
		t.Run(method, func(t *testing.T) {
			s, err := NewGUICommandSession(cfg, mgr)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var before, after bytes.Buffer
			if _, err = s.Run("svc/local/0", `\shards`, &before); err != nil {
				t.Fatal(err)
			}
			if method == "run" {
				_, err = s.Run("svc/other/99", `\shards`, io.Discard)
			} else {
				_, _, err = s.Complete("svc/other/99", `\dt`, 3, nil)
			}
			if err == nil {
				t.Fatal("invalid selector accepted")
			}
			if _, err = s.Run("svc/local/0", `\shards`, &after); err != nil || before.String() != after.String() {
				t.Fatal(err, before.String(), after.String())
			}
		})
	}
}
