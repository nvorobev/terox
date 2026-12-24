package repl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jedib0t/go-pretty/v6/text"

	"terox/internal/cluster"
	"terox/internal/execution"
	"terox/internal/explain"
	"terox/internal/ui"
)

func toJSON(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case []byte:
		return string(t), nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
}

func (r *REPL) doExplain(args []string, raw string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: \\explain [analyze] <query> | \\explain -f <plan.json>")
	}

	if args[0] == "diff" || args[0] == "-f" || args[0] == "--file" {
		parsed, err := tokenizeArgs(strings.TrimSpace(rawTail(raw, 1)))
		if err != nil {
			return err
		}
		args = parsed
	}
	// Saved plans can be compared without a live connection.
	if args[0] == "diff" {
		if len(args) != 3 {
			return fmt.Errorf("usage: \\explain diff <before.json> <after.json>")
		}
		return r.explainDiff(args[1], args[2])
	}

	if args[0] == "-f" || args[0] == "--file" {
		if len(args) != 2 {
			return fmt.Errorf("usage: \\explain -f <plan.json>")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		return r.renderExplain(string(data), "")
	}

	if len(r.targets) == 0 {
		return fmt.Errorf("no shard selected")
	}

	if args[0] == "save" {
		if len(args) < 3 {
			return fmt.Errorf("usage: \\explain save <name> [analyze] <query>")
		}
		return r.explainSave(args[1], args[2:], rawTail(raw, 3))
	}
	if args[0] == "compare" {
		if len(args) != 2 {
			return fmt.Errorf("usage: \\explain compare <name>")
		}
		return r.explainCompare(args[1])
	}

	// Preserve original SQL spacing and quoting rather than rejoining arguments.
	opts, query, err := parseExplainArgs(args, rawTail(raw, 1))
	if err != nil {
		return err
	}
	if query == "" {
		return fmt.Errorf("no query given")
	}
	if opts.analyze && execution.IsWrite(query) {
		return fmt.Errorf("EXPLAIN ANALYZE would execute this writing query — use plain \\explain (estimate) instead")
	}
	// ANALYZE executes the statement.
	// A volatile function can have side effects even in a SELECT.
	if opts.analyze {
		if d := execution.Classify(query); d.Level == execution.RiskVolatileSideEffect {
			r.output().Println(ui.Danger.Render("⚠ EXPLAIN ANALYZE executes the query: " + d.Reasons[0] + "; the read-only ROLLBACK cannot undo external side effects"))
		}
	}
	version := r.serverVersion()
	if err := opts.validateVersion(version); err != nil {
		return err
	}
	explainSQL := explainSQLFor(opts, version, query)

	shards, err := r.explainTargets(opts)
	if err != nil {
		return err
	}

	if len(shards) == 1 {
		planJSON, err := r.runExplain(shards[0], explainSQL, opts.analyze)
		if err != nil {
			return err
		}
		return r.renderExplain(planJSON, shards[0].Label)
	}

	// Confirm before executing the query on multiple shards.
	if opts.analyze {
		r.output().Printf("EXPLAIN ANALYZE will EXECUTE this query on %d shards.\n", len(shards))
		if !r.confirmYes("proceed? [y/N] ") {
			r.output().Println("cancelled (tip: \\explain analyze --first runs a single-shard canary)")
			return nil
		}
	}
	return r.explainAcrossShards(shards, explainSQL, opts)
}

type explainOpts struct {
	analyze     bool
	memory      bool   // MEMORY (PostgreSQL 17+)
	serialize   bool   // SERIALIZE TEXT (PostgreSQL 17+)
	genericPlan bool   // GENERIC_PLAN requires PostgreSQL 16 and cannot be combined with ANALYZE.
	mode        string // auto, first, all, outliers, shard, sample
	shardName   string
	sample      int
}

func rawTail(s string, n int) string {
	tok, prevSpace := 0, true
	for j, r := range s {
		if unicode.IsSpace(r) {
			prevSpace = true
			continue
		}
		if prevSpace {
			tok++
			if tok == n+1 {
				return s[j:]
			}
			prevSpace = false
		}
	}
	return ""
}

