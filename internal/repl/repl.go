// Package repl implements the interactive SQL console and shared command handlers.
package repl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/huh"
	"github.com/chzyer/readline"

	"terox/internal/cluster"
	"terox/internal/complete"
	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/execution"
	"terox/internal/migration"
	"terox/internal/render"
	"terox/internal/sqlsplit"
	"terox/internal/store"
	"terox/internal/ui"
	"terox/internal/wizard"
)

// REPL owns session state for a selection of PostgreSQL shards.
type REPL struct {
	cfg  *config.Config
	mgr  *db.Manager
	rl   *readline.Instance
	comp *completer
	out  io.Writer
	// promptOverride is used by non-interactive frontends after they have shown
	// their own explicit confirmation dialog. The terminal keeps using readline.
	promptOverride func(string) string
	editorInput    io.Reader // With no override, Bubble Tea selects its terminal.
	runMenu        func(*huh.Form) error

	useTeaEditor bool
	history      []string
	histDir      string
	histPath     string
	histService  string
	historyOff   bool

	service       string
	storage       string
	shards        []cluster.Shard
	targets       []cluster.Shard // Active subset of the storage's shards.
	foundSelector string
	targetLabel   string

	writeMode bool
	timing    bool
	maxRows   int

	stmtTimeout       string
	prod              bool
	migrationRole     string
	expanded          bool
	impact            bool
	suggest           bool
	showSystemCatalog bool

	// catalogMu protects the snapshot and its lazy caches. A new epoch invalidates
	// outstanding loads when the active connection changes.
	catalogMu      sync.Mutex
	catalog        *complete.Catalog
	catalogLoading bool
	catalogEpoch   int
	catalogAttempt time.Time
	catalogErr     error
	// Show degraded catalog status once rather than on every keystroke.
	catalogNotice string
	// Coalesce concurrent requests for the same relation's columns.
	colFetching map[string]bool
	pkCache     map[string][]string
	pkFetching  map[string]bool
	serverVer   int

	// Keep the last result and its origin together for export.
	lastQuery      string
	lastCols       []string
	lastSchemas    map[int][]db.Column
	lastRows       [][]any
	lastIncomplete []string
	lastTruncated  bool
	lastTargets    []cluster.Shard

	queries *store.Queries
	applied *store.Applied
	now     func() string

	lastWorkload *workloadSnapshot

	startupTarget string

	healthMsg   string
	healthStale bool
}

// SetStartupTarget bypasses the connection menu with an explicit initial selection.
func (r *REPL) SetStartupTarget(t string) { r.startupTarget = t }

// New creates a session with its own connection manager.
func New(cfg *config.Config) (*REPL, error) {
	return newSession(cfg, true)
}

// A desktop command needs the completer and SQL engine, not a terminal or
// a goroutine reading stdin. Unanswered interactive prompts default to no.
func newSession(cfg *config.Config, terminal bool) (*REPL, error) {
	queries, err := store.LoadQueries()
	if err != nil {
		return nil, err
	}
	applied, err := store.LoadApplied()
	if err != nil {
		return nil, err
	}

	r := &REPL{
		cfg: cfg,
		mgr: db.NewManager(),

		out:         os.Stdout,
		writeMode:   cfg.WriteModeDefault,
		maxRows:     cfg.MaxRowsValue(),
		stmtTimeout: cfg.StatementTimeout,
		timing:      cfg.TimingEnabled(),
		impact:      cfg.ImpactEnabled(),
		suggest:     cfg.SuggestEnabled(),
		expanded:    cfg.ExpandedDefault(),
		queries:     queries,
		applied:     applied,
		now:         func() string { return time.Now().Format("2006-01-02 15:04:05") },
	}
	comp := newCompleter(r)
	r.comp = comp
	if !terminal {
		r.promptOverride = func(string) string { return "" }
		return r, nil
	}
	histPath, err := historyPath()
	if err != nil {
		return nil, err
	}
	r.histDir = filepath.Dir(histPath)
	r.histPath = histPath
	// TEROX_EDITOR overrides the configured editor.
	choice := os.Getenv("TEROX_EDITOR")
	if choice == "" {
		choice = cfg.Editor
	}
	if choice == "" {
		choice = "tea"
	}
	if choice == "tea" {
		r.useTeaEditor = true
	}
	return r, nil
}

