package repl

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/store"
)

func TestFifthAuditUnrelatedSaveDoesNotReviewOtherSQL(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	if err = r.queries.Set("change", "select 1"); err != nil {
		t.Fatal(err)
	}
	other, err := store.LoadQueries()
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Set("change", "select 100"); err != nil {
		t.Fatal(err)
	}
	if err = other.Set("unseen", "select 200"); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"\\save other select 42", "\\unsave other"} {
		if _, err = r.runMeta(cmd); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"change", "unseen"} {
			if err = r.doRun([]string{name}); err == nil || !strings.Contains(err.Error(), "changed") {
				t.Fatalf("ran unreviewed %s: %v", name, err)
			}
			if err = r.queries.Delete(name); err == nil {
				t.Fatal("deleted unseen version")
			}
		}
	}
	if err = r.doQueries(); err != nil {
		t.Fatal(err)
	}
	if r.queries.M["change"] != "select 100" {
		t.Fatal(r.queries.M)
	}
}

func TestFifthAuditShardSetImport(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	if err = r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	stale, err := store.LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if err = current.Set("svc/local", "canary", "0..0"); err != nil {
		t.Fatal(err)
	}
	if err = stale.Import("svc/local", "canary", "all"); err == nil {
		t.Fatal("replaced shared set")
	}
	if err = r.retarget("@canary"); err != nil || len(r.targets) != 1 || r.targets[0].Position != 0 {
		t.Fatal(err, r.targets)
	}
	for _, name := range []string{"canary", "first", "first"} {
		if err = stale.Import("svc/local", name, "0..0"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLiveFifthAuditCLI(t *testing.T) {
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
	for _, sh := range r.shards {
		mustExec(t, r.mgr, sh, "create table fifth_t(v int); insert into fifth_t values(41)")
		defer cleanupExec(r.mgr, sh, "drop table fifth_t")
	}
	value := func(pos int) string {
		t.Helper()
		res, failed := r.docQuery(r.shards[pos], "select v from fifth_t")
		if failed || res == nil || len(res.Rows) != 1 {
			t.Fatal(res)
		}
		return fmt.Sprint(res.Rows[0][0])
	}
	file := func(name, sql string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(sql), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	run := func(selector, flags, path string) error {
		t.Helper()
		if err := r.retarget(selector); err != nil {
			t.Fatal(err)
		}
		log.Reset()
		_, err := r.runMeta(fmt.Sprintf(`\migrate %s "%s"`, flags, path))
		return err
	}
	t.Run("canary_revision", func(t *testing.T) {
		const a = "update fifth_t set v=v+10"
		if err := run("1", "--allowed --resume", file("cycle.sql", a)); err != nil {
			t.Fatal(err)
		}
		b := file("cycle.sql", "update fifth_t set v=1/0")
		if err := run("0..1", "--allowed --canary --force", b); err == nil || !strings.Contains(log.String(), "22012") {
			t.Fatal(err, log.String())
		}
		path := file("cycle.sql", a)
		if err := run("2", "--allowed --force", path); err != nil {
			t.Fatal(err)
		}
		if err := run("all", "--allowed --resume", path); err != nil {
			t.Fatal(err)
		}
		for i := range r.shards {
			if got := value(i); got != "51" {
				t.Fatalf("shard %d: %s", i, got)
			}
		}
	})
	t.Run("changed_preview", func(t *testing.T) {
		for _, sql := range []string{"begin;select 1;commit", "create index concurrently x on fifth_t(v);select 1", "set search_path to public"} {
			if err := run("0", "", file("refused5.sql", sql)); err == nil || strings.Contains(log.String(), "Re-run with --allowed") {
				t.Fatal(sql, err, log.String())
			}
		}
		path := file("preview.sql", "select 1")
		if err := run("0", "--allowed", path); err != nil {
			t.Fatal(err)
		}
		file("preview.sql", "select 2")
		for _, flags := range []string{"", "--allowed", "--resume --force"} {
			if err := run("0", flags, path); err == nil || !strings.Contains(err.Error(), "checksum mismatch") || strings.Contains(log.String(), "Re-run with") {
				t.Fatal(flags, err, log.String())
			}
		}
		if err := MigratePreview(r.cfg, "svc/local/0", path, MigrateOptions{}, io.Discard); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatal(err)
		}
		if err := MigratePreview(r.cfg, "svc/local/0", path, MigrateOptions{Force: true}, io.Discard); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("review_changed_write", func(t *testing.T) {
		before := value(0)
		if err := r.queries.Set("change", "update fifth_t set v=v+1"); err != nil {
			t.Fatal(err)
		}
		q, err := store.LoadQueries()
		if err != nil {
			t.Fatal(err)
		}
		if err = q.Set("change", "update fifth_t set v=v+100"); err != nil {
			t.Fatal(err)
		}
		if _, err = r.runMeta(`\save another select 42`); err != nil {
			t.Fatal(err)
		}
		if _, err = r.runMeta(`\run change`); err == nil || value(0) != before {
			t.Fatal(err, value(0))
		}
	})
	t.Run("invalid_index_and_drift", func(t *testing.T) {
		for i, coll := range []string{"C", "POSIX"} {
			sh := r.shards[i]
			persistence, order := "", "a int,b int"
			if i == 1 {
				persistence, order = "unlogged", "b int,a int"
			}
			mustExec(t, r.mgr, sh, fmt.Sprintf(`create table fifth_idx(v int);insert into fifth_idx values (1),(%d);
 create table fifth_identity(i int generated always as identity(increment by %d));
 create table fifth_coll(v text collate "%s");create %s table fifth_persist(x int);create table fifth_order(%s)`, i+1, i+1, coll, persistence, order))
			defer cleanupExec(r.mgr, sh, "drop table fifth_idx,fifth_identity,fifth_coll,fifth_persist,fifth_order")
		}
		mustExec(t, r.mgr, r.shards[1], "create unique index fifth_ui on fifth_idx(v)")
		path := file("index.sql", "create unique index concurrently if not exists fifth_ui on fifth_idx(v)")
		if err := run("0", "--allowed", path); err == nil || !strings.Contains(err.Error(), "23505") {
			t.Fatal(err)
		}
		before := value(0)
		file("index.sql", "update fifth_t set v=v+3; create unique index if not exists fifth_ui on fifth_idx(v)")
		if err := run("0", "--allowed --force", path); err == nil || value(0) != before || !strings.Contains(log.String(), "INVALID") {
			t.Fatal(err, log.String(), value(0))
		}
		if err := run("0", "--allowed --resume", path); err == nil {
			t.Fatal("accepted INVALID index")
		}
		if err := r.retarget("1"); err != nil {
			t.Fatal(err)
		}
		log.Reset()
		if err := r.doCompare([]string{"svc/local"}); err != nil {
			t.Fatal(err)
		}
		for _, part := range []string{"INVALID", "fifth_ui", "INCREMENT BY 2", "fifth_coll", "UNLOGGED", "fifth_order.a"} {
			if !strings.Contains(log.String(), part) {
				t.Fatal(part, log.String())
			}
		}
		mustExec(t, r.mgr, r.shards[0], "drop index fifth_ui; truncate fifth_idx")
		if err := run("0", "--allowed --force", path); err != nil {
			t.Fatal(err, log.String())
		}
		if err := run("0", "--allowed --resume", path); err != nil || !strings.Contains(log.String(), "already applied") {
			t.Fatal(err, log.String())
		}
	})
	t.Run("array_and_output", func(t *testing.T) {
		closed, err := os.CreateTemp(dir, "closed")
		if err != nil {
			t.Fatal(err)
		}
		if err = closed.Close(); err != nil {
			t.Fatal(err)
		}
		if err = MigratePreview(r.cfg, "svc/local/0", file("closed.sql", "select 42"), MigrateOptions{}, closed); !errors.Is(err, os.ErrClosed) {
			t.Fatal(err)
		}
		for _, format := range []string{"table", "csv", "json", "envelope"} {
			var out bytes.Buffer
			opts := QueryOptions{Format: format}
			if err = Query(r.cfg, "svc/local/0", "select array[date '10000-01-01'] as d,array[time '01:02:03.1234'] as tm,array[interval '1 day'] as i", opts, &out); err != nil || !strings.Contains(out.String(), "10000-01-01") || !strings.Contains(out.String(), "01:02:03.1234") || strings.Contains(out.String(), "Microseconds") {
				t.Fatal(format, err, out.String())
			}
			if err = Query(r.cfg, "svc/local/0", "select 42", opts, closed); !errors.Is(err, os.ErrClosed) {
				t.Fatal(format, err)
			}
		}
	})
}
