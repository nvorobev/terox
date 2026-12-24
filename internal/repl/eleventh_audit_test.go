package repl

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jackc/pgx/v5"

	"terox/internal/cluster"
)

func TestEleventhMask(t *testing.T) {
	for _, s := range []string{"select .87291", "select 3e87291", "select 1_87291", "select 0x87291"} {
		got := maskQueryText(s)
		if strings.Contains(got, "87291") || len(got) != len(s) {
			t.Error(got)
		}
	}
	if got := maskQueryText("select col42, v1.2"); got != "select col42, v1.2" {
		t.Error(got)
	}
}

func TestEleventhEditor(t *testing.T) {
	m := newTestEditor()
	m.input = []rune("select\n  слово\tдва")
	m.cursor = len(m.input)
	if m.wordLeft() != 15 {
		t.Error(m.wordLeft())
	}
	press(m, tea.KeyHome)
	if m.cursor != 7 || m.wordRight() != 14 {
		t.Fatal(m.cursor, m.wordRight())
	}
	press(m, tea.KeyEnd)
	press(m, tea.KeyCtrlW)
	if m.line() != "select\n  слово\t" {
		t.Fatalf("%q", m.line())
	}
	m = newTestEditor()
	typeStr(m, "sel")
	if !m.menuOpen || len(m.full) == 0 {
		t.Fatal(m.View())
	}
	want := m.line() + m.full[m.sel]
	if m.View() == "" {
		t.Fatal("empty editor")
	}
	press(m, tea.KeyRight)
	if m.line() != want {
		t.Fatal(m.line(), want)
	}
}

func TestLiveEleventhCLI(t *testing.T) {
	auditLive(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var out bytes.Buffer
	r.out = &out
	if err := r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	run := func(cmd string) error { out.Reset(); _, e := r.runMeta(cmd); return e }
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	open := func(t *testing.T, db string) *pgx.Conn {
		t.Helper()
		conn, err := pgx.Connect(ctx, fmt.Sprintf("host=%s port=55432 user=postgres password=secret dbname=%s sslmode=disable application_name=eleven_probe", auditHost(), db))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close(context.Background()) })
		return conn
	}
	t.Run("activity", func(t *testing.T) {
		conn := open(t, "shard_1")
		if _, err := conn.Exec(ctx, "begin; select 'audit_literal', 381754"); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range []string{`\activity`, `\activity -a --raw`} {
			if err := run(cmd); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if strings.Count(got, "eleven_probe") != 1 || strings.Contains(got, "audit_literal") != strings.Contains(cmd, "--raw") {
				t.Error(cmd, got)
			}
		}
	})
	t.Run("longtx", func(t *testing.T) {
		conn := open(t, "shard_1")
		if _, err := conn.Exec(ctx, "begin; select pg_sleep(0.15)"); err != nil {
			t.Fatal(err)
		}
		if err := run(`\longtx 50ms --raw`); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); strings.Count(got, fmt.Sprint(conn.PgConn().PID())) != 1 || !strings.Contains(got, "shard_1") {
			t.Fatal(got)
		}
	})
	t.Run("locks", func(t *testing.T) {
		conn := open(t, "shard_1")
		if _, err := conn.Exec(ctx, "select pg_advisory_lock(110042)"); err != nil {
			t.Fatal(err)
		}
		waiter := open(t, "shard_1")
		done := make(chan struct{})
		waitCtx, stop := context.WithCancel(ctx)
		go func() {
			defer close(done)
			_, _ = waiter.Exec(waitCtx, "select pg_advisory_lock(110042)")
		}()
		defer func() { stop(); <-done }()
		for {
			var n int
			if err := conn.QueryRow(ctx, "select cardinality(pg_blocking_pids($1))", int32(waiter.PgConn().PID())).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := run(`\blockers`); err != nil || strings.Count(out.String(), fmt.Sprint(waiter.PgConn().PID())) != 1 {
			t.Error(err, out.String())
		}
		if err := run(`\locks`); err != nil || strings.Count(out.String(), "advisory") != 2 {
			t.Error(err, out.String())
		}
	})
	t.Run("doctor", func(t *testing.T) {
		conn := open(t, "shard_1")
		if _, err := conn.Exec(ctx, "begin; select 1"); err != nil {
			t.Fatal(err)
		}
		if err := run(`\doctor --all`); err != nil || !strings.Contains(out.String(), "Idle-in-transaction connections present\n     1/3: shard_1") {
			t.Error(err, out.String())
		}
	})
	t.Run("signal", func(t *testing.T) {
		conn := open(t, "shard_1")
		cmd := fmt.Sprintf(`\cancel %d`, conn.PgConn().PID())
		if err := r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := r.applyTarget("svc/local/all"); err != nil {
				t.Error(err)
			}
		}()
		for _, other := range []string{cmd, fmt.Sprintf(`\terminate %d`, conn.PgConn().PID())} {
			if err := run(other); err == nil || !strings.Contains(err.Error(), "no backend") {
				t.Error("wrong database", other, err, out.String())
			}
		}
		if err := r.applyTarget("svc/local/1"); err != nil {
			t.Fatal(err)
		}
		if err := run(cmd); err != nil {
			t.Fatal(err)
		}
		logOperatorAction("cancel", "db\r\n\ttest", 42, "error:\nline\t2")
		b, e := os.ReadFile(filepath.Join(dir, "terox", "operator.log"))
		if e != nil || bytes.Count(b, []byte("\n")) != 2 || !bytes.Contains(b, []byte("shard_1")) || !bytes.Contains(b, []byte("shard=db   test\tpid=42\terror: line 2\n")) {
			t.Fatal(string(b), e)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		for _, cmd := range []string{`\longtx 1s 2s`, `\longtx nope`, `\activity --al`, `\blockers --bad`, `\locks other`, `\sizes 1 2`, `\ping unknown`, `\doctor --al`, `\doctor --all other`, `\diff items.users extra`, `\d items.users extra`} {
			if err := run(cmd); err == nil {
				t.Error(cmd)
			}
		}
	})
	t.Run("partial", func(t *testing.T) {
		old := r.targets[1].DB
		r.targets[1].DB = "missing_eleventh"
		defer func() { r.targets[1].DB = old }()
		for _, cmd := range []string{`\activity`, `\locks`, `\longtx`, `\blockers`, `\ping`, `\sizes 1`, `\doctor --all`, `\statements`, `\statements snapshot`} {
			if err := run(cmd); err == nil || !strings.Contains(err.Error(), "shard_1") {
				t.Error(cmd, err)
			}
		}
	})
	t.Run("sizes", func(t *testing.T) {
		if err := run(`\sizes 100`); err != nil || strings.Contains(out.String(), "pg_toast.") || !strings.Contains(out.String(), "items.users") {
			t.Fatal(err, out.String())
		}
		if err := run(`\ping`); err != nil || !strings.Contains(out.String(), "3/3 reachable") {
			t.Fatal(err, out.String())
		}
	})
	t.Run("zero", func(t *testing.T) {
		mustExec(t, r.mgr, r.targets[0], `create table public.eleven_zero()`)
		defer cleanupExec(r.mgr, r.targets[0], `drop table public.eleven_zero`)
		if err := run(`\d public.eleven_zero`); err != nil || !strings.Contains(out.String(), "0 columns") {
			t.Error(err, out.String())
		}
		if err := run(`\d public.eleven_missing`); err == nil {
			t.Error("missing table accepted")
		}
		if err := run(`\diff public.eleven_zero`); err != nil || !strings.Contains(out.String(), "<0 columns>") || !strings.Contains(out.String(), "<MISSING>") {
			t.Error(err, out.String())
		}
	})
	t.Run("names", func(t *testing.T) {
		for _, s := range r.targets {
			mustExec(t, r.mgr, s, `create table public."eleven ""test"" items" ("column one" int)`)
			defer cleanupExec(r.mgr, s, `drop table public."eleven ""test"" items"`)
		}
		for _, cmd := range []string{`\d `, `\diff `} {
			if err := run(cmd + `public."eleven ""test"" items"`); err != nil {
				t.Error(cmd, err)
			}
		}
	})
}