func loadHistoryLines(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, ln := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(ln) != "" {
			out = append(out, decodeHistory(ln))
		}
	}
	return out
}

// Close releases session resources and connection pools.
func (r *REPL) Close() {
	r.mgr.Close()
	if r.rl != nil {
		_ = r.rl.Close()
	}
}

func (r *REPL) output() *render.Output { return render.Track(r.out) }

// Run selects the initial connection and processes input until exit.
func (r *REPL) Run() (err error) {
	defer r.Close()
	out := r.output()
	r.out = out
	defer out.Finish(&err)

	r.output().Printf("%s  %d service(s): %s\n",
		ui.Dim.Render("config: "+r.cfg.Path()),
		len(r.cfg.Services), strings.Join(r.cfg.ServiceNames(), ", "))

	if out.Err() != nil {
		return out.Err()
	}
	if r.cfg.IsEmpty() {
		r.output().Println("No clusters registered yet. Let's add one (\\add anytime).")
		if _, _, err := wizard.Run(r.cfg); err != nil {
			r.output().Printf("registration cancelled: %v\n", err)
			return nil
		}
	}

	if r.startupTarget != "" {
		if err := r.applyTarget(r.startupTarget); err != nil {
			return err
		}
	} else if err := r.selectContext(""); err != nil {
		if errors.Is(err, errSelectQuit) {
			return nil
		}
		return err
	}

	var buf strings.Builder
	for {
		if buf.Len() == 0 && r.healthStale {
			r.checkHealth()
			r.healthStale = false
			if r.healthMsg != "" {
				r.output().Println(ui.Danger.Render("⚠ " + r.healthMsg + " — check connectivity (\\ping for details)"))
			}
		}
		if buf.Len() == 0 {
			r.kickCatalog()
			if notice := r.takeCatalogNotice(); notice != "" {
				r.output().Println(ui.Dim.Render(notice))
			}
		}
		if out.Err() != nil {
			return out.Err()
		}
		line, err := r.readInputLine(buf.Len() > 0)
		if err == readline.ErrInterrupt {
			// At the prompt Ctrl-C exits. During execution it cancels only the current request.
			r.output().Println()
			return nil
		}
		if err == io.EOF {
			r.output().Println()
			return nil
		}
		if err != nil {
			return err
		}

		trimmed := strings.TrimSpace(line)

		// Only recognize commands at statement boundaries, not in multiline SQL.
		if buf.Len() == 0 && strings.HasPrefix(trimmed, "\\") {
			r.recordHistory(trimmed)
			quit, err := r.runMeta(trimmed)
			r.showError(err)
			if quit {
				return nil
			}
			continue
		}

		if trimmed == "" && buf.Len() == 0 {
			continue
		}

		buf.WriteString(line)
		buf.WriteByte('\n')

		// An open block comment requires another input line even after a semicolon.
		if sqlsplit.Terminated(buf.String()) {
			sql := strings.TrimSpace(buf.String())
			buf.Reset()
			r.recordHistory(sql)
			r.showError(r.runStatement(strings.TrimSuffix(sql, ";")))
		}
	}
}

// readline starts a background reader. Initialize it only when needed and synchronize its first
// read with Close, even on immediate EOF.
func (r *REPL) readClassic(prompt string) (string, error) {
	if r.rl == nil {
		cfg := &readline.Config{
			AutoComplete:      r.comp,
			Painter:           &painter{r: r, comp: r.comp},
			HistoryFile:       "", // persistence is handled by appendHistory
			HistorySearchFold: true,
			// Disable automatic history so sensitive statements cannot bypass the shared filter.
			DisableAutoSaveHistory: true,
			InterruptPrompt:        "^C",
			EOFPrompt:              "\\q",
		}
		if r.editorInput != nil {
			cfg.Stdin = io.NopCloser(r.editorInput)
			cfg.Stdout = r.out
			cfg.Stderr = r.out
			cfg.FuncIsTerminal = func() bool { return false }
		}
		rl, err := readline.NewEx(cfg)
		if err != nil {
			return "", err
		}
		r.rl = rl
		for _, line := range loadHistoryLines(r.histPath) {
			_ = rl.SaveHistory(line)
		}
	}
	r.rl.SetPrompt(prompt)
	return r.rl.Readline()
}

