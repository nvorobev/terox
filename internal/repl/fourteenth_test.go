package repl

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"terox/internal/cluster"
	"terox/internal/complete"
	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/store"
)

func auditFourteen(t *testing.T) (*REPL, *bytes.Buffer) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	var out bytes.Buffer
	r.out = &out
	if err := r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	return r, &out
}

func TestFourteenthCustomShardSet(t *testing.T) {
	r, _ := auditFourteen(t)
	if err := r.retarget("0,2"); err != nil {
		t.Fatal(err)
	}
	if err := r.doShardSets([]string{"save", "pair"}); err != nil {
		t.Fatal(err)
	}
	r.runMenu = func(f *huh.Form) error {
		return f.WithAccessible(true).WithOutput(io.Discard).WithInput(strings.NewReader("2\n")).Run()
	}
	for _, answer := range []string{"", "999", "@missing", "@pair"} {
		r.promptOverride = func(string) string { return answer }
		if err := r.retarget("all"); err != nil {
			t.Fatal(err)
		}
		_, err := r.selectShardMenu(false)
		if answer == "@pair" {
			if err != nil || len(r.targets) != 2 || r.targets[1].Position != 2 {
				t.Error(answer, err, len(r.targets))
			}
		} else if err == nil || len(r.targets) != 3 {
			t.Error(answer, err)
		}
		if err := r.resolveTargets(""); (err == nil) != (answer == "@pair") {
			t.Error(err)
		}
	}
	r.runMenu = func(*huh.Form) error { return huh.ErrUserAborted }
	if err := r.resolveTargets(""); err == nil {
		t.Error("accepted cancel")
	}
	r.shards = nil
	if err := r.retarget("all"); err == nil {
		t.Error("missing storage")
	}
}
func TestFourteenthStatus(t *testing.T) {
	r, out := auditFourteen(t)
	run := func(command, want string, ok bool) {
		t.Helper()
		out.Reset()
		_, err := r.runMeta(command)
		if (err == nil) != ok || !strings.Contains(out.String(), want) {
			t.Error(command, err, out.String())
		}
	}
	run(`\completion status`, "not loaded", true)
	r.catalogErr = errors.New("offline")
	run(`\completion`, "offline", true)
	r.catalog = &complete.Catalog{Segments: map[string]complete.LoadState{"functions": {Status: complete.StatusForbidden}}}
	run(`\completion status`, "ready (partial)", true)
	r.loadColumnsAsync(&complete.Catalog{}, nil, 0, complete.RelRef{})
	run(`\completion system`, "on", true)
	run(`\completion system off`, "off", true)
	run(`\completion status extra`, "", false)
	run(`\completion system x`, "", false)
	run(`\write on extra`, "", false)
	run(`\history off`, "off", true)
	run(`\history`, "off", true)
	for _, cmd := range []string{`\count`, `\find`, `\diff`, `\diff a.b.c`, `\count ""`, `\find a.b.c`, `\find ""`, `\find a ` + "'"} {
		run(cmd, "", false)
	}
	for _, sql := range []string{"begin", "set role guest", "discard all"} {
		if err := r.runStatement(sql); err == nil {
			t.Error(sql)
		}
	}
	r.targets = nil
	if err := r.runStatement("  "); err != nil {
		t.Error(err)
	}
	if err := r.runStatement("select 1"); err == nil {
		t.Error("no shard")
	}
	r.checkHealth()
	if _, err := buildCatalog(r.mgr, nil, 0); err == nil {
		t.Error("no shards")
	}
	if _, err := shardCount(db.ShardResult{}); err == nil {
		t.Error("invalid count")
	}
	for s, want := range map[string]time.Duration{"off": 0, "1day": 0, "10us": 10 * time.Microsecond, "1min": time.Minute, "2h": 2 * time.Hour, "3d": 72 * time.Hour} {
		if got, ok := pgDurationToGo(s); got != want || ok != (want != 0) {
			t.Error(s, got, ok)
		}
	}
}

