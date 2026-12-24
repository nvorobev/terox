package repl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWatchIntervalOverflow(t *testing.T) {
	for _, raw := range []string{"9223372037", "18446744074", "99999999999999999999999"} {
		if d, ok := parseInterval(raw); ok {
			t.Errorf("%s accepted as %v", raw, d)
		}
	}
	if d, ok := parseInterval("9223372036"); !ok || d <= 0 {
		t.Fatal(d, ok)
	}
}

func TestLiveSeventhCLI(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var log bytes.Buffer
	r.out = &log
	r.maxRows = 1
	t.Run("watch_boundary", func(t *testing.T) {
		if _, err := r.runMeta(`\watch 1 select 1; select 2`); err == nil {
			t.Fatal("multi-statement watch accepted")
		}
	})
	t.Run("aggregate_coverage", func(t *testing.T) {
		if err := r.applyTarget("svc/local/0..1"); err != nil {
			t.Fatal(err)
		}
		for i, s := range r.targets {
			sql := "create view seventh_union as select 1 as a"
			if i == 1 {
				sql += ",100 as b"
			}
			mustExec(t, r.mgr, s, sql)
			defer cleanupExec(r.mgr, s, "drop view seventh_union")
		}
		for _, sql := range []string{"select * from seventh_union", "select a,* from seventh_union", "select 1 as b,* from seventh_union"} {
			var out bytes.Buffer
			if err := Query(r.cfg, "svc/local/0..1", sql, QueryOptions{Mode: "aggregate", Format: "envelope"}, &out); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Warnings []string
				Rows     [][]int
			}
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], `column "b" present on 1/2`) || (strings.Contains(sql, "1 as b") && !strings.Contains(result.Warnings[0], "output column 2")) {
				t.Error(out.String())
			}
			if len(result.Rows) != 1 || !slices.Contains(result.Rows[0], 100) {
				t.Error(result.Rows)
			}
		}
	})
	t.Run("copy_destination", func(t *testing.T) {
		if err := r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		file := filepath.Join(dir, "dump.csv")
		if err := os.Symlink(filepath.Join(dir, "not-existing"), file); err != nil {
			t.Fatal(err)
		}
		asked := false
		r.promptOverride = func(string) string { asked = true; return "no" }
		defer func() { r.promptOverride = nil }()
		if err := r.doCopy(`\copy (select 1) to "` + file + `" csv`); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Readlink(file); err != nil || !asked {
			t.Errorf("dangling link overwritten: %v", err)
		}
	})
	t.Run("output_failure", func(t *testing.T) {
		if err := r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		s := r.targets[0]
		mustExec(t, r.mgr, s, "create table seventh_out(x int)")
		defer cleanupExec(r.mgr, s, "drop table seventh_out")
		if err := r.queries.Set("write", "insert into seventh_out values(1)"); err != nil {
			t.Fatal(err)
		}
		r.writeMode = true
		defer func() { r.out = &log; r.writeMode = false }()
		for _, cmd := range []string{`\help`, `\dt`, `\run write`} {
			r.out = brokenREPLWriter{}
			if _, err := r.runMeta(cmd); !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("%s: %v", cmd, err)
			}
		}
		res, bad := r.docQuery(s, "select count(*) from seventh_out")
		if bad || len(res.Rows) != 1 || res.Rows[0][0] != int64(0) {
			t.Fatal(res)
		}
	})
	t.Run("empty_migration", func(t *testing.T) {
		if err := r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "empty.sql")
		if err := os.WriteFile(path, []byte("-- comment\n; /* noop */"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := MigratePreview(r.cfg, "svc/local/0", path, MigrateOptions{}, &log); err == nil {
			t.Error("empty preview")
		}
		r.writeMode = true
		defer func() { r.writeMode = false }()
		for _, wrap := range []bool{false, true} {
			for _, dry := range []bool{false, true} {
				if err := r.runMigrationFile(wrap, migrateOpts{path: path, dryRun: dry}); err == nil || !strings.Contains(err.Error(), "empty") {
					t.Errorf("wrap=%v dry=%v err=%v", wrap, dry, err)
				}
			}
		}
	})
	for _, sel := range []string{"0", "0..1"} {
		t.Run(sel, func(t *testing.T) {
			if err := r.applyTarget("svc/local/" + sel); err != nil {
				t.Fatal(err)
			}
			if err := r.execRead("select generate_series(1,5)"); err != nil {
				t.Fatal(err)
			}
			if !r.lastTruncated || len(r.lastRows) != len(r.targets) {
				t.Fatal(log.String())
			}
			log.Reset()
			if err := r.execRead("select 100 / (i-4) from generate_series(1,5)i"); err == nil {
				t.Error("expected late error")
			}
			if !strings.Contains(log.String(), "division by zero") || r.lastTruncated || len(r.lastCols) > 0 {
				t.Errorf("late error: %s", log.String())
			}
			for _, sql := range []string{"select 1/0", "delete from seventh_missing", "select 1; select 2"} {
				if err := r.queries.Set("bad", sql); err != nil {
					t.Fatal(err)
				}
				log.Reset()
				if _, err := r.runMeta(`\run bad`); err == nil {
					t.Errorf("false success: %s", log.String())
				}
			}
			r.writeMode = true
			if err := r.queries.Set("bad", "update seventh_missing set x=1"); err != nil {
				t.Fatal(err)
			}
			if _, err := r.runMeta(`\run bad`); err == nil {
				t.Error("failed write reported success")
			}
			r.writeMode = false
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := r.execReadCtx(ctx, "select 123"); err == nil {
				t.Error("expected cancellation")
			}
			if len(r.lastRows) > 0 {
				t.Error("canceled query produced rows")
			}
		})
	}
}

type brokenREPLWriter struct{}

func (brokenREPLWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