func (r *REPL) readInputLine(continuation bool) (string, error) {
	prompt := r.prompt(continuation)
	if !r.useTeaEditor {
		return r.readClassic(prompt)
	}
	line, err := r.readLineTea(prompt)
	switch err {
	case errEditorInterrupt:
		return "", readline.ErrInterrupt
	case errEditorEOF:
		return "", io.EOF
	case nil:
		// Record complete statements, never unfiltered input fragments.
		return line, nil
	default:
		return "", err
	}
}

func (r *REPL) prompt(continuation bool) string {
	if continuation {
		return strings.Repeat(" ", r.promptWidth()-len(".. ")) + ui.Dim.Render(".. ")
	}
	coloredHead := ui.Service.Render(fmt.Sprintf("%s/%s", r.service, r.storage)) +
		ui.Shard.Render("("+r.targetDisplay()+")") + " " + r.statusColored()
	arrow := " " + ui.Arrow.Render("=> ")
	if r.writeMode {
		arrow = " " + ui.Danger.Render("=> ")
	}
	return coloredHead + arrow
}

func (r *REPL) contextLabel() string {
	return fmt.Sprintf("%s/%s(%s)", r.service, r.storage, r.targetDisplay())
}

func (r *REPL) targetDisplay() string {
	if len(r.targets) == 1 {
		return labelWithDB(r.targets[0])
	}
	return r.targetLabel
}

func labelWithDB(s cluster.Shard) string { return s.LabelDB() }

func (r *REPL) statusPlain() string {
	env, mode := "staging", "ro"
	if r.prod {
		env = "prod"
	}
	if r.writeMode {
		mode = "wr"
	}
	st := r.stmtTimeout
	if st == "" {
		st = "off"
	}
	return fmt.Sprintf("[%s %s st=%s]%s", env, mode, st, healthSuffixPlain(r.healthMsg))
}

func healthSuffixPlain(msg string) string {
	if msg == "" {
		return ""
	}
	return " (" + msg + ")"
}

func (r *REPL) statusColored() string {
	env := ui.Safe.Render("staging")
	if r.prod {
		env = ui.Danger.Render("prod")
	}
	mode := ui.Safe.Render("ro")
	if r.writeMode {
		mode = ui.Danger.Render("wr")
	}
	st := r.stmtTimeout
	if st == "" {
		st = "off"
	}
	status := ui.Dim.Render("[") + env + " " + mode + " " +
		ui.Dim.Render("st=") + ui.Timeout.Render(st) + ui.Dim.Render("]")
	if r.healthMsg != "" {
		status += ui.Danger.Render(" (" + r.healthMsg + ")")
	}
	return status
}

func (r *REPL) checkHealth() {
	if len(r.targets) == 0 {
		r.healthMsg = ""
		return
	}
	// Retry only failed probes to allow extra time for a cold TLS handshake.
	failed := r.pingFailures(r.targets, 3*time.Second)
	if len(failed) > 0 {
		retry := time.Duration(r.cfg.QueryTimeout)
		if retry < 10*time.Second {
			retry = 10 * time.Second
		}
		failed = r.pingFailures(failed, retry)
	}
	switch down := len(failed); {
	case down == 0:
		r.healthMsg = ""
	case len(r.targets) == 1:
		r.healthMsg = "unreachable"
	default:
		r.healthMsg = fmt.Sprintf("%d/%d unreachable", down, len(r.targets))
	}
}

func (r *REPL) pingFailures(shards []cluster.Shard, perShardTimeout time.Duration) []cluster.Shard {
	conc := r.cfg.ProbeConcurrency(len(shards))
	if conc <= 0 {
		conc = 16
	}
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed []cluster.Shard
	for _, s := range shards {
		wg.Add(1)
		sem <- struct{}{} // Acquire before spawning to bound the number of waiting workers.
		go func(s cluster.Shard) {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), perShardTimeout)
			defer cancel()
			if err := r.mgr.Ping(ctx, s); err != nil {
				mu.Lock()
				failed = append(failed, s)
				mu.Unlock()
			}
		}(s)
	}
	wg.Wait()
	return failed
}

// Preserve the cause for callers without printing an error twice.
type reportedError struct{ error }