func TestFourteenthWriteChecks(t *testing.T) {
	r, out := auditFourteen(t)
	r.prod = true
	r.cfg.MigrationTimeout = config.Duration(2 * time.Second)
	sentinel := errors.New("ledger offline")
	called := false
	start := func() error { called = true; return sentinel }
	for _, tc := range []struct {
		sql, answer string
		approve     bool
	}{
		{"vacuum;select 1", "", false}, {"vacuum", "no", false}, {"vacuum", "unprotected", true}, {"create table t14(id int)", "", true},
	} {
		called = false
		r.promptOverride = func(string) string { return tc.answer }
		out.Reset()
		_, err := r.execPreparedWrite(tc.sql, true, start)
		if err == nil || called != tc.approve || errors.Is(err, sentinel) != tc.approve {
			t.Error(tc, err, out.String())
		}
	}
}

func TestLiveFourteenthConnections(t *testing.T) {
	auditLive(t)
	r, out := auditFourteen(t)
	for _, cmd := range []string{`\find items.users where id=-7`, `\count items.users where id=1`, `\completion reload`} {
		out.Reset()
		if _, err := r.runMeta(cmd); err != nil {
			t.Fatal(cmd, err)
		}
		if strings.Contains(cmd, "find") && !strings.Contains(out.String(), "no matching rows") {
			t.Fatal(out.String())
		}
	}
	invalid := r.targets[0]
	invalid.DB = "absent_terox_14"
	r.targets = []cluster.Shard{invalid, r.shards[1]}
	r.checkHealth()
	if !strings.Contains(r.healthMsg, "1/2 unreachable") {
		t.Fatal(r.healthMsg)
	}
	out.Reset()
	if _, err := r.runMeta(`\find items.users where id=1`); err == nil || !strings.Contains(out.String(), "matches [shard_1 (1)]") || len(r.targets) != 2 {
		t.Fatal(err, out.String())
	}
	r.targets = r.targets[:1]
	r.checkHealth()
	if r.healthMsg != "unreachable" {
		t.Fatal(r.healthMsg)
	}
	if _, err := buildCatalog(r.mgr, r.targets, 1); err == nil {
		t.Fatal("unreachable catalog")
	}
}
func TestFourteenthLocalFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	path, err := historyPath()
	if err != nil || !strings.HasPrefix(path, home) {
		t.Fatal(path, err)
	}
	if _, err := serviceHistoryPath(home, ""); err == nil {
		t.Error("empty service")
	}
	blocked := filepath.Join(home, "file")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := serviceHistoryPath(blocked, "svc"); err == nil {
		t.Error("history in file")
	}
	t.Setenv("XDG_CONFIG_HOME", blocked)
	if _, err := historyPath(); err == nil {
		t.Error("bad config home")
	}
	if _, err := New(regressionConfig()); err == nil {
		t.Error("opened broken store")
	}
}

func TestFourteenthHistorySearch(t *testing.T) {
	m := newTestEditor()
	m.hist = []string{"select 1", "select 2"}
	m.histIdx = len(m.hist)
	typeStr(m, "draft")
	press(m, tea.KeyCtrlR)
	press(m, tea.KeyCtrlR)
	if m.line() != "select 2" {
		t.Error("Ctrl-R twice should recall latest", m.line())
	}
	press(m, tea.KeyCtrlR)
	if m.line() != "select 1" {
		t.Error(m.line())
	}
	typeStr(m, "select 29")
	if !strings.Contains(m.View(), "no match") || m.line() != "draft" {
		t.Error("stale match", m.View())
	}
	press(m, tea.KeyEnter)
	if m.done || m.line() != "draft" {
		t.Error("accepted a non-match", m.line())
	}
	press(m, tea.KeyCtrlR)
	typeStr(m, "select 1")
	press(m, tea.KeyLeft)
	if m.searching || m.cursor != 7 || m.line() != "select 1" {
		t.Error(m.line(), m.cursor)
	}
	m.historyNext()
	m.historyPrev()
	m.historyPrev()
	m.historyPrev()
	m.historyNext()
	m.historyNext()
	if m.line() != "select 1" {
		t.Error(m.line())
	}
}

