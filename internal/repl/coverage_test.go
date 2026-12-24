package repl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/chzyer/readline"

	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/explain"
	"terox/internal/export"
	"terox/internal/render"
	"terox/internal/ui"
)

func TestLiveCoveragePlans(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	mgr := db.NewManager()
	defer mgr.Close()
	const target = "svc/local/all"
	const sql = "select id from items.users where id=12"
	for _, q := range []string{"", "select 1; select 2", "delete from items.users", "select * from coverage_missing"} {
		if err := Plan(cfg, target, q, true, io.Discard); err == nil {
			t.Error(q)
		}
		if _, err := GUIExplain(t.Context(), cfg, mgr, GUIExplainRequest{Target: target, SQL: q, Analyze: true, Confirmation: "execute"}); err == nil {
			t.Error(q)
		}
	}
	if err := Plan(cfg, "missing", sql, false, io.Discard); err == nil {
		t.Fatal("missing service")
	}
	for _, analyze := range []bool{false, true} {
		var out bytes.Buffer
		if err := Plan(cfg, target, sql, analyze, &out); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Shard    string
			Analyzed bool
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Shard != "shard_0" || result.Analyzed != analyze {
			t.Fatal(err, result)
		}
	}
	req := GUIExplainRequest{Target: target, SQL: sql, Analyze: true}
	if _, err := GUIExplain(t.Context(), cfg, mgr, req); err == nil {
		t.Fatal("missing confirmation")
	}
	req.Confirmation = "execute"
	for _, all := range []bool{false, true} {
		req.AllShards = all
		res, err := GUIExplain(t.Context(), cfg, mgr, req)
		want := 1
		if all {
			want = 3
		}
		if err != nil || len(res.Groups) == 0 || len(res.Failed) != 0 || res.ShardCount != want {
			t.Fatal(res, err)
		}
		measured := map[string]bool{}
		for _, group := range res.Groups {
			if len(group.Times) != len(group.Shards) || !group.Tree.Analyzed {
				t.Fatal(group)
			}
			for _, tm := range group.Times {
				measured[tm.Shard] = true
			}
		}
		if len(measured) != want {
			t.Fatal(measured)
		}
		if all {
			continue
		}
		save := GUISaveBaselineRequest{Name: "coverage", SQL: sql, PlanJSON: res.Groups[0].PlanJSON, Target: target}
		if err := GUISavePlanBaseline(save); err != nil {
			t.Fatal(err)
		}
		if err := GUISavePlanBaseline(save); err == nil {
			t.Error("expected overwrite refusal")
		}
		save.Overwrite = true
		if err := GUISavePlanBaseline(save); err != nil {
			t.Fatal(err)
		}
		if list, err := GUIPlanBaselines(); err != nil || len(list) != 1 || !list[0].Analyzed {
			t.Fatal(list, err)
		}
		cmp, err := GUIComparePlanBaseline(save.Name, save.PlanJSON)
		if err != nil || cmp.Before.Shape != cmp.After.Shape || cmp.Introduced == nil || len(cmp.Resolved) != 0 {
			t.Fatal(cmp, err)
		}
		if _, err := GUIComparePlanBaseline(save.Name, "invalid"); err == nil {
			t.Fatal("invalid plan")
		}
	}
	r, err := newSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err = r.applyTarget(target); err != nil {
		t.Fatal(err)
	}
	mustExec(t, mgr, r.targets[0], "create table public.coverage_local(id int)")
	defer cleanupExec(mgr, r.targets[0], "drop table public.coverage_local")
	res, err := GUIExplain(t.Context(), cfg, mgr, GUIExplainRequest{Target: target, SQL: "select * from public.coverage_local"})
	if err != nil || len(res.Groups) != 1 || len(res.Failed) != 2 || res.Groups[0].Representative != "shard_0" {
		t.Fatal(res, err)
	}
}
func TestLiveCoverageGuarded(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	cfg.MigrationTimeout = config.Duration(5 * time.Second)
	m := db.NewManager()
	defer m.Close()
	const target = "svc/local/0"
	var out bytes.Buffer
	run := func(command, confirm string, write bool) error {
		out.Reset()
		_, err := RunGUIGuardedCommand(cfg, m, target, command, confirm, write, &out)
		return err
	}
	for _, args := range [][2]string{{"", ""}, {`\unknown`, ""}, {`\terminate 42`, ""}, {`\heal`, "drop"}, {`\heal --apply`, "drop"}, {`\explain select 1`, ""}, {`\explain analyze select 1`, "yes"}, {`\copy t from /unused csv`, "load"}, {`\copy t to /unused csv force`, ""}, {`\copy t to "unclosed`, ""}, {`\i file`, "include"}, {`\include --allowed .`, "include"}, {`\i --allowed file`, "include"}} {
		if err := run(args[0], args[1], false); err == nil {
			t.Error(args)
		}
	}
	if err := run(`\explain analyze select 1`, "execute", false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "copy data.csv")
	command := fmt.Sprintf(`\copy (select 42) to %q csv`, path)
	if err := run(command, "", false); err != nil {
		t.Fatal(err)
	}
	if err := run(command+" force", "overwrite", false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "42") {
		t.Fatal(err, string(data))
	}
	for _, q := range []string{"delete from items.users", "update items.users set status='x' where id=7", "delete from coverage_missing where id=2"} {
		out.Reset()
		if err := RunGUIImpactPreview(cfg, m, target, q, &out); err != nil || !strings.Contains(out.String(), "impact preview") {
			t.Error(q, err, out.String())
		}
		if strings.Contains(q, "coverage_missing") && (!strings.Contains(out.String(), "unavailable") || strings.Contains(out.String(), "TOTAL: 0")) {
			t.Error(out.String())
		}
	}
	if err := RunGUIImpactPreview(cfg, m, "missing", "delete from x", &out); err == nil {
		t.Fatal("missing target")
	}
}
func TestLiveCoveragePerShard(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	for _, format := range []string{"table", "json", "envelope"} {
		var out bytes.Buffer
		err := Query(cfg, "svc/local/all", `select 1/(current_database()<>'shard_1')::int as v`, QueryOptions{Mode: "per-shard", Format: format}, &out)
		var partial *PartialError
		if !errors.As(err, &partial) {
			t.Fatal(err)
		}
		if format == "table" {
			if !strings.Contains(out.String(), "22012") || !strings.Contains(out.String(), "FAIL") {
				t.Error(out.String())
			}
			continue
		}
		var env export.PerShardEnvelope
		if err := json.Unmarshal(out.Bytes(), &env); err != nil || len(env.Results) != 3 || env.Shards.Failed != 1 || env.Results[1].Error == nil || env.Results[1].Error.SQLState != "22012" {
			t.Fatal(env, err)
		}
	}
}
func TestLiveCoverageHeal(t *testing.T) {
	auditLive(t)
	if os.Getenv("TEROX_LIVE_DIR") == "" || !net.ParseIP(auditHost()).IsLoopback() {
		t.Skip("requires isolated loopback fixtures")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	cfg.MigrationTimeout = config.Duration(10 * time.Second)
	r, err := newSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err = r.applyTarget("svc/local/0"); err != nil {
		t.Fatal(err)
	}
	admin := r.targets[0]
	// Never run heal on a shared database: use a database created by this test only.
	name := fmt.Sprintf("coverage_heal_%d", os.Getpid())
	mustExec(t, r.mgr, admin, "create database "+name)
	defer cleanupExec(r.mgr, admin, "drop database "+name+" with (force)")
	cfg.Services["svc"].Storages["local"].DBTemplate = name
	cfg.Services["svc"].Storages["local"].Count = 1
	if err = r.applyTarget("svc/local/0"); err != nil {
		t.Fatal(err)
	}
	s := r.targets[0]
	if s.DB != name {
		t.Fatal(s.DB)
	}
	mustExec(t, r.mgr, s, "create table test_heal(id int);insert into test_heal values (1),(1);create index keep_valid on test_heal(id)")
	if _, err := r.mgr.ExecOnce(t.Context(), s, "create unique index concurrently broken_idx on test_heal(id)"); err == nil {
		t.Fatal("expected duplicates")
	}
	var out bytes.Buffer
	r.out = &out
	if err := r.healDiagnose(); err != nil || !strings.Contains(out.String(), "broken_idx") {
		t.Fatal(err, out.String())
	}
	r.writeMode = true
	r.prod = true
	r.promptOverride = func(string) string { return "no" }
	if err := r.healApply(); err != nil || !strings.Contains(out.String(), "cancelled") {
		t.Fatal(err, out.String())
	}
	r.promptOverride = func(string) string { return "drop" }
	if err := r.healApply(); err != nil || !strings.Contains(out.String(), "dropped 1") {
		t.Fatal(err, out.String())
	}
	if err := r.healApply(); err != nil || !strings.Contains(out.String(), "no invalid indexes") {
		t.Fatal(err, out.String())
	}
	res, err := r.mgr.Exec(t.Context(), s, "select to_regclass('keep_valid')::text,to_regclass('broken_idx')", true)
	if err != nil || res.Rows[0][0] != "keep_valid" || res.Rows[0][1] != nil {
		t.Fatal(res, err)
	}
}

func TestCoverageTerminalMenus(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	r, err := newSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	choices := func(answers ...string) {
		r.runMenu = func(f *huh.Form) error {
			if len(answers) == 0 {
				t.Fatal("unexpected menu")
			}
			a := answers[0]
			answers = answers[1:]
			switch a {
			case "esc":
				return huh.ErrUserAborted
			case "error":
				return io.ErrUnexpectedEOF
			}
			return f.WithAccessible(true).WithOutput(io.Discard).WithInput(strings.NewReader(a + "\n")).Run()
		}
	}
	choices("esc")
	if !errors.Is(r.selectContext(""), errSelectQuit) {
		t.Fatal("expected cancelled storage")
	}
	choices("2", "esc", "2", "2")
	if err = r.selectContext(""); err != nil || len(r.targets) != 3 {
		t.Fatal(err)
	}
	choices("3")
	r.promptOverride = func(string) string { return "1..2" }
	if back, err := r.selectShardMenu(true); err != nil || back || len(r.targets) != 2 || r.targets[0].DB != "shard_1" {
		t.Fatal(back, err)
	}
	choices("esc")
	if _, err := r.selectShardMenu(false); err == nil {
		t.Fatal("cancelled selector")
	}
	choices("error")
	if _, err := r.selectShardMenu(true); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	choices("3")
	if err := r.resolveTargets(""); err != nil || len(r.targets) != 1 || r.targets[0].DB != "shard_0" {
		t.Fatal(err)
	}
	choices("8")
	r.promptOverride = func(string) string { return "750ms" }
	if err := r.setTimeout(nil); err != nil || r.stmtTimeout != "750ms" {
		t.Error(err, r.stmtTimeout)
	}
	choices("esc", "2", "1")
	if err := r.setTimeout(nil); err != nil || r.stmtTimeout != "750ms" {
		t.Error(err)
	}
	if err := r.doEditor(nil); err != nil || !r.useTeaEditor {
		t.Error(err)
	}
	if err := r.doEditor(nil); err != nil || r.useTeaEditor {
		t.Error(err)
	}
	cfg.Services["unused"] = &config.Service{}
	choices("1", "1", "esc")
	if !errors.Is(r.selectContext(""), errSelectQuit) {
		t.Fatal("back to service menu")
	}
	choices("error")
	if !errors.Is(r.selectContext(""), io.ErrUnexpectedEOF) {
		t.Fatal("picker error lost")
	}
	if r.selectContext("unused") == nil || r.selectContext("missing") == nil {
		t.Error("empty or missing service accepted")
	}
	cfg.Services["svc"].Storages["local"].Count = 1
	choices("2")
	if err = r.selectContext("svc"); err != nil || len(r.targets) != 1 {
		t.Error(err)
	}
}
func TestCoverageTerminalEditing(t *testing.T) {
	m := newTestEditor()
	if m.Init() != nil {
		t.Error("unexpected startup command")
	}
	typeStr(m, "abc def")
	press(m, tea.KeyCtrlLeft)
	if m.cursor != 4 {
		t.Fatal(m.cursor)
	}
	press(m, tea.KeyCtrlD)
	press(m, tea.KeyDelete)
	if m.line() != "abc f" {
		t.Error(m.line())
	}
	press(m, tea.KeyHome)
	press(m, tea.KeyCtrlRight)
	press(m, tea.KeyEnd)
	m.Update(tea.KeyMsg{Type: tea.KeyLeft, Alt: true})
	press(m, tea.KeyCtrlK)
	if m.line() != "abc " {
		t.Error(m.line())
	}
	press(m, tea.KeyCtrlU)
	press(m, tea.KeyCtrlD)
	if !m.done || !m.eof {
		t.Fatal("EOF not delivered")
	}
	m = newTestEditor()
	typeStr(m, "select 123")
	press(m, tea.KeyCtrlR)
	typeStr(m, "abc")
	press(m, tea.KeySpace)
	press(m, tea.KeyBackspace)
	press(m, tea.KeyCtrlG)
	if m.searching || m.line() != "select 123" {
		t.Fatal(m.line())
	}
	press(m, tea.KeyCtrlC)
	if !m.done || !m.interrupted {
		t.Fatal("interrupt lost")
	}
	for _, n := range []int{0, 7, 10, 1024} {
		if itoa(n) != fmt.Sprint(n) {
			t.Error(n)
		}
	}
}
func TestCoverageTerminalDiagnosis(t *testing.T) {
	r := newTestEditor().r
	var out bytes.Buffer
	r.out = &out
	orig := ui.Enabled
	defer func() { ui.Enabled = orig }()
	p := painter{r: r, comp: r.comp}
	for _, enabled := range []bool{false, true} {
		ui.Enabled = enabled
		if got := string(p.Paint([]rune("sel"), 3)); !strings.Contains(got, "sel") || (!enabled && got != "sel") {
			t.Error(got)
		}
		for _, conf := range []float64{0.4, 0.65, 0.9} {
			r.renderFinding(explain.Finding{Title: "skew", Severity: explain.Warning, Confidence: conf, Impact: "high", Node: "node", Evidence: []string{"data"}, Hypothesis: "cause", Checks: []string{"check"}, Actions: []string{"a\nb"}})
		}
	}
	for _, s := range []string{"high confidence", "medium confidence", "low confidence", "hypothesis:", "data", "possible action"} {
		if !strings.Contains(out.String(), s) {
			t.Error(s)
		}
	}
}

func TestCoverageTeaProgram(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TEROX_EDITOR", "")
	cfg := regressionConfig()
	cfg.Editor = ""
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	if r.rl != nil {
		t.Fatal("Tea unexpectedly started the readline terminal")
	}
	if !r.useTeaEditor {
		t.Fatal("expected tea default")
	}
	for _, tc := range []struct {
		input, want string
		err         error
	}{
		{"select 12;\r", "select 12;", nil}, {"\x03", "", readline.ErrInterrupt}, {"\x04", "", io.EOF},
	} {
		r.editorInput = strings.NewReader(tc.input)
		got, err := r.readInputLine(false)
		if !errors.Is(err, tc.err) || got != tc.want {
			t.Error(got, err)
		}
	}
}
func TestCoverageTerminalHelpers(t *testing.T) {
	entries := GUIHelpCatalog()
	if len(entries) == 0 || len(entries[0].Aliases) == 0 {
		t.Fatal("empty catalog")
	}
	entries[0].Aliases[0] = "changed"
	if GUIHelpCatalog()[0].Aliases[0] == "changed" {
		t.Error("shared catalog mutated")
	}
	prev := buildVersion
	defer SetVersion(prev)
	SetVersion("test")
	if buildVersion != "test" {
		t.Error(buildVersion)
	}
	if humanMB(2048) != "2.0 GB" || humanMB(3) != "3 MB" {
		t.Fatal("size formatting")
	}
	for _, v := range []any{int64(3), float64(3), float32(3), int16(3), int(3)} {
		if asFloat64(v) != 3 {
			t.Error(v)
		}
	}
	if asFloat64(nil) != 0 || !errors.Is(reportedError{io.EOF}, io.EOF) {
		t.Fatal("error or nil conversion")
	}
}
func TestLiveCoverageCommands(t *testing.T) {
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
	run := func(command string, ok bool) {
		t.Helper()
		out.Reset()
		if quit, err := r.runMeta(command); quit || (err == nil) != ok {
			t.Errorf("%s: %v %s", command, err, out.String())
		}
	}
	for _, cmd := range []string{`\write`, `\write off`, `\editor tea`, `\timing off`, `\suggest off`, `\impact on`, `\x`, `\x`, `\history`, `\maxrows unlimited`, `\maxrows`, `\dn`, `\dt`, `\di`, `\d`, `\s 0 2`, `\sets`, `\sets save pair`, `\sets`, `\s all`, `\s @pair`} {
		run(cmd, true)
	}
	if len(r.targets) != 2 || r.targets[1].DB != "shard_2" {
		t.Fatal("saved set not applied")
	}
	if err := r.runStatement("select current_database() as name"); err != nil {
		t.Fatal(err)
	}
	run(`\gx 0`, true)
	if len(r.targets) != 2 || r.expanded || !strings.Contains(out.String(), "shard_0") || strings.Contains(out.String(), "shard_2") {
		t.Error(out.String())
	}
	run(`\g 2`, true)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "/usr/bin/true")
	run(`\e`, true)
	if !strings.Contains(out.String(), "shard_0") {
		t.Error(out.String())
	}
	t.Setenv("VISUAL", "/usr/bin/false")
	run(`\e`, false)
	run(`\doctor`, true)
	if !strings.Contains(out.String(), "first of 2") {
		t.Error(out.String())
	}
	run(`\sets rm pair`, true)
	for _, cmd := range []string{`\g 99`, `\sets rm pair`, `\sets oops`, `\s @pair`, `\s 99`, `\c`, `\write invalid`, `\timing bad`, `\impact bad`, `\suggest bad`, `\migrate`, `\i`, `\edtor`, `\use missing`, `\advise`, `\advise select * from missing_coverage`, `\watch 1s delete from items.users`, `\watch 1s \write`, `\watch 1s \statements snapshot`} {
		run(cmd, false)
	}
	run(`\advise select * from items.users where status='a' order by id`, true)
	if out.Len() == 0 {
		t.Error("no advice")
	}
	r.runMenu = func(*huh.Form) error { return huh.ErrUserAborted }
	run(`\use svc`, true)
	if len(r.targets) != 2 {
		t.Fatal("cancelled switch lost selection")
	}
	if err := r.runStatement("drop database bad"); err == nil {
		t.Error("forbidden SQL")
	}
}
func TestLiveCoverageCatalog(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.out = io.Discard
	if err := r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	cat, err := BuildCompletionCatalog(r.mgr, r.targets, 2)
	if err != nil || cat == nil || !cat.HasSchema("items") {
		t.Fatal(err)
	}
	cols, cov := FetchCompletionColumns(r.mgr, r.targets, 2, "items", "users")
	if len(cols) != 2 || len(cov) < 2 {
		t.Fatal(cols, cov)
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		pk, ok := r.pkColumns("items", "users")
		if ok {
			if len(pk) != 1 || pk[0] != "id" {
				t.Fatal(pk)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("primary key lookup stalled")
		}
		time.Sleep(10 * time.Millisecond)
	}
	session, err := NewGUICommandSession(r.cfg, r.mgr)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, line := range []string{`\count items.us`, `\d items.us`, `\shard shard_`, `\explain select * from items.us`, `\find items.us`, `\diff items.us`, `\help exp`, `\completion st`, `\doctor --a`, `\timeout 5`, `\write o`, `\export j`, `\use sv`, `\c loc`} {
		suffixes, _, err := session.Complete("svc/local/all", line, len(line), cat)
		if err != nil || len(suffixes) == 0 {
			t.Error(line, err, suffixes)
		}
	}
	session.Close()
	if _, _, err := session.Complete("", "", 0, nil); err == nil {
		t.Fatal("closed session")
	}
}

func TestCoverageCommandFlagSuffixes(t *testing.T) {
	c := testCompleter()
	for _, tc := range []struct {
		line, suffix string
		n            int
	}{{`\doctor --a`, "ll", 3}, {`\heal --`, "apply", 2}, {`\heal --app`, "ly", 5}} {
		got, n := c.suggestions(tc.line, len(tc.line))
		if n != tc.n || len(got) != 1 || got[0] != tc.suffix {
			t.Error(tc, got, n)
		}
	}
	for _, line := range []string{`\explain --memory --sample 2 select 1`, `\explain --generic-plan select 1`, `\explain analyze --serialize --shard shard_0 select 1`} {
		if tail, ok := c.metaSQLTail(line); !ok || tail != "select 1" {
			t.Error(line, tail, ok)
		}
	}
}
func TestLiveCoverageQueryModes(t *testing.T) {
	auditLive(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := regressionConfig()
	for _, tc := range []struct {
		mode, sql, match string
		fail             bool
	}{
		{"first-success", `select 1/(current_database()<>'shard_1')::int as v`, "v", false},
		{"first-success", "select 1/0", "no shard", true},
		{"quorum", "select 1/0", "no shard", true},
		{"quorum", "select (current_database()='shard_0')::int as vote", "vote", false},
		{"aggregate", "select count(*) as n from items.users", "150", false},
		{"strict", "select 1/0", "failed", true},
		{"union", "", "no query", true},
		{"union", "select 1; select 2", "statement", true},
	} {
		var out bytes.Buffer
		err := Query(cfg, "svc/local/all", tc.sql, QueryOptions{Mode: tc.mode, Format: "table"}, &out)
		if (err != nil) != tc.fail || !strings.Contains(out.String()+fmt.Sprint(err), tc.match) {
			t.Error(tc, err, out.String())
		}
	}
}
func TestCoverageDoctorOutput(t *testing.T) {
	var out bytes.Buffer
	r := &REPL{out: &out}
	r.renderDoctor("local", []finding{{explain.Info, "info item", "i"}, {explain.Warning, "warn item", "w"}, {explain.Critical, "critical item", "c"}})
	for _, s := range []string{"info item", "warn item", "critical item"} {
		if !strings.Contains(out.String(), s) {
			t.Fatal(out.String())
		}
	}
	for _, v := range []any{int64(42), int32(42), int16(42), int(42), float64(42), "42", []byte("42")} {
		if n := cellInt([]any{v}, 0); n != 42 {
			t.Error(v, n)
		}
	}
	if cellInt(nil, 1) != 0 || cellInt([]any{"invalid"}, 0) != 0 {
		t.Fatal("invalid diagnostic value")
	}
}

func TestCoverageReadlineLifecycle(t *testing.T) {
	t.Setenv("TEROX_EDITOR", "readline")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := New(regressionConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.rl != nil || r.useTeaEditor {
		t.Fatal("unexpected startup state")
	}
	r.out = io.Discard
	r.editorInput = strings.NewReader("select 42;\nyes\n")
	if err = r.switchHistory("test"); err != nil {
		t.Fatal(err)
	}
	r.recordHistory("select 1;")
	line, err := r.readInputLine(false)
	if err != nil || line != "select 42;" || r.rl == nil {
		t.Fatal(line, err)
	}
	if answer, err := r.requiredAnswer("confirm: "); err != nil || answer != "yes" {
		t.Fatal(answer, err)
	}
	if _, err = r.promptAnswer("no answer"); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestLiveCoverageFanout(t *testing.T) {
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
	old := ui.Enabled
	defer func() { ui.Enabled = old }()
	ui.Enabled = true
	shards := append(r.targets, r.targets[0])
	got := r.fanoutLimit(t.Context(), shards, "select generate_series(1,4)", true, 3*time.Second, 2)
	if len(got) != 4 || !strings.Contains(out.String(), "4/4 shards (0 failed)") {
		t.Fatal(len(got), out.String())
	}
	for _, sr := range got {
		if sr.Err != nil || sr.Result == nil || len(sr.Result.Rows) != 2 || !sr.Result.Truncated {
			t.Fatal(sr.Err, sr.Result)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out.Reset()
	for _, sr := range r.fanoutLimit(ctx, shards, "select 1", true, time.Second, 0) {
		if !errors.Is(sr.Err, context.Canceled) {
			t.Fatal(sr.Err)
		}
	}
	if !strings.Contains(out.String(), "0/4 shards completed") {
		t.Fatal(out.String())
	}
	ui.Enabled = false
	for _, query := range []string{"select 1", `\activity`} {
		rd, wr := io.Pipe()
		_ = rd.Close()
		r.out = render.Track(wr)
		err := r.doWatch([]string{"10ms", query}, `\watch 10ms `+query)
		_ = wr.Close()
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Error(query, err)
		}
	}
}

func TestCoverageWriteBackstop(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		var out bytes.Buffer
		r := &REPL{out: &out}
		called := false
		_, err := r.execPreparedWrite("/* guarded */ drop database missing_db", wrap, func() error { called = true; return nil })
		if !errors.Is(err, errWriteRefused) || called || !strings.Contains(out.String(), "permanently disabled") {
			t.Fatal(err, called, out.String())
		}
	}
}

type previewOutput struct {
	bytes.Buffer
	sum string
}

func (p *previewOutput) FilePreview(sum string) { p.sum = sum }

func TestCoverageMigrationFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := newSession(regressionConfig(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := &previewOutput{}
	r.out = out
	if err := r.applyTarget("svc/local/all"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rollout.sql")
	if err := r.runMigrationFile(true, migrateOpts{path: path, dryRun: true}); !os.IsNotExist(err) {
		t.Error(err)
	}
	const sql = "create table coverage_preview(id int);"
	write := func(src string) {
		t.Helper()
		out.Reset()
		out.sum = ""
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(sql)
	for _, cmd := range []string{`\migrate --canary --batch 1 `, `\i `} {
		out.Reset()
		if _, err := r.runMeta(cmd + path); err != nil || !strings.Contains(out.String(), sql) || out.sum != fmt.Sprintf("%x", sha256.Sum256([]byte(sql))) || !strings.Contains(out.String(), "--expect "+out.sum) {
			t.Error(cmd, err, out.String())
		}
	}
	digest := out.sum
	for _, args := range [][]string{{"--expect"}, {"--expect", "no", path}, {"--expect", digest, "--expect", digest, path}, {path, path}} {
		if _, err := parseFileArgs(args); err == nil {
			t.Error(args)
		}
	}
	opts, err := parseFileArgs([]string{"--allowed", "--expect", digest, path})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.runMigrationFile(true, opts); err == nil || !strings.Contains(err.Error(), "write mode") {
		t.Error(err)
	}
	write(sql + "\n")
	if err := r.runMigrationFile(true, opts); err == nil || !strings.Contains(err.Error(), "changed since preview") {
		t.Error(err)
	}
	for _, tc := range []struct {
		src, want   string
		prod, apply bool
	}{
		{"vacuum; vacuum;", "[2/2]", false, false},
		{"vacuum;", "no time bound", true, false},
		{"drop database nonexistent", "forbidden", false, false},
		{"create table foo(id int); vacuum;", "mixed file", false, true},
	} {
		write(tc.src)
		r.prod = tc.prod
		r.cfg.MigrationTimeout = 0
		err := r.runMigrationFile(true, migrateOpts{path: path, dryRun: !tc.apply})
		if (err == nil) != (tc.want == "[2/2]") || !strings.Contains(fmt.Sprint(err)+out.String(), tc.want) {
			t.Error(tc, err, out.String())
		}
	}
}

func TestCoverageOfflineExplain(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	const before = `[{"Plan":{"Node Type":"Seq Scan","Relation Name":"t","Actual Total Time":3000,"Actual Rows":2000000,"Actual Loops":1,"Plan Rows":1,"Shared Read Blocks":4096,"Temp Written Blocks":4096,"Rows Removed by Filter":100000000},"Execution Time":3000}]`
	const after = `[{"Plan":{"Node Type":"Index Scan","Index Name":"by_id","Relation Name":"t","Actual Total Time":1,"Actual Rows":1,"Actual Loops":1,"Plan Rows":1},"Execution Time":1}]`
	a, b, bad := filepath.Join(dir, "before"), filepath.Join(dir, "after"), filepath.Join(dir, "bad")
	for path, data := range map[string]string{a: before, b: after, bad: "{"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	r := &REPL{out: &out, cfg: regressionConfig()}
	for _, cmd := range []string{`\explain -f ` + a, `\explain diff ` + a + " " + b, `\explain diff ` + b + " " + a} {
		if _, err := r.runMeta(cmd); err != nil {
			t.Fatal(cmd, err)
		}
	}
	for _, want := range []string{"execution:", "disk read:", "access path changes:", "resolved"} {
		if !strings.Contains(out.String(), want) {
			t.Error(want, out.String())
		}
	}
	for _, args := range []string{"", " diff", " -f " + dir, " -f " + bad, " diff " + dir + " " + b, " diff " + a + " " + dir, " diff " + a + " " + bad, " diff " + bad + " " + b, " select 1"} {
		if _, err := r.runMeta(`\explain` + args); err == nil {
			t.Error(args)
		}
	}
	for _, tc := range []struct{ name, sql, plan string }{{"../bad", "select 1", before}, {"bad", "select 1;select 2", before}, {"bad", "select 1", "{"}} {
		if err := saveBaseline(tc.name, tc.sql, tc.plan, planEnvelope{}, true); err == nil {
			t.Error(tc.name)
		}
	}
	for _, name := range []string{"../bad", "absent"} {
		if _, err := loadBaseline(name); err == nil {
			t.Error(name)
		}
	}
	for i, plan := range []string{before, after} {
		sql := fmt.Sprintf("select %d", i)
		if err := saveBaseline("saved", sql, plan, planEnvelope{}, true); err != nil {
			t.Fatal(err)
		}
		got, err := loadBaseline("saved")
		if err != nil || got.query != sql || !got.env.Analyze {
			t.Fatal(got, err)
		}
	}
	for _, v := range []any{before, []byte(before)} {
		if data, err := toJSON(v); err != nil || data != before {
			t.Fatal(err)
		}
	}
	if _, err := toJSON(make(chan int)); err == nil {
		t.Error("bad JSON")
	}
}