func (o explainOpts) validateVersion(version int) error {
	switch {
	case o.serialize && !o.analyze:
		return fmt.Errorf("--serialize requires analyze")
	case o.serialize && version < 170000:
		return fmt.Errorf("--serialize requires PostgreSQL 17+")
	case o.memory && version < 170000:
		return fmt.Errorf("--memory requires PostgreSQL 17+")
	case o.genericPlan && version < 160000:
		return fmt.Errorf("--generic-plan requires PostgreSQL 16+")
	}
	return nil
}

func parseExplainArgs(args []string, raw string) (explainOpts, string, error) {
	o := explainOpts{mode: "auto"}
	i := 0
	for i < len(args) {
		a := strings.ToLower(args[i])
		if o.mode != "auto" {
			switch a {
			case "--first", "-1", "--all", "--outliers", "--shard", "-s", "--sample":
				return o, "", fmt.Errorf("conflicting EXPLAIN shard selectors")
			}
		}
		switch a {
		case "analyze", "analyse":
			o.analyze = true
		case "--memory":
			o.memory = true
		case "--serialize":
			o.serialize = true
		case "--generic-plan":
			o.genericPlan = true
		case "--first", "-1":
			o.mode = "first"
		case "--all":
			o.mode = "all"
		case "--outliers":
			o.mode = "outliers"
		case "--shard", "-s":
			if i+1 >= len(args) {
				return o, "", fmt.Errorf("--shard needs a shard label")
			}
			o.mode, o.shardName = "shard", args[i+1]
			i++
		case "--sample":
			if i+1 >= len(args) {
				return o, "", fmt.Errorf("--sample needs a count")
			}
			n, e := strconv.Atoi(args[i+1])
			if e != nil || n < 1 {
				return o, "", fmt.Errorf("--sample needs a positive count, got %q", args[i+1])
			}
			o.mode, o.sample = "sample", n
			i++
		default:
			// Keep the original text from the first non-option token onward.
			if o.genericPlan && o.analyze {
				return o, "", fmt.Errorf("--generic-plan cannot be combined with analyze")
			}
			query := strings.TrimSpace(strings.TrimSuffix(rawTail(raw, i), ";"))
			if strings.HasPrefix(a, "--") && !strings.ContainsAny(query, "\r\n") {
				return o, "", fmt.Errorf("unknown EXPLAIN option %q", args[i])
			}
			return o, query, singleStatement(query)
		}
		i++
	}
	return o, "", nil
}

func (r *REPL) explainTargets(o explainOpts) ([]cluster.Shard, error) {
	switch o.mode {
	case "first":
		return r.targets[:1], nil
	case "shard":
		for _, s := range r.targets {
			if strings.EqualFold(s.Label, o.shardName) {
				return []cluster.Shard{s}, nil
			}
		}
		return nil, fmt.Errorf("shard %q not found in the current selection", o.shardName)
	case "sample":
		n := o.sample
		if n > len(r.targets) {
			n = len(r.targets)
		}
		return r.targets[:n], nil
	case "auto":
		// Estimate on all shards by default, but sample one
		// for ANALYZE unless explicitly requested otherwise.
		if o.analyze {
			return r.targets[:1], nil
		}
		return r.targets, nil
	default: // all, outliers
		return r.targets, nil
	}
}

func (r *REPL) runExplain(shard cluster.Shard, explainSQL string, analyze bool) (string, error) {
	timeout := time.Duration(r.cfg.QueryTimeout)
	defer r.mgr.ScopedReadTimeout(r.stmtTimeout)()
	if analyze {
		if st, ok := pgDurationToGo(r.stmtTimeout); ok && st+2*time.Second > timeout {
			timeout = st + 2*time.Second
		}
	}
	ctx, stop := interruptible()
	defer stop()
	cctx, cancel := contextWithOptionalTimeout(ctx, timeout)
	defer cancel()
	res, err := r.mgr.Exec(cctx, shard, explainSQL, true)
	if err != nil {
		return "", err
	}
	if res == nil || len(res.Rows) == 0 || len(res.Rows[0]) == 0 {
		return "", fmt.Errorf("no plan returned")
	}
	return toJSON(res.Rows[0][0])
}