func TestFourteenthTeaViewport(t *testing.T) {
	m := newTestEditor()
	m.Update(tea.WindowSizeMsg{Width: 52, Height: 16})
	if m.width != 52 {
		t.Fatal(m.width)
	}
	m.acceptSelected()
	m.backspace()
	m.deleteWord()
	typeStr(m, "select * from o")
	press(m, tea.KeyUp)
	if m.sel != len(m.cands)-1 || !m.menuActive || !strings.Contains(m.View(), "order") {
		t.Error(m.View())
	}
	m.cands = []string{"a"}
	m.full = []string{"a"}
	m.detail = []string{candDetail(complete.Candidate{Kind: complete.KColumn, Detail: "int"})}
	for i := 0; i < menuMaxRows+2; i++ {
		m.cands = append(m.cands, "orders")
		m.full = append(m.full, "rders")
		m.detail = append(m.detail, "table")
	}
	m.sel = 0
	if view := m.View(); !strings.Contains(view, "more") || !strings.Contains(view, ":int") {
		t.Error(view)
	}
	m.sel = len(m.cands) - 1
	if strings.Contains(m.renderMenu(), "more") {
		t.Error("menu not scrolled")
	}
	m = newTestEditor()
	m.input = []rune("ab  \n\t界")
	if start, end := m.lineBounds(1); start != 0 || end != 4 {
		t.Error(start, end)
	}
	m.cursor = 4
	if m.wordLeft() != 0 {
		t.Error(m.wordLeft())
	}
	m.deleteWord()
	if m.line() != "\n\t界" {
		t.Error(m.line())
	}
	press(m, tea.KeyRight)
	if m.cursor != 1 || runeDisplayWidth('\t') != 4 || m.View() == "" {
		t.Error(m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight, Alt: true})
	if m.cursor != 3 {
		t.Error(m.cursor)
	}
	m.done = true
	if !strings.Contains(m.View(), "界") {
		t.Error(m.View())
	}
}
func TestLiveFourteenthExplain(t *testing.T) {
	auditLive(t)
	r, out := auditFourteen(t)
	r.cfg.QueryTimeout = config.Duration(2 * time.Second)
	r.stmtTimeout = "6s"
	for _, cmd := range []string{`\explain save`, `\explain --shard`, `\explain --sample`, `\explain analyze`, `\explain analyze delete from items.users`, `\explain save ../bad select 1`, `\explain save bad analyze update items.users set id=1`, `\explain save bad analyze`, `\explain compare absent`, `\explain -f "broken`} {
		if _, err := r.runMeta(cmd); err == nil {
			t.Error(cmd)
		}
	}
	for _, tc := range []struct{ cmd, want string }{
		{`\explain analyze --all select 1`, "cancelled"},
		{`\explain --sample 999 select count(*) from items.users`, "highest estimated self cost: Seq Scan"},
		{`\explain save p14 analyze select 1`, "p14"},
		{`\explain compare p14`, "cancelled"},
	} {
		out.Reset()
		if _, err := r.runMeta(tc.cmd); err != nil || !strings.Contains(out.String(), tc.want) {
			t.Error(tc.cmd, err, out.String())
		}
	}
	if out := trunc([]string{"one", "two", "three"}, 1); len(out) != 2 || out[1] != "…" {
		t.Error(out)
	}
}
func TestFourteenthStartup(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		target        string
		menuErr, want error
	}{
		{"", huh.ErrUserAborted, nil}, {"", io.ErrUnexpectedEOF, io.ErrUnexpectedEOF},
	} {
		r, err := New(regressionConfig())
		if err != nil {
			t.Fatal(err)
		}
		r.SetStartupTarget(tc.target)
		r.out = io.Discard
		r.runMenu = func(*huh.Form) error { return tc.menuErr }
		if err := r.Run(); !errors.Is(err, tc.want) {
			t.Error(err)
		}
	}
	t.Setenv("TEROX_EDITOR", "readline")
	for _, input := range []string{"\n", "\x03"} {
		cfg := regressionConfig()
		cfg.Services["svc"].Storages["local"].DBTemplate = "nonexistent_{p}"
		cfg.Services["svc"].Storages["local"].HostTemplate = "localhost"
		cfg.Services["svc"].Storages["local"].Port = 1
		r, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		r.SetStartupTarget("svc/local/0")
		var out bytes.Buffer
		r.out = &out
		r.editorInput = strings.NewReader(input)
		if err := r.Run(); err != nil || !strings.Contains(out.String(), "unreachable") {
			t.Error(input, err, out.String())
		}
	}
}