func (e reportedError) Unwrap() error { return e.error }
func (r *REPL) showError(err error) {
	var shown reportedError
	if err != nil && !errors.As(err, &shown) {
		r.output().Printf("error: %v\n", err)
	}
}

func (r *REPL) runStatement(sql string) error {
	if strings.TrimSpace(sql) == "" {
		return nil
	}
	if len(r.targets) == 0 {
		return errors.New("no shards selected")
	}
	r.lastQuery = strings.TrimSpace(sql)
	// A failed statement must not leave the previous result available for export.
	r.clearLastResult()

	// Use one policy decision for validation, warnings and execution.
	plan := (execution.Planner{}).Plan(execution.Request{SQL: sql, WriteMode: r.writeMode})
	if plan.Refused() {
		switch plan.Refusal.Code {
		case execution.RefuseTxControl:
			r.refuseTxControl()
		case execution.RefuseSessionState:
			r.refuseSessionState(plan.Refusal.Message)
		default:
			r.output().Println(plan.Refusal.Message)
		}
		return reportedError{errors.New(plan.Refusal.Message)}
	}
	if !plan.IsWrite {
		return r.execRead(sql)
	}

	r.previewImpact(sql)
	for _, w := range plan.Warnings {
		r.output().Println(ui.Danger.Render("⚠ " + w))
	}
	// Treat typed SQL as the body of the guarded transaction.
	results, err := r.execWrite(sql, true)
	if errors.Is(err, errWriteRefused) {
		return reportedError{err}
	}
	if err != nil {
		return err
	}
	for _, res := range results {
		if res.Err != nil {
			return reportedError{res.Err}
		}
	}
	return nil
}

func (r *REPL) refuseTxControl() {
	r.output().Println("refused: this statement carries its own BEGIN/COMMIT/ROLLBACK or SET ROLE,")
	r.output().Println("which would bypass terox's protective wrapper (set local role + statement_timeout + lock_timeout).")
	r.output().Println("remove the transaction control so terox can wrap it, or use \\i <file> to run a self-contained script verbatim (you own the role/timeouts).")
}

func (r *REPL) refuseSessionState(reason string) {
	r.output().Println(reason)
}

func (r *REPL) refuseForbidden(op string) {
	r.output().Printf("refused: %s is permanently disabled in terox.\n", op)
	r.output().Println("  it irreversibly destroys an entire shard database and has no safe path from this client —")
	r.output().Println("  if you truly intend it, do it out-of-band with psql/admin tooling.")
}

func pgDurationToGo(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "0" || s == "off" {
		return 0, false
	}
	i := 0
	for i < len(s) && (s[i] == '.' || (s[i] >= '0' && s[i] <= '9')) {
		i++
	}
	val, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, false
	}
	var mult time.Duration
	switch strings.TrimSpace(s[i:]) {
	case "us":
		mult = time.Microsecond
	case "ms", "":
		mult = time.Millisecond
	case "s":
		mult = time.Second
	case "min":
		mult = time.Minute
	case "h":
		mult = time.Hour
	case "d":
		mult = 24 * time.Hour
	default:
		return 0, false
	}
	return time.Duration(val * float64(mult)), true
}

func (r *REPL) execRead(sql string) error {
	ctx, cancel := interruptible()
	defer cancel()
	return r.execReadCtx(ctx, sql)
}

