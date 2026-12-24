package repl

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"terox/internal/complete"

	"github.com/charmbracelet/lipgloss"
)

func TestTwelfthHistory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	var out bytes.Buffer
	r := &REPL{out: &out, cfg: regressionConfig(), histDir: dir, useTeaEditor: true}
	if err := r.switchHistory("test"); err != nil {
		t.Fatal(err)
	}
	r.recordHistory("select 42")
	for _, cmd := range []string{`\history clear other`, `\h off now`, `\history unknown`, `\quit not-yet`, `\x bad`, `\completion wrong`, `\completion system invalid`, `\completion reload extra`} {
		if quit, err := r.runMeta(cmd); quit || err == nil {
			t.Error(cmd, quit, err)
		}
	}
	if len(r.history) != 1 || r.historyOff || r.expanded {
		t.Error("malformed command changed session")
	}
	// Simulate an inaccessible history path without depending on uid or chmod.
	r.histPath = dir
	out.Reset()
	if _, err := r.runMeta(`\history clear`); err == nil || strings.Contains(out.String(), "history cleared.") {
		t.Error(err, out.String())
	}
}

func TestTwelfthPrompt(t *testing.T) {
	r := &REPL{service: "База世界", storage: "тест", targetLabel: "все", prod: true, writeMode: true, stmtTimeout: "1min", healthMsg: "unreachable"}
	if n, w := lipgloss.Width(r.prompt(false)), lipgloss.Width(r.prompt(true)); n != w || n != r.promptWidth() {
		t.Error(n, w, r.promptWidth())
	}
}

func TestLiveTwelfthReadline(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r.out = &out
	r.histDir = t.TempDir()
	r.SetStartupTarget("svc/local/0")
	input := `\history off
select 'not stored';
\history on
select
  'two lines' as answer;
\maxrows 2
\maxrows
\l
\shards
\doctor
\completion status
\q
`
	r.editorInput = strings.NewReader(input)
	if err := r.Run(); err != nil {
		t.Fatal(err)
	}
	lines := loadHistoryLines(filepath.Join(r.histDir, "history-svc"))
	history := strings.Join(lines, "\n")
	if strings.Contains(history, "not stored") || !strings.Contains(history, "select\n  'two lines' as answer;") || !strings.Contains(out.String(), "two lines") || !strings.Contains(out.String(), "maxrows = 2") {
		t.Fatal(history, out.String())
	}
}

func TestLiveTwelfthPlans(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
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
	run := func(cmd string) error { out.Reset(); _, err := r.runMeta(cmd); return err }
	t.Run("partial", func(t *testing.T) {
		mustExec(t, r.mgr, r.targets[0], "create table public.twelve_only(id int)")
		defer cleanupExec(r.mgr, r.targets[0], "drop table public.twelve_only")
		err := run(`\explain select * from public.twelve_only`)
		if !errors.Is(err, ErrPartialDiagnostics) || !strings.Contains(err.Error(), "shard_1") || !strings.Contains(out.String(), "detailed diagnosis") {
			t.Error(err, out.String())
		}
		if err := run(`\explain select * from public.twelve_missing`); err == nil || errors.Is(err, ErrPartialDiagnostics) {
			t.Error(err)
		}
	})
	t.Run("selected", func(t *testing.T) {
		if err := r.applyTarget("svc/local/0"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := r.applyTarget("svc/local/all"); err != nil {
				t.Error(err)
			}
		}()
		for _, cmd := range []string{`\explain analyze --shard shard_1 select 1`, `\explain save off_target --shard shard_1 select 1`} {
			if err := run(cmd); err == nil {
				t.Error(cmd, out.String())
			}
		}
		if err := run(`\explain --shard shard_0 select 1`); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("options", func(t *testing.T) {
		for _, cmd := range []string{`\explain --serialize select 1`, `\explain --sampl 1 select 1`, `\explain save typo --frist select 1`} {
			if err := run(cmd); err == nil || !strings.Contains(err.Error(), "--") {
				t.Error(cmd, err)
			}
		}
		if r.serverVersion() < 160000 {
			for _, cmd := range []string{`\explain --generic-plan select 1`, `\explain save unsupported --memory select 1`, `\explain analyze --serialize select 1`} {
				if err := run(cmd); err == nil {
					t.Error(cmd)
				}
			}
		}
	})
	t.Run("gui", func(t *testing.T) {
		for _, cmd := range []string{`\explain select 'please analyze me'`, `\explain --first select 1 /* analyse this */`} {
			if _, err := RunGUICommand(r.cfg, r.mgr, "svc/local/0", cmd, &out); err != nil {
				t.Error(cmd, err)
			}
		}
	})
	t.Run("save", func(t *testing.T) {
		r.promptOverride = func(string) string { return "yes" }
		for _, cmd := range []string{`\explain analyze --all select * from items.users where id=2`, `\explain save audit12 analyze select * from items.users where id=2`, `\explain compare audit12`} {
			if err := run(cmd); err != nil {
				t.Fatal(cmd, err)
			}
		}
		if !strings.Contains(out.String(), "execution:") {
			t.Error(out.String())
		}
		dir, err := plansDir()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "audit12.json")
		if _, err = os.Stat(path); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range []string{`\explain -f "` + path + `"`, `\explain diff "` + path + `" "` + path + `"`} {
			if err := run(cmd); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestLiveTwelfthDiagnostics(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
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
	run := func(cmd, want string) {
		t.Helper()
		out.Reset()
		if _, err := r.runMeta(cmd); err != nil || !strings.Contains(out.String(), want) {
			t.Error(cmd, err, out.String())
		}
	}
	t.Run("offline-lint", func(t *testing.T) {
		r.resetCatalog()
		run(`\lint select 42`, "no static issues")
		r.catalogMu.Lock()
		started := !r.catalogAttempt.IsZero()
		r.catalogMu.Unlock()
		if started {
			t.Error("static lint started a background catalog load")
		}
		r.resetCatalog()
		cat := &complete.Catalog{Schemas: []string{"items"}, Relations: []complete.Relation{{Schema: "items", Name: "users", Kind: "r"}}}
		cat.Index()
		r.catalogMu.Lock()
		r.catalog = cat
		r.catalogMu.Unlock()
		run(`\lint select * from missing_schema.unknown_table`, "schema of")
		run(`\lint delete from items.not_in_catalog`, "not found in catalog")
		if _, err := r.runMeta(`\lint`); err == nil {
			t.Error("empty lint succeeded")
		}
	})
	t.Run("preview", func(t *testing.T) {
		if lag, exceeded := r.replicationLagExceeded(time.Minute); exceeded || lag != 0 {
			t.Error(lag, exceeded)
		}
		out.Reset()
		r.previewRollout(migrateOpts{path: "preview.sql", canary: true, batch: 1})
		if !strings.Contains(out.String(), "stage 1 (canary): shard_0") || !strings.Contains(out.String(), "stage 3 (batch): shard_2") {
			t.Error(out.String())
		}
		run(`\heal`, "scanning 3 shard(s)")
	})
	t.Run("settings", func(t *testing.T) {
		run(`\help lint`, "syntax:")
		run(`\layout off`, "auto_keymap off")
		if _, err := r.runMeta(`\layout on extra`); err == nil || r.cfg.AutoKeymapEnabled() {
			t.Error("invalid layout changed config")
		}
		r.useTeaEditor = false
		run(`\layout on`, "current: readline")
	})
}