func TestFourteenthCompare(t *testing.T) {
	r, out := auditFourteen(t)
	for _, cmd := range []string{`\compare`, `\compare bad`, `\compare missing/local`, `\compare svc/bad`, `\compare svc/local extra`} {
		if _, err := r.runMeta(cmd); err == nil {
			t.Errorf("%s unexpectedly accepted", cmd)
		}
	}
	r.targets = nil
	if err := r.doCompare([]string{"svc/local"}); err == nil {
		t.Fatal("missing source")
	}
	out.Reset()
	r.reportSchemaDiff(map[string]map[string]string{"old": {}, "both": {"a": "text"}}, map[string]map[string]string{"both": {"b": "int"}})
	r.reportMapDiff("indexes", map[string]string{"old": "abc", "long": strings.Repeat("x", 80)}, map[string]string{"long": "y"}, true)
	printDiffSection(r, "many", make([]string, 35))
	for _, want := range []string{"table old: only in A", "both.a: only in A", "both.b: only in B", "old: only in A", "long: definition differs", "and 5 more"} {
		if !strings.Contains(out.String(), want) {
			t.Error(want, out.String())
		}
	}
}

func TestFourteenthCommandSession(t *testing.T) {
	r, out := auditFourteen(t)
	s, err := NewGUICommandSession(r.cfg, r.mgr)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, line := range []string{"", "select", " \\count items."} {
		if got, n, err := s.Complete("", line, len(line), nil); err != nil || len(got) != 0 || n != 0 {
			t.Error(line, got, n, err)
		}
	}
	if got, _, err := s.Complete("", `  \cou`, 99, nil); err != nil || len(got) == 0 {
		t.Error(got, err)
	}
	for _, cmd := range []string{"", "write", "migrate"} {
		if _, err := s.Run("svc/local/0", cmd, out); err == nil {
			t.Error(cmd)
		}
	}
	if _, err := s.Run("svc/local/1", "shards", out); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run("svc/local/1", "find", out); err == nil {
		t.Fatal("missing table")
	}
	if _, err := s.Run("", "shards", out); err == nil {
		t.Error("empty target reused previous storage after find")
	}
	s.Close()
	if _, err := s.Run("svc/local/0", "shards", out); err == nil {
		t.Fatal("closed")
	}
}