type shardPlan struct {
	label string
	root  *explain.Root
	json  string
	err   error
}

func (r *REPL) explainAcrossShards(shards []cluster.Shard, explainSQL string, o explainOpts) error {
	timeout := time.Duration(r.cfg.QueryTimeout)
	defer r.mgr.ScopedReadTimeout(r.stmtTimeout)()
	if o.analyze {
		if st, ok := pgDurationToGo(r.stmtTimeout); ok && st+2*time.Second > timeout {
			timeout = st + 2*time.Second
		}
	}
	r.output().Printf("%s across %d shards…\n", sevColor("plan"), len(shards))
	results := r.fanout(shards, explainSQL, true, timeout)

	var plans []shardPlan
	var failed []string
	var firstErr error
	for _, sr := range results {
		sp := shardPlan{label: sr.Shard.Label}
		switch {
		case sr.Err != nil:
			sp.err = sr.Err
		case sr.Result == nil || len(sr.Result.Rows) == 0 || len(sr.Result.Rows[0]) == 0:
			sp.err = fmt.Errorf("no plan returned")
		default:
			if js, e := toJSON(sr.Result.Rows[0][0]); e != nil {
				sp.err = e
			} else if root, e := explain.Parse(js); e != nil {
				sp.err = e
			} else {
				sp.root, sp.json = root, js
			}
		}
		if sp.err != nil {
			if firstErr == nil {
				firstErr = sp.err
			}
			failed = append(failed, sp.label)
		}
		plans = append(plans, sp)
	}

	// Group by plan structure, not costs or timings that vary across shards.
	type group struct {
		shape  string
		labels []string
		rep    shardPlan
	}
	idx := map[string]int{}
	var groups []group
	ok := 0
	for _, sp := range plans {
		if sp.root == nil {
			continue
		}
		ok++
		fp := explain.Fingerprint(sp.root)
		if gi, seen := idx[fp]; seen {
			groups[gi].labels = append(groups[gi].labels, sp.label)
		} else {
			idx[fp] = len(groups)
			groups = append(groups, group{shape: explain.Shape(sp.root), labels: []string{sp.label}, rep: sp})
		}
	}
	if ok == 0 {
		if len(plans) > 0 {
			return fmt.Errorf("no plans collected (%d shard(s) failed); %s: %w", len(failed), plans[0].label, plans[0].err)
		}
		return fmt.Errorf("no plans collected")
	}
	sort.SliceStable(groups, func(i, j int) bool { return len(groups[i].labels) > len(groups[j].labels) })

	majority := len(groups[0].labels)*2 > len(shards)
	if len(groups) == 1 && len(failed) == 0 {
		r.output().Printf("  consensus: all %d shards share one plan — %s\n", ok, groups[0].shape)
	} else {
		r.output().Printf("  %d distinct plan structures across %d shards:\n", len(groups), ok)
		for gi, g := range groups {
			tag := "majority"
			if !majority {
				tag = "variant"
			} else if gi > 0 {
				tag = "outlier"
			}
			r.output().Printf("   [%d/%d] %s  (%s)\n", len(g.labels), ok, g.shape, tag)
			if gi > 0 || !majority {
				r.output().Printf("         shards: %s   → \\s %s to inspect\n",
					strings.Join(trunc(g.labels, 10), ", "), g.labels[0])
			}
		}
	}
	if len(failed) > 0 {
		r.output().Printf("  %d shard(s) failed: %s\n", len(failed), strings.Join(trunc(failed, 10), ", "))
	}
	if o.analyze {
		r.reportTimeOutliers(plans)
	}

	rep, repTag := groups[0].rep, "majority"
	if !majority {
		repTag = "sample"
	} else if o.mode == "outliers" && len(groups) > 1 {
		rep = groups[len(groups)-1].rep
		repTag = "outlier " + rep.label
	}
	r.output().Printf("\ndetailed diagnosis (%s plan — %s):\n", repTag, rep.label)
	if err := r.renderExplain(rep.json, rep.label); err != nil {
		return err
	}
	return diagnosticFailure(len(shards), failed, firstErr)
}