func (r *REPL) execReadCtx(parent context.Context, sql string) error {
	// Reads can also enter here without passing through runStatement.
	r.clearLastResult()
	if err := singleStatement(sql); err != nil {
		r.output().Println(err)
		return reportedError{err}
	}
	defer r.mgr.ScopedReadTimeout(r.stmtTimeout)()
	ctx := parent
	timeout := time.Duration(r.cfg.QueryTimeout)
	if st, ok := pgDurationToGo(r.stmtTimeout); ok && st+2*time.Second > timeout {
		timeout = st + 2*time.Second // Allow the server timeout to report its own error first.
	}
	// Fetch only the rows the editor can display. Export streams the full query again if
	// truncated. Zero explicitly requests an uncapped result.
	readLimit := r.maxRows
	if len(r.targets) == 1 {
		cctx, cancel := contextWithOptionalTimeout(ctx, timeout)
		defer cancel()
		res, err := r.mgr.ExecLimit(cctx, r.targets[0], sql, true, readLimit)
		if err != nil {
			r.output().Printf("error: %v\n", oneLine(err.Error()))
			return reportedError{err}
		}
		if res != nil && res.IsSelect {
			r.lastCols, r.lastRows = res.Columns, res.Rows
			r.lastTruncated = res.Truncated
			r.lastSchemas = map[int][]db.Column{r.targets[0].Position: res.Cols}
			r.recordResultProvenance(sql)
		}
		if r.expanded {
			render.Vertical(r.out, res, r.maxRows, r.timing)
		} else {
			render.Single(r.out, res, r.maxRows, r.timing)
		}
		return nil
	}
	results := r.fanoutLimit(ctx, r.targets, sql, true, timeout, readLimit)
	// Do not offer an export when no shard returned a row set.
	if anySelect(results) {
		r.lastCols, r.lastRows = render.Merge(results)
		r.lastTruncated = anyTruncated(results)
		r.lastSchemas = make(map[int][]db.Column, len(results))
		for _, sr := range results {
			if sr.Err != nil || sr.Result == nil || !sr.Result.IsSelect {
				r.lastIncomplete = append(r.lastIncomplete, sr.Shard.Label)
			} else {
				r.lastSchemas[sr.Shard.Position] = sr.Result.Cols
			}
		}
		r.recordResultProvenance(sql)
	}
	render.Multi(r.out, results, r.maxRows)
	for _, sr := range results {
		if sr.Err != nil {
			return reportedError{sr.Err}
		}
	}
	return parent.Err()
}

func (r *REPL) clearLastResult() {
	r.lastIncomplete = nil
	r.lastSchemas = nil
	r.lastCols, r.lastRows, r.lastTruncated, r.lastTargets = nil, nil, false, nil
}

// Preserve the exact shard selection for replay, including reads issued directly by watch.
func (r *REPL) recordResultProvenance(sql string) {
	r.lastQuery = strings.TrimSpace(sql)
	r.lastTargets = append([]cluster.Shard(nil), r.targets...)
}

func anyTruncated(results []db.ShardResult) bool {
	for _, sr := range results {
		if sr.Err == nil && sr.Result != nil && sr.Result.Truncated {
			return true
		}
	}
	return false
}

func anySelect(results []db.ShardResult) bool {
	for _, sr := range results {
		if sr.Err == nil && sr.Result != nil && sr.Result.IsSelect {
			return true
		}
	}
	return false
}

// errWriteRefused means no shard started. Rollout callers must report pending work, not a
// successful empty result.
var errWriteRefused = errors.New("write refused before execution")

func (r *REPL) execWrite(sql string, wrap bool) ([]db.ExecResult, error) {
	return r.execPreparedWrite(sql, wrap, func() error { return nil })
}