func TestLiveFourteenthCopy(t *testing.T) {
	auditLive(t)
	r, _ := auditFourteen(t)
	if err := r.retarget("0"); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{`\copy`, `\copy t to`, `\copy t to out unknown`, `\copy (select 1)) to bad`, `\copy t; to bad`, `\copy t from a.csv force`} {
		if _, err := r.runMeta(cmd); err == nil {
			t.Error(cmd)
		}
	}
	path := filepath.Join(t.TempDir(), "copy.csv")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	r.promptOverride = func(string) string { return "yes" }
	if err := r.doCopy(`\copy (select 1/0) to ` + path + " csv"); err == nil {
		t.Fatal("bad SQL")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "original" {
		t.Fatal(string(b), err)
	}
	if err := r.doCopy(`\copy (select count(*) as n from items.users) to ` + path + " csv"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "50\n") {
		t.Fatal(string(b), err)
	}
}

func TestFourteenthBaselineRollback(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const before = `[{"Plan":{"Node Type":"Result"}}]`
	const after = `[{"Plan":{"Node Type":"Sort"}}]`
	if err := saveBaseline("base", "select 1", before, planEnvelope{Service: "a"}, false); err != nil {
		t.Fatal(err)
	}
	dir, err := plansDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []int{1, 2, 3, 4, 5, 6} {
		n := 0
		fail := errors.New("rename failed")
		err := saveBaselineWithRename("base", "select 2", after, planEnvelope{Service: "b"}, true, func(from, to string) error {
			n++
			if n == step {
				return fail
			}
			return os.Rename(from, to)
		})
		if !errors.Is(err, fail) {
			t.Fatalf("step %d: %v", step, err)
		}
		old, err := loadBaseline("base")
		if err != nil || old.query != "select 1" || old.env.Service != "a" || old.root.Plan.NodeType != "Result" {
			t.Fatal(step, old, err)
		}
		if matches, err := filepath.Glob(filepath.Join(dir, ".save-*")); err != nil || len(matches) != 0 {
			t.Fatal(matches, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "base.env"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if env := readBaselineEnvelope(dir, "base"); env != (planEnvelope{}) {
		t.Fatal(env)
	}
	if err := os.WriteFile(filepath.Join(dir, "base.sql"), []byte("select 1; select 2"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadBaseline("base"); err == nil {
		t.Fatal("accepted multiple statements")
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "base.sql"))
	if _, err := loadBaseline("base"); err == nil {
		t.Fatal("config is file")
	}
	if err := saveBaseline("base", "select 2", after, planEnvelope{}, true); err == nil {
		t.Fatal("config is file")
	}
}

func TestLiveFourteenthGuardedCopy(t *testing.T) {
	auditLive(t)
	r, out := auditFourteen(t)
	path := filepath.Join(t.TempDir(), "existing.csv")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(command, answer string) error {
		_, err := RunGUIGuardedCommand(r.cfg, r.mgr, "svc/local/0", command, answer, false, out)
		return err
	}
	cmd := `\copy (select 42) to ` + path + ` csv`
	if err := run(cmd, "yes"); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatal("unconfirmed overwrite", string(data), err)
	}
	if err := run(cmd+" force", "overwrite"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "42") {
		t.Fatal(string(data), err)
	}
	if err := run(`\copy (select 1) to`, ""); err == nil {
		t.Fatal("missing destination")
	}
	if err := run(`\explain analyze --all select 1`, "execute"); err != nil {
		t.Fatal(err)
	}
}

func TestFourteenthWorkload(t *testing.T) {
	r, _ := auditFourteen(t)
	r.targets = nil
	for _, order := range []string{"mean", "calls", "rows", "max"} {
		err := r.doStatements([]string{"--" + order, "--user", "postgres", "--db", "db", "--queryid", "42"})
		if err == nil || !strings.Contains(err.Error(), "no shard") {
			t.Error(order, err)
		}
	}
	if _, err := r.captureWorkload(); err == nil {
		t.Fatal("empty snapshot")
	}
	for _, ver := range []int{120000, 130000} {
		sql, _ := statementsQuery(ver, statementsOpts{orderBy: "max", limit: 1})
		if strings.Contains(sql, "s.max_exec_time") != (ver >= 130000) {
			t.Fatal(sql)
		}
	}
	rows := [][]any{{"x"}, {"", "a", "a", 9, 9}, {"1", "b", "a", 1, 1, "query"}, {"1", "a", "b", 1, 1, "query"}, {"1", "a", "a", 1, 1, "query"}}
	snap := buildWorkloadSnapshot([]db.ShardResult{{Result: &db.Result{Rows: rows}}})
	diff := diffWorkload(workloadSnapshot{}, snap)
	if len(diff) != 3 || diff[0].database != "a" || diff[0].role != "a" || diff[2].database != "b" {
		t.Fatal(diff)
	}
	key := workloadKey{"1", "a", "a"}
	zero := workloadSnapshot{stats: map[workloadKey]workloadStat{key: {}}}
	if diff := diffWorkload(snap, zero); len(diff) != 1 || !diff[0].reset {
		t.Fatal("lost reset to zero", diff)
	}
}

func TestFourteenthQuorumTypes(t *testing.T) {
	zero := math.Copysign(0, -1)
	a := &db.Result{Rows: [][]any{{zero, float32(zero)}}}
	b := &db.Result{Rows: [][]any{{float64(0), float32(0)}}}
	if !sameResult(a, b) || math.Signbit(quorumValue(zero).(float64)) || math.Signbit(float64(quorumValue(float32(zero)).(float32))) {
		t.Fatal("negative zero")
	}
	a.Cols = []db.Column{{DataTypeOID: 20}}
	if sameResult(a, b) {
		t.Error("missing type")
	}
	b.Cols = []db.Column{{DataTypeOID: 23}}
	if sameResult(a, b) {
		t.Error("different types")
	}
}

func TestFourteenthOfflineGuards(t *testing.T) {
	r, out := auditFourteen(t)
	r.prod = true
	r.writeMode = true
	r.cfg.MigrationTimeout = 0
	if err := r.healApply(); err == nil || !strings.Contains(err.Error(), "migration_timeout") {
		t.Fatal(err)
	}
	if _, err := RunGUIGuardedCommand(r.cfg, r.mgr, "svc/local/0", "heal --apply", "drop", true, out); err == nil || !strings.Contains(err.Error(), "migration_timeout") {
		t.Fatal(err)
	}
	if _, err := RunGUICommand(r.cfg, r.mgr, "missing", "shards", out); err == nil {
		t.Fatal("missing storage")
	}
	if _, err := RunGUIGuardedCommand(r.cfg, r.mgr, "missing", "explain analyze select 1", "execute", false, out); err == nil {
		t.Fatal("missing storage")
	}
	if err := MigratePreview(r.cfg, "svc/local", filepath.Join(t.TempDir(), "absent"), MigrateOptions{}, out); err == nil {
		t.Fatal("missing file")
	}
	for _, target := range []string{"bad", "unknown/local", "svc/local/99"} {
		if err := MigratePreviewSQL(r.cfg, target, "m", "select 1", MigrateOptions{}, out); err == nil {
			t.Error(target)
		}
	}
	ledger, err := store.LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.StartStage("svc/local", "m", "previous", nil, r.targets[:1]); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []MigrateOptions{{Resume: true}, {Force: true}} {
		out.Reset()
		err := MigratePreviewSQL(r.cfg, "svc/local/0", "m", "select 1", opts, out)
		if opts.Resume && err == nil || opts.Force && (err != nil || !strings.Contains(out.String(), "explicit reapply")) {
			t.Error(opts, err, out.String())
		}
	}
	r.prod = false
	r.targets = r.targets[:1]
	r.targets[0].Host = "localhost"
	r.targets[0].Port = 1
	if err := r.healDiagnose(); err == nil {
		t.Error("offline scan")
	}
	if err := r.healApply(); err == nil {
		t.Error("offline apply")
	}
	if _, err := r.captureWorkload(); err == nil {
		t.Error("offline snapshot")
	}
}

func TestFourteenthPrompts(t *testing.T) {
	for _, tc := range []struct{ name, prompt, want string }{
		{"explain", "proceed? [y/N] ", "yes"},
		{"terminate", "type 'yes' to terminate this backend: ", "yes"},
		{"heal", "Type 'drop' to proceed: ", "drop"},
	} {
		for _, cmd := range []string{"copy", "i", "include", "explain", "heal", "cancel", "terminate"} {
			want := ""
			if cmd == tc.name {
				want = tc.want
			}
			if got := guiPromptAnswer(cmd, tc.prompt); got != want {
				t.Error(cmd, tc, got)
			}
			if got := guiPromptAnswer(cmd, "Type 'unprotected' to proceed: "); got != "" {
				t.Error(cmd, got)
			}
		}
	}
}