func (r *REPL) reportTimeOutliers(plans []shardPlan) {
	type tm struct {
		label string
		ms    float64
	}
	var ts []tm
	for _, sp := range plans {
		if sp.root != nil {
			ts = append(ts, tm{sp.label, sp.root.ExecMS()})
		}
	}
	if len(ts) < 2 {
		return
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].ms < ts[j].ms })
	n := len(ts)
	var median float64
	if n%2 == 1 {
		median = ts[n/2].ms
	} else {
		median = (ts[n/2-1].ms + ts[n/2].ms) / 2
	}
	r.output().Printf("  execution time: median %.0fms, range %.0f–%.0fms\n", median, ts[0].ms, ts[len(ts)-1].ms)
	// With only two samples, the median can hide a large gap.
	// Use the faster shard as the baseline instead.
	baseline := median
	if n == 2 {
		baseline = ts[0].ms
	}
	if baseline <= 0 {
		return
	}
	var slow []string
	for _, x := range ts {
		if x.ms > 3*baseline {
			slow = append(slow, fmt.Sprintf("%s %.0fms (%.1f×)", x.label, x.ms, x.ms/baseline))
		}
	}
	if len(slow) > 0 {
		r.output().Printf("  %s slow outliers (>3× median): %s\n", sevTag(explain.Warning), strings.Join(slow, ", "))
	}
}

func trunc(s []string, n int) []string {
	if len(s) > n {
		return append(s[:n:n], "…")
	}
	return s
}

func (r *REPL) confirmYes(prompt string) bool {
	a := strings.ToLower(strings.TrimSpace(r.readLine(prompt)))
	return a == "y" || a == "yes"
}

func (r *REPL) explainDiff(beforePath, afterPath string) error {
	bData, err := os.ReadFile(beforePath)
	if err != nil {
		return err
	}
	aData, err := os.ReadFile(afterPath)
	if err != nil {
		return err
	}
	before, err := explain.Parse(string(bData))
	if err != nil {
		return fmt.Errorf("before: %w", err)
	}
	after, err := explain.Parse(string(aData))
	if err != nil {
		return fmt.Errorf("after: %w", err)
	}
	r.renderPlanDiff(before, after)
	return nil
}

func (r *REPL) renderPlanDiff(before, after *explain.Root) {
	c := explain.Compare(before, after)

	r.output().Println(sevColor("Plan comparison"))
	if c.Before.Analyzed && c.After.Analyzed {
		r.output().Printf("  execution: %.1f ms → %.1f ms   %s\n",
			c.Before.ExecutionTime, c.After.ExecutionTime, pctChange(c.Before.ExecutionTime, c.After.ExecutionTime))
		r.output().Printf("  rows out:  %s → %s\n", humanRows(c.Before.RowsReturned), humanRows(c.After.RowsReturned))
		if c.Before.DiskReadMB >= 1 || c.After.DiskReadMB >= 1 {
			r.output().Printf("  disk read: %s → %s   %s\n",
				humanMB(c.Before.DiskReadMB), humanMB(c.After.DiskReadMB), pctChange(c.Before.DiskReadMB, c.After.DiskReadMB))
		}
		if c.Before.TempMB >= 1 || c.After.TempMB >= 1 {
			r.output().Printf("  temp files: %s → %s\n", humanMB(c.Before.TempMB), humanMB(c.After.TempMB))
		}
	} else {
		r.output().Println("  (estimate-only plans; compare with EXPLAIN ANALYZE for time/IO)")
	}

	if len(c.AccessChanges) > 0 {
		r.output().Println("  access path changes:")
		for _, ch := range c.AccessChanges {
			r.output().Printf("    %s\n", ch)
		}
	}
	if len(c.Resolved) > 0 {
		r.output().Printf("  %s (%d):\n", sevTag(explain.Info)+" resolved", len(c.Resolved))
		for _, t := range c.Resolved {
			r.output().Printf("    %s %s\n", arrow(), t)
		}
	}
	if len(c.Introduced) > 0 {
		r.output().Printf("  %s (%d):\n", sevTag(explain.Warning)+" introduced", len(c.Introduced))
		for _, t := range c.Introduced {
			r.output().Printf("    %s %s\n", arrow(), t)
		}
	}
	if len(c.Resolved) == 0 && len(c.Introduced) == 0 && len(c.AccessChanges) == 0 {
		r.output().Println("  no structural or issue differences detected.")
	}
}