func (r *REPL) execPreparedWrite(sql string, wrap bool, start func() error) ([]db.ExecResult, error) {
	if err := r.output().Err(); err != nil {
		return nil, err
	}
	// A write invalidates the previously cached result even when refused.
	r.clearLastResult()
	// Never allow DROP DATABASE, including in unwrapped scripts.
	if op := migration.ForbiddenOperation(sql); op != "" {
		r.refuseForbidden(op)
		return nil, errWriteRefused
	}
	// Check transaction and session controls before choosing an execution path. Commands such as
	// DISCARD ALL must not bypass these checks through the autocommit path.
	if wrap {
		if migration.HasTxControl(sql) {
			r.refuseTxControl()
			return nil, errWriteRefused
		}
		if reason := migration.SessionStateViolation(sql); reason != "" {
			r.refuseSessionState(reason)
			return nil, errWriteRefused
		}
	}
	plan := migration.Classify(sql)
	if plan.Mixed {
		r.output().Println("mixed file: it blends CONCURRENTLY/VACUUM with transactional statements.")
		r.output().Println("split the non-transactional statements into a separate file — they cannot share a transaction.")
		return nil, errWriteRefused
	}
	if plan.NonTransactional {
		// Commands such as CREATE INDEX CONCURRENTLY cannot run in the transaction wrapper.
		r.output().Println(ui.Danger.Render("⚠ non-transactional statement(s) — cannot run in a transaction,"))
		r.output().Println("  so they run WITHOUT the set role + statement_timeout + lock_timeout wrapper (only the client migration_timeout applies).")
		if r.prod {
			// Without transaction-local server guards, the client deadline is the only bound.
			if r.cfg.MigrationTimeout <= 0 {
				r.output().Println(ui.Danger.Render("refused: non-transactional migration on PROD has no time bound"))
				r.output().Println("  these statements cannot use the server statement_timeout, and migration_timeout is 0 (unbounded).")
				r.output().Println("  set a client deadline in config.yaml (e.g. migration_timeout: 30m) before running this on prod.")
				return nil, errWriteRefused
			}
			r.output().Printf("  this runs UNPROTECTED on PROD across %d shard(s) [%s] (client migration_timeout %s).\n", len(r.targets), r.targetLabel, time.Duration(r.cfg.MigrationTimeout))
			if strings.TrimSpace(r.readLine("Type 'unprotected' to proceed: ")) != "unprotected" {
				r.output().Println("cancelled")
				return nil, errWriteRefused
			}
		}
		if err := start(); err != nil {
			return nil, err
		}
		defer r.resetCatalog()
		results := r.runForEach(func(ctx context.Context, s cluster.Shard) (int64, error) {
			return r.mgr.ExecScript(ctx, s, plan.Statements)
		})
		// Failed concurrent builds can leave unusable indexes behind.
		if hasCreateIndexConcurrently(plan.Statements) && anyExecError(results) {
			r.warnInvalidIndexLeftover()
		}
		return results, nil
	}
	payload := sql
	if wrap {
		built, err := migration.BuildTransactional(sql, r.role(), r.stmtTimeout, r.cfg.LockTimeout)
		if err != nil {
			r.output().Printf("migration aborted: %v\n", err)
			return nil, err
		}
		payload = built
	}
	if err := start(); err != nil {
		return nil, err
	}
	defer r.resetCatalog()
	return r.runForEach(func(ctx context.Context, s cluster.Shard) (int64, error) {
		if !wrap {
			return r.mgr.ExecFile(ctx, s, payload)
		}
		return r.mgr.ExecOnce(ctx, s, payload)
	}), nil
}

func (r *REPL) runForEach(fn func(context.Context, cluster.Shard) (int64, error)) []db.ExecResult {
	ctx, cancel := interruptible()
	defer cancel()
	timeout := time.Duration(r.cfg.MigrationTimeout) // Zero delegates timeout enforcement to PostgreSQL.
	if len(r.targets) == 1 {
		cctx, c2 := contextWithOptionalTimeout(ctx, timeout)
		defer c2()
		start := time.Now()
		affected, err := fn(cctx, r.targets[0])
		res := db.ExecResult{Shard: r.targets[0], Affected: affected, Err: err, Duration: time.Since(start)}
		render.WriteSingle(r.out, res)
		return []db.ExecResult{res}
	}
	results := r.mgr.ForEachShard(ctx, r.targets, r.cfg.Concurrency(len(r.targets)), timeout, r.cfg.StopWritesOnError(), fn)
	render.ExecResults(r.out, results)
	return results
}

// The storage chooses the write role independently of the production flag.
func (r *REPL) role() string {
	return r.migrationRole
}

// readline returns the unfinished text alongside ErrInterrupt. It is not
// consent and must not be used as a parameter or a shard selection either.
func (r *REPL) promptAnswer(prompt string) (string, error) {
	if err := r.output().Err(); err != nil {
		return "", err
	}
	if r.promptOverride != nil {
		return r.promptOverride(prompt), nil
	}
	line, err := r.readClassic(prompt)
	if err != nil {
		return "", fmt.Errorf("input cancelled: %w", err)
	}
	return line, nil
}

// readLine is for explicit confirmations only; an empty answer always declines.
func (r *REPL) readLine(prompt string) string {
	line, _ := r.promptAnswer(prompt)
	return line
}

func (r *REPL) requiredAnswer(prompt string) (string, error) {
	line, err := r.promptAnswer(prompt)
	if err != nil {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "", fmt.Errorf("empty input; cancelled")
	}
	return line, nil
}

func historyPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	d := filepath.Join(dir, "terox")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	hist := filepath.Join(d, "history")
	// Query history can contain sensitive data. Limit access to the owner.
	if f, err := os.OpenFile(hist, os.O_CREATE, 0o600); err == nil {
		_ = f.Close()
	}
	_ = os.Chmod(hist, 0o600)
	return hist, nil
}