func TestLiveEleventhWorkload(t *testing.T) {
	mgr, s := liveTestShard(t)
	other := s
	other.DB = "postgres"
	mustExec(t, mgr, other, "select current_database() as eleven_workload_probe")
	var out bytes.Buffer
	r := &REPL{out: &out, mgr: mgr, cfg: regressionConfig(), targets: []cluster.Shard{s}}
	run := func(cmd string) error { out.Reset(); _, err := r.runMeta(cmd); return err }
	if err := run(`\statements diff`); err == nil {
		t.Error("diff without snapshot succeeded")
	}
	if err := run(`\statements 500 --db postgres`); err != nil || !strings.Contains(out.String(), "eleven_workload_probe") {
		t.Fatal(err, out.String())
	}
	if err := run(`\statements snapshot`); err != nil || r.lastWorkload == nil || len(r.lastWorkload.stats) == 0 {
		t.Fatal(err, out.String())
	}
	for key := range r.lastWorkload.stats {
		if key.database != s.DB {
			t.Errorf("other database included: %s", key.database)
			break
		}
	}
	mustExec(t, mgr, s, "select current_database()")
	if err := run(`\statements diff`); err != nil {
		t.Fatal(err, out.String())
	}
	base := r.lastWorkload
	other.DB = "missing_eleventh"
	other.Label = "missing"
	r.targets = append(r.targets, other)
	for _, cmd := range []string{`\statements snapshot`, `\statements diff`, `\statements --skew`} {
		if err := run(cmd); err == nil || r.lastWorkload != base {
			t.Error(cmd, err, out.String())
		}
	}
}