// Baseline names must not let callers escape the plans directory.
var baselineNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func validBaselineName(name string) error {
	if !baselineNameRe.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("invalid baseline name %q (use letters, digits, '_', '-', '.'; no path separators)", name)
	}
	return nil
}

func plansDir() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	d := filepath.Join(base, "terox", "plans")
	return d, os.MkdirAll(d, 0o755)
}

// Record where and how the baseline was captured so
// comparisons can warn about mismatched environments.
type planEnvelope struct {
	Service       string `json:"service"`
	Storage       string `json:"storage"`
	Target        string `json:"target"`
	Host          string `json:"host"`
	DB            string `json:"db"`
	Port          int    `json:"port"`
	ServerVersion int    `json:"server_version_num"`
	Analyze       bool   `json:"analyze"`
	SavedAt       string `json:"saved_at"`
}

func (r *REPL) explainSave(name string, queryArgs []string, rawQuery string) error {
	if err := validBaselineName(name); err != nil {
		return err
	}
	opts, query, err := parseExplainArgs(queryArgs, rawQuery)
	if err != nil {
		return err
	}
	if query == "" {
		return fmt.Errorf("usage: \\explain save <name> [analyze] <query>")
	}
	if opts.analyze && execution.IsWrite(query) {
		return fmt.Errorf("EXPLAIN ANALYZE would execute a writing query")
	}
	if opts.mode == "auto" {
		opts.mode = "first"
	}
	shards, err := r.explainTargets(opts)
	if err != nil {
		return err
	}
	if len(shards) != 1 {
		return fmt.Errorf("saving a baseline requires one shard; use --first or --shard")
	}
	target := shards[0]
	if opts.analyze {
		if d := execution.Classify(query); d.Level == execution.RiskVolatileSideEffect && len(d.Reasons) > 0 {
			r.output().Println(ui.Danger.Render("⚠ EXPLAIN ANALYZE executes the query: " + d.Reasons[0] + "; the read-only ROLLBACK cannot undo external side effects"))
		}
	}
	ver := r.serverVersion()
	if err := opts.validateVersion(ver); err != nil {
		return err
	}
	planJSON, err := r.runExplain(target, explainSQLFor(opts, ver, query), opts.analyze)
	if err != nil {
		return err
	}
	env := planEnvelope{Service: r.service, Storage: r.storage, Target: target.Label, Host: target.Host, DB: target.DB, Port: target.Port, ServerVersion: ver, SavedAt: r.now()}
	if err := saveBaseline(name, query, planJSON, env, true); err != nil {
		return err
	}
	kind := "estimated"
	if opts.analyze {
		kind = "analyzed"
	}
	r.output().Printf("saved %s baseline %q (on %s/%s/%s)\n", kind, name, r.service, r.storage, target.Label)
	return nil
}

func (r *REPL) baselineEnvelopeWarn(env planEnvelope) {
	cur := r.targets[0]
	if env.Target != "" && (env.Service != r.service || env.Storage != r.storage || env.Target != cur.Label) {
		r.output().Println(ui.Dim.Render(fmt.Sprintf(
			"⚠ baseline was saved on %s/%s(%s) but you are comparing on %s/%s(%s) — differences may be environmental",
			env.Service, env.Storage, env.Target, r.service, r.storage, cur.Label)))
	}
	if env.ServerVersion != 0 && r.serverVersion() != 0 && env.ServerVersion != r.serverVersion() {
		r.output().Println(ui.Dim.Render(fmt.Sprintf(
			"⚠ baseline PostgreSQL server_version_num %d differs from current %d", env.ServerVersion, r.serverVersion())))
	}
}