// Escape service names so they cannot create subdirectories or escape the history directory.
func serviceHistoryPath(dir, service string) (string, error) {
	if dir == "" || strings.TrimSpace(service) == "" {
		return "", fmt.Errorf("history service is empty")
	}
	path := filepath.Join(dir, "history-"+url.PathEscape(service))
	if f, err := os.OpenFile(path, os.O_CREATE, 0o600); err != nil {
		return "", err
	} else if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// Switch both editors to the same service-specific history.
func (r *REPL) switchHistory(service string) error {
	if r.histDir == "" || service == "" || r.histService == service {
		return nil
	}
	path, err := serviceHistoryPath(r.histDir, service)
	if err != nil {
		return err
	}
	lines := loadHistoryLines(path)
	if r.rl != nil {
		r.rl.ResetHistory()
		for _, line := range lines {
			_ = r.rl.SaveHistory(line)
		}
	}
	r.histPath = path
	r.histService = service
	if r.useTeaEditor {
		r.history = lines
	} else {
		r.history = nil
	}
	return nil
}

// Route both editors through one filter before adding anything to memory or disk.
func (r *REPL) recordHistory(sql string) {
	sql = strings.TrimSpace(sql)
	if sql == "" || r.historyOff || isSensitiveStatement(sql) {
		return
	}
	if r.histPath != "" {
		if err := appendHistory(r.histPath, sql); err != nil {
			r.output().Printf("history: %v\n", err)
		}
	}
	if r.rl != nil {
		if err := r.rl.SaveHistory(sql); err != nil {
			r.output().Printf("history: %v\n", err)
		}
	}
	if r.useTeaEditor {
		r.history = append(r.history, sql)
	}
}

func (r *REPL) runHistory(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: \\history [clear|off|on]")
	}
	sub := ""
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "":
		state := "on"
		if r.historyOff {
			state = "off"
		}
		r.output().Printf("history recording: %s for service %s. Up/Down to navigate, Ctrl-R to search.\n", state, r.service)
		r.output().Println("  \\history clear   wipe stored history (disk + this session)")
		r.output().Println("  \\history off|on  stop/resume recording for this session")
	case "clear":
		if err := r.clearHistory(); err != nil {
			return fmt.Errorf("clear history: %w", err)
		}
		r.output().Println("history cleared.")
	case "off":
		r.historyOff = true
		r.output().Println("history recording off for this session (\\history on to resume).")
	case "on":
		r.historyOff = false
		r.output().Println("history recording on.")
	default:
		return fmt.Errorf("unknown \\history option %q (use: clear, off, on)", sub)
	}
	return nil
}

func (r *REPL) clearHistory() error {
	if r.histPath != "" {
		if err := os.Truncate(r.histPath, 0); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	r.history = nil
	if r.rl != nil {
		r.rl.ResetHistory()
	}
	return nil
}

// Prefer skipping a harmless history entry to persisting a credential.
func isSensitiveStatement(sql string) bool {
	up := strings.ToUpper(sql)
	for _, kw := range []string{"PASSWORD", "SECRET", "WITH PASSWORD", "SET PASSWORD",
		"CREATE USER", "ALTER USER", "CREATE ROLE", "ALTER ROLE", "ENCRYPTED PASSWORD"} {
		if strings.Contains(up, kw) {
			return true
		}
	}
	return false
}

func oneLine(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
}

func (r *REPL) huhSelect(title string, options []string) (choice string, aborted bool, err error) {
	opts := make([]huh.Option[string], len(options))
	for i, o := range options {
		opts[i] = huh.NewOption(o, o)
	}
	km := huh.NewDefaultKeyMap()
	km.Quit = key.NewBinding(key.WithKeys("ctrl+c", "esc"))
	form := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title(title).Height(12).
			Filtering(false).Options(opts...).Value(&choice),
	)).WithKeyMap(km)
	if r.runMenu != nil {
		err = r.runMenu(form)
	} else {
		err = form.Run()
	}
	if errors.Is(err, huh.ErrUserAborted) {
		return "", true, nil
	}
	return choice, false, err
}

func singleStatement(sql string) error {
	if len(sqlsplit.Split(sql)) != 1 {
		return fmt.Errorf("expected exactly one SQL statement")
	}
	return nil
}