func (r *REPL) explainCompare(name string) error {
	saved, err := loadBaseline(name)
	if err != nil {
		return err
	}
	r.baselineEnvelopeWarn(saved.env)
	before, query := saved.root, saved.query

	// Collect runtime measurements again for a like-for-like comparison.
	analyze := before.Plan.ActualTotalTime != nil
	if analyze && execution.IsWrite(query) {
		return fmt.Errorf("baseline %q is not a plain read; refusing EXPLAIN ANALYZE (the saved .sql would execute a write)", name)
	}
	if analyze {
		r.output().Printf("re-running baseline %q with EXPLAIN ANALYZE on %s (executes the query).\n", name, r.targets[0].Label)
		if !r.confirmYes("proceed? [y/N] ") {
			r.output().Println("cancelled")
			return nil
		}
	}
	afterJSON, err := r.runExplain(r.targets[0], explainSQLFor(explainOpts{analyze: analyze}, r.serverVersion(), query), analyze)
	if err != nil {
		return err
	}
	after, err := explain.Parse(afterJSON)
	if err != nil {
		return err
	}
	r.renderPlanDiff(before, after)
	return nil
}

// Omit version-specific options when server discovery fails. One unsupported option would
// invalidate the entire EXPLAIN.
func explainSQLFor(o explainOpts, serverVer int, query string) string {
	var opts []string
	if o.analyze {
		opts = append(opts, "ANALYZE", "BUFFERS")
		if serverVer >= 130000 {
			opts = append(opts, "WAL") // WAL statistics require PostgreSQL 13.
		}
		if o.serialize && serverVer >= 170000 {
			opts = append(opts, "SERIALIZE TEXT") // Output serialization metrics require PostgreSQL 17.
		}
	}
	if o.memory && serverVer >= 170000 {
		opts = append(opts, "MEMORY") // Planner memory metrics require PostgreSQL 17.
	}
	if o.genericPlan && !o.analyze && serverVer >= 160000 {
		// GENERIC_PLAN estimates a parameterized query without binding values.
		opts = append(opts, "GENERIC_PLAN")
	}
	opts = append(opts, "VERBOSE")
	if serverVer >= 120000 {
		opts = append(opts, "SETTINGS") // Nondefault planner settings require PostgreSQL 12.
	}
	opts = append(opts, "FORMAT JSON")
	return "EXPLAIN (" + strings.Join(opts, ", ") + ") " + query
}

func pctChange(before, after float64) string {
	if before == 0 {
		if after == 0 {
			return ""
		}
		return "(new)"
	}
	d := (after - before) / before * 100
	return fmt.Sprintf("%+.1f%%", d)
}

func (r *REPL) renderExplain(planJSON, label string) error {
	root, err := explain.Parse(planJSON)
	if err != nil {
		return err
	}
	a := explain.AnalyzeVersion(root, r.serverVersion())

	where := ""
	if label != "" {
		where = " [" + label + "]"
	}
	r.output().Printf("%s%s\n", sevColor("EXPLAIN summary"), where)
	if a.Analyzed {
		r.output().Printf("  planning: %.1f ms   execution: %.1f ms\n", a.PlanningTime, a.ExecutionTime)
		r.output().Printf("  rows: processed %s → returned %s\n", humanRows(a.RowsProcessed), humanRows(a.RowsReturned))
		if a.DiskReadMB >= 1 {
			r.output().Printf("  disk read: %s\n", humanMB(a.DiskReadMB))
		}
		if a.TempMB >= 1 {
			r.output().Printf("  temp files: %s\n", humanMB(a.TempMB))
		}
	} else {
		r.output().Printf("  estimated plan (not executed); planning: %.1f ms\n", a.PlanningTime)
		r.output().Println("  evidence: estimate only — actual rows, time, buffers and spills are unavailable")
	}
	if a.MainProblem != "" {
		label := "hotspot (est. self time)"
		if !a.Analyzed {
			label = "highest estimated self cost"
		}
		r.output().Printf("  %s: %s\n", label, a.MainProblem)
	}
	if a.Analyzed {
		r.output().Printf("  risk: %s\n", colorRisk(a.Risk))
		if mis := explain.TopMisestimates(root, 3); len(mis) > 0 {
			r.output().Println("  worst cardinality estimates (plan vs actual):")
			for _, m := range mis {
				rel := ""
				if m.Relation != "" {
					rel = " on " + m.Relation
				}
				r.output().Printf("     %s%s: est %s vs actual %s (%.0f× off)\n",
					m.Node, rel, humanRows(m.Estimated), humanRows(m.Actual), m.Ratio)
			}
		}
	} else {
		r.output().Println("  risk: unknown (estimate only — run \\explain analyze for a measured diagnosis)")
	}

	if len(a.NotEvaluated) > 0 {
		r.output().Printf("  %d rule(s) not evaluated (insufficient data):\n", len(a.NotEvaluated))
		for _, ne := range a.NotEvaluated {
			r.output().Printf("     %s\n", ne)
		}
	}

	if len(a.Findings) == 0 {
		if a.Analyzed {
			r.output().Println("\nno notable issues detected.")
		} else {
			r.output().Println("\nno estimate-level issues — this is NOT a health check; run \\explain analyze for actual metrics.")
		}
		return nil
	}
	r.output().Printf("\n%d finding(s), by severity:\n", len(a.Findings))
	order := []string{explain.Critical, explain.Warning, explain.Info}
	for _, sev := range order {
		for _, fd := range a.Findings {
			if fd.Severity != sev {
				continue
			}
			r.renderFinding(fd)
		}
	}
	return nil
}

func (r *REPL) renderFinding(fd explain.Finding) {
	conf := ""
	if fd.Confidence > 0 {
		conf = fmt.Sprintf("  %s", ui.Dim.Render(fmt.Sprintf("[%s confidence %.0f%%, %s impact]", confWord(fd.Confidence), 100*fd.Confidence, fd.Impact)))
	}
	r.output().Printf("\n  %s %s%s\n", sevTag(fd.Severity), fd.Title, conf)
	if fd.Node != "" {
		r.output().Printf("     %s %s\n", ui.Dim.Render("node:"), fd.Node)
	}
	for _, ev := range fd.Evidence {
		r.output().Printf("     %s %s\n", ui.Dim.Render("evidence:"), ev)
	}
	if fd.Hypothesis != "" {
		r.output().Printf("     %s %s\n", ui.Dim.Render("hypothesis:"), fd.Hypothesis)
	}
	for _, ch := range fd.Checks {
		r.output().Printf("     %s %s\n", ui.Dim.Render("check:"), ch)
	}
	for i, ac := range fd.Actions {
		if i == 0 {
			r.output().Printf("     %s possible action (verify before applying):\n", arrow())
		}
		for _, line := range strings.Split(ac, "\n") {
			r.output().Printf("       %s\n", line)
		}
	}
}

func confWord(c float64) string {
	switch {
	case c >= 0.8:
		return "high"
	case c >= 0.55:
		return "medium"
	default:
		return "low"
	}
}

func sevColor(s string) string {
	if ui.Enabled {
		return text.FgHiGreen.Sprint(s)
	}
	return s
}

func sevTag(sev string) string {
	if !ui.Enabled {
		return "[" + sev + "]"
	}
	switch sev {
	case explain.Critical:
		return text.FgRed.Sprint("[CRITICAL]")
	case explain.Warning:
		return text.FgYellow.Sprint("[WARNING]")
	default:
		return text.FgCyan.Sprint("[INFO]")
	}
}

func colorRisk(risk string) string {
	if !ui.Enabled {
		return risk
	}
	switch risk {
	case "high":
		return text.FgRed.Sprint(risk)
	case "medium":
		return text.FgYellow.Sprint(risk)
	default:
		return text.FgGreen.Sprint(risk)
	}
}

func humanRows(n float64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1fB", n/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1fM", n/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1fk", n/1e3)
	default:
		return fmt.Sprintf("%.0f", n)
	}
}

func humanMB(mb float64) string {
	if mb >= 1024 {
		return fmt.Sprintf("%.1f GB", mb/1024)
	}
	return fmt.Sprintf("%.0f MB", mb)
}

func colorStatus(s string) string {
	if !ui.Enabled {
		return s
	}
	switch s {
	case "CRITICAL":
		return text.FgRed.Sprint(s)
	case "DEGRADED":
		return text.FgYellow.Sprint(s)
	default:
		return text.FgGreen.Sprint(s)
	}
}

func arrow() string {
	if ui.Enabled {
		return text.FgGreen.Sprint("→")
	}
	return "→"
}
