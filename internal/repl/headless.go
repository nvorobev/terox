package repl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/execution"
	"terox/internal/explain"
	"terox/internal/export"
	"terox/internal/migration"
	"terox/internal/render"
	"terox/internal/store"
	targetpkg "terox/internal/target"
)

// MigrateOptions configures an offline rollout preview.
type MigrateOptions struct {
	Canary bool
	Batch  int
	Resume bool
	Force  bool
}

// MigratePreview validates the file and prints the SQL and rollout stages without connecting to
// a database. Applying a migration requires explicit interactive authorization.
func MigratePreview(cfg *config.Config, target, path string, opts MigrateOptions, out io.Writer) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return MigratePreviewSQL(cfg, target, filepath.Base(path), string(data), opts, out)
}

// MigratePreviewSQL previews the supplied snapshot, without writing SQL to disk.
func MigratePreviewSQL(cfg *config.Config, target, name, content string, opts MigrateOptions, out io.Writer) (err error) {
	w := render.Track(out)
	defer w.Finish(&err)
	if opts.Batch < 0 {
		return fmt.Errorf("batch must be non-negative")
	}
	parts := strings.SplitN(target, "/", 3)
	if len(parts) < 2 {
		return fmt.Errorf("target must be service/storage[/selector], got %q", target)
	}
	svc, ok := cfg.Services[parts[0]]
	if !ok || svc == nil {
		return fmt.Errorf("unknown service %q", parts[0])
	}
	st, ok := svc.Storages[parts[1]]
	if !ok || st == nil {
		return fmt.Errorf("unknown or empty storage %q in service %q", parts[1], parts[0])
	}
	targets, err := targetpkg.Resolve(cfg, target)
	if err != nil {
		return err
	}
	plan, err := migration.PlanBody(content, st.Prod && cfg.MigrationTimeout <= 0)
	if err != nil {
		return err
	}
	applied, err := store.LoadApplied()
	if err != nil {
		return fmt.Errorf("load migration ledger: %w", err)
	}
	ctx := parts[0] + "/" + parts[1]
	if err = applied.CheckTargets(ctx, name, targets); err != nil {
		if opts.Resume || !opts.Force {
			return err
		}
		w.Printf("-- WARNING: explicit reapply: %v --\n", err)
	}
	if err := applied.CheckRevision(ctx, name, migration.Checksum(content), opts.Resume, opts.Force); err != nil {
		return err
	}
	if plan.NonTransactional {
		w.Println("-- non-transactional: each statement runs as its own exec --")
		for i, s := range plan.Statements {
			w.Printf("-- [%d/%d] --\n%s;\n", i+1, len(plan.Statements), s)
		}
	} else {
		built, err := migration.BuildTransactional(content, st.MigrationRole, cfg.StatementTimeout, cfg.LockTimeout)
		if err != nil {
			return fmt.Errorf("refused: %v", err)
		}
		w.Println("-- exact exec terox would send to each shard --")
		w.Print(built)
		if !strings.HasSuffix(built, "\n") {
			w.Println()
		}
	}

	// Resume decisions come from the local ledger, not the database.
	labels := make([]string, len(targets))
	for i, s := range targets {
		labels[i] = s.Label
	}
	appliedSet := migration.AppliedSetFromShards(applied.TargetShards(ctx, name, targets))
	if prev, ok := applied.Checksum(ctx, name); ok && prev != migration.Checksum(content) {
		w.Printf("-- WARNING: checksum drift — %s was applied before with different content --\n", name)
	}
	pl := migration.PlanRollout(labels, appliedSet, opts.Resume, opts.Canary, opts.Batch)
	w.Printf("rollout plan: %d pending, %d skipped, %d stage(s)\n", len(pl.Pending), len(pl.Skipped), len(pl.Stages))
	for i, stage := range pl.Stages {
		kind := "batch"
		if i == 0 && opts.Canary {
			kind = "canary"
		}
		w.Printf("  stage %d (%s): %s\n", i+1, kind, strings.Join(stage, ", "))
	}
	w.Println("-- dry-run preview (offline, no DB). Apply interactively with \\migrate --allowed. --")
	return nil
}

// QueryOptions controls output and cross-shard processing for a noninteractive query.
type QueryOptions struct {
	Format  string
	OrderBy string // Global sort key: column[:asc|:desc].
	Mode    string // union(default)|aggregate|first-success|per-shard
}

// Query executes read-only SQL for scripts and CI.
// It can write usable rows before returning a PartialError.
func Query(cfg *config.Config, target, sql string, opts QueryOptions, out io.Writer) (err error) {
	w := render.Track(out)
	out = w
	defer w.Finish(&err)
	sql = strings.TrimSuffix(strings.TrimSpace(sql), ";")
	if sql == "" {
		return fmt.Errorf("no query given")
	}
	if err := singleStatement(sql); err != nil {
		return err
	}
	sortCol, sortDesc := parseOrderBy(opts.OrderBy)
	// Reject unknown formats rather than giving a script unexpected output.
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	switch format {
	case "", "table", "json", "csv", "envelope":
	default:
		return fmt.Errorf("unknown --format %q (want table, json, csv, or envelope)", format)
	}
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	switch mode {
	case "", "union", "union-by-name":
		mode = "union"
	case "strict", "merge-sort", "quorum", "aggregate", "first-success", "per-shard":
	default:
		return fmt.Errorf("unknown --mode %q (want union, union-by-name, strict, merge-sort, quorum, aggregate, first-success, or per-shard)", mode)
	}
	if opts.OrderBy != "" && (sortCol == "" || mode == "per-shard") {
		return fmt.Errorf("--order-by needs a column and a merged result (not per-shard)")
	}
	if mode == "per-shard" && format == "csv" {
		return fmt.Errorf("--mode per-shard does not support --format csv (use the default union mode, which has a shard column)")
	}
	if mode == "merge-sort" && sortCol == "" {
		return fmt.Errorf("--mode merge-sort requires --order-by <col[:asc|:desc]> (the global sort key)")
	}
	// Structured output already includes shard errors.
	diagnostics := render.Track(os.Stderr)
	quiet := format == "envelope" || mode == "per-shard"
	if execution.IsWrite(sql) {
		return fmt.Errorf("non-interactive query is read-only; writes are not allowed here")
	}
	// Quorum compares rows by position.
	// Without an outer ORDER BY, identical data can appear to disagree.
	if mode == "quorum" && !quiet && execution.LacksTopLevelOrderBy(sql) {
		diagnostics.Println("quorum: SELECT has no top-level ORDER BY — row order is not guaranteed across shards; add a stable ORDER BY or identical data may look divergent")
	}
	targets, err := targetpkg.Resolve(cfg, target)
	if err != nil {
		return err
	}
	mgr := db.NewManager()
	defer mgr.Close()
	mgr.SetReadTimeout(cfg.StatementTimeout)

	timeout := time.Duration(cfg.QueryTimeout)
	// Bound memory per shard and report truncation as an incomplete result.
	const headlessRowCap = 100000
	results := mgr.FanoutProgress(context.Background(), targets, sql, true, cfg.Concurrency(len(targets)), timeout, headlessRowCap, nil)
	// Preserve all outcomes for envelope metadata before
	// reducing the result to one representative.
	allResults := results
	var quorum *export.QuorumSummary

	// First-success deliberately succeeds despite other failures,
	// but callers still need the diagnostics.
	if mode == "first-success" {
		fr := firstSuccessResult(results)
		if fr == nil {
			return fmt.Errorf("--mode first-success: no shard returned a result")
		}
		failedCount := 0
		for _, sr := range results {
			if sr.Err != nil {
				failedCount++
			}
		}
		if failedCount > 0 {
			diagnostics.Printf("first-success: %d of %d shard(s) failed (exit 0 by design)\n", failedCount, len(results))
		}
		results = []db.ShardResult{*fr}
	}

	if mode == "quorum" {
		total := len(results)
		rep, agree, okCount := quorumAgreement(results)
		if rep == nil {
			return fmt.Errorf("--mode quorum: no shard returned a result")
		}
		if agree*2 <= total {
			return fmt.Errorf("--mode quorum: no majority — only %d of %d shard(s) agree on the result (%d responded)", agree, total, okCount)
		}
		if agree < total && !quiet {
			diagnostics.Printf("quorum: %d of %d shard(s) agree (%d responded, %d diverged, %d failed)\n", agree, total, okCount, okCount-agree, total-okCount)
		}
		if format == "envelope" {
			quorum = &export.QuorumSummary{Agree: agree, Responding: okCount, Diverged: []string{}}
			for _, sr := range results {
				if sr.Err == nil && sr.Result != nil && !sr.Result.Truncated && !sameResult(rep.Result, sr.Result) {
					quorum.Diverged = append(quorum.Diverged, sr.Shard.LabelDB())
				}
			}
		}
		results = []db.ShardResult{*rep}
	}

	failed, truncated := 0, 0
	for _, sr := range results {
		if sr.Err != nil {
			failed++
			if !quiet {
				diagnostics.Printf("shard %s: %v\n", sr.Shard.Label, sr.Err)
			}
			continue
		}
		if sr.Result != nil && sr.Result.Truncated {
			truncated++
			if !quiet {
				diagnostics.Printf("shard %s: result capped at %d rows\n", sr.Shard.Label, headlessRowCap)
			}
		}
	}

	if mode == "per-shard" {
		if err := writePerShard(out, format, target, results); err != nil {
			return err
		}
	} else {
		// Strict mode checks both column names and types before merging.
		if mode == "strict" {
			if msg := columnNameDrift(results); msg != "" {
				return fmt.Errorf("--mode strict: %s", msg)
			}
			if d := render.DetectTypeDrift(results); len(d) > 0 {
				return fmt.Errorf("--mode strict: type drift across shards: %s", strings.Join(d, "; "))
			}
		}
		cols, rows := render.Merge(results)
		var missing []string
		if mode == "aggregate" {
			if drift := render.DetectTypeDrift(results); len(drift) > 0 {
				return fmt.Errorf("--mode aggregate: type drift across shards: %s", strings.Join(drift, "; "))
			}
			missing = render.MissingColumns(results)
			if !quiet {
				for _, msg := range missing {
					diagnostics.Println("aggregate:", msg)
				}
			}
			cols, rows = render.AggregateTyped(cols, rows, render.MergedSchema(results, cols))
		}
		if sortCol != "" {
			if err := render.SortMerged(cols, rows, sortCol, sortDesc); err != nil {
				return err
			}
		}
		switch format {
		case "json":
			if err := export.WriteJSON(out, cols, rows); err != nil {
				return err
			}
		case "csv":
			if err := export.WriteCSV(out, cols, rows); err != nil {
				return err
			}
		case "envelope":
			env := buildEnvelope(target, results, allResults, cols, rows)
			env.Quorum = quorum
			if quorum != nil && len(quorum.Diverged) > 0 {
				env.Warnings = append(env.Warnings, fmt.Sprintf("quorum: %d of %d agree; divergent shards: %s", quorum.Agree, len(allResults), strings.Join(quorum.Diverged, ", ")))
			}
			if mode == "aggregate" {
				schema := render.AggregateSchema(render.MergedSchema(results, cols))
				env.Schema = columnsToJSON(schema)
				env.SchemaCheck = render.SchemaCheckStatus(schema)
				env.Warnings = append(env.Warnings, missing...)
			}
			if err := export.WriteEnvelope(out, env); err != nil {
				return err
			}
		default:
			// Render the transformed rows, not the original per-shard responses.
			if sortCol != "" || mode == "aggregate" {
				render.AnyTable(out, cols, rows, "")
			} else if len(results) == 1 {
				render.Single(out, results[0].Result, 0, false)
			} else {
				render.Multi(out, results, 0)
			}
		}
	}
	if failed > 0 || truncated > 0 {
		pe := &PartialError{Failed: failed, Truncated: truncated, Total: len(results), RowCap: headlessRowCap}
		// Reserve the partial exit status for usable but incomplete results.
		if failed == len(results) {
			return fmt.Errorf("all %d shard(s) failed — result is empty", len(results))
		}
		return pe
	}
	return nil
}

// PartialError signals a shard failure or truncation with some usable output.
// The CLI maps it to exit code 2.
type PartialError struct {
	Failed    int
	Truncated int
	Total     int
	RowCap    int
}

func (e *PartialError) Error() string {
	switch {
	case e.Failed > 0 && e.Truncated > 0:
		return fmt.Sprintf("%d of %d shard(s) failed and %d hit the %d-row cap — result is incomplete", e.Failed, e.Total, e.Truncated, e.RowCap)
	case e.Failed > 0:
		return fmt.Sprintf("%d of %d shard(s) failed — result is incomplete", e.Failed, e.Total)
	default:
		return fmt.Sprintf("%d of %d shard(s) hit the %d-row cap — result is incomplete (narrow the query)", e.Truncated, e.Total, e.RowCap)
	}
}

func columnNameDrift(results []db.ShardResult) string {
	var ref []string
	var refLabel string
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil || !sr.Result.IsSelect {
			continue
		}
		if ref == nil {
			ref = sr.Result.Columns
			refLabel = sr.Shard.LabelDB()
			continue
		}
		if !equalStrings(ref, sr.Result.Columns) {
			return fmt.Sprintf("column names differ across shards: %s has %v, %s has %v",
				refLabel, ref, sr.Shard.LabelDB(), sr.Result.Columns)
		}
	}
	return ""
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Compare complete ordered results rather than just row counts.
func quorumAgreement(results []db.ShardResult) (rep *db.ShardResult, agree, responding int) {
	// The fingerprint is only a bucket index. Confirm equality on the typed
	// values so even a collision cannot establish quorum.
	type group struct {
		first *db.ShardResult
		count int
	}
	groups := map[[sha256.Size]byte][]*group{}
	for i := range results {
		sr := &results[i]
		v := sr.Result
		if sr.Err != nil || v == nil || v.Truncated {
			continue
		}
		responding++
		h := sha256.New()
		_, _ = fmt.Fprintln(h, v.Columns)
		for _, row := range v.Rows {
			for _, v := range row {
				_, _ = fmt.Fprint(h, quorumValue(v), " ")
			}
			_, _ = fmt.Fprintln(h)
		}
		var key [sha256.Size]byte
		h.Sum(key[:0])
		var match *group
		for _, g := range groups[key] {
			u := g.first.Result
			if sameResult(u, v) {
				match = g
				break
			}
		}
		if match == nil {
			match = &group{first: sr}
			groups[key] = append(groups[key], match)
		}
		match.count++
		if match.count > agree {
			rep = match.first
			agree = match.count
		}
	}
	return
}

// Normalize the same way for hashing and equality. Typmods are checked
// separately, so a change to the declared scale still counts as schema drift.
func quorumValue(v any) any {
	switch n := v.(type) {
	case time.Time:
		return n.UTC()
	case pgtype.Numeric:
		return render.FormatValue(n)
	case float64:
		if n == 0 {
			return float64(0)
		}
		if math.IsNaN(n) {
			return nanValue(64)
		}
	case float32:
		if n == 0 {
			return float32(0)
		}
		if math.IsNaN(float64(n)) {
			return nanValue(32)
		}
	}
	return v
}

type nanValue int

func sameResult(a, b *db.Result) bool {
	if a == b {
		return true
	}
	return slices.Equal(a.Columns, b.Columns) && sameColumnTypes(a.Cols, b.Cols) && slices.EqualFunc(a.Rows, b.Rows, func(x, y []any) bool {
		return slices.EqualFunc(x, y, func(left, right any) bool {
			return reflect.DeepEqual(quorumValue(left), quorumValue(right))
		})
	})
}

// Source relation OIDs and physical attribute numbers can differ across
// databases even when the query returned identical columns and values.
func sameColumnTypes(a, b []db.Column) bool {
	if len(a) != len(b) {
		return false
	}
	for i, x := range a {
		y := b[i]
		if x.DataTypeOID != y.DataTypeOID || x.TypeModifier != y.TypeModifier || x.TypeName != y.TypeName {
			return false
		}
	}
	return true
}

// Prefer a complete response. Keep the first capped one only as a fallback
// so a run without a complete answer still reports partial data (exit 2).
func firstSuccessResult(results []db.ShardResult) *db.ShardResult {
	var capped *db.ShardResult
	for i := range results {
		sr := &results[i]
		if sr.Err != nil || sr.Result == nil {
			continue
		}
		if !sr.Result.Truncated {
			return sr
		}
		if capped == nil {
			capped = sr
		}
	}
	return capped
}

func buildPerShard(target string, results []db.ShardResult) export.PerShardEnvelope {
	env := export.PerShardEnvelope{SchemaVersion: 1, Target: target, Mode: "per-shard"}
	env.Shards.Total = len(results)
	for _, sr := range results {
		sj := export.ShardResultJSON{Shard: sr.Shard.LabelDB()}
		if sr.Err != nil {
			env.Shards.Failed++
			info := db.ClassifyError(sr.Err)
			sj.Error = &export.ShardError{Shard: sr.Shard.LabelDB(), SQLState: info.SQLState, Severity: info.Severity, Message: info.Message, Kind: info.Kind}
		} else {
			env.Shards.OK++
			if sr.Result != nil {
				sj.Columns = sr.Result.Columns
				sj.Rows = export.RowValues(sr.Result.Rows)
				sj.ServerVersion = sr.Result.ServerVersion
				sj.BackendPID = sr.Result.BackendPID
				sj.DurationMS = sr.Result.Duration.Milliseconds()
				if sr.Result.Truncated {
					sj.Truncated = true
					env.Shards.Truncated++
				}
			}
		}
		env.Results = append(env.Results, sj)
	}
	return env
}

func writePerShard(out io.Writer, format, target string, results []db.ShardResult) error {
	w := render.Track(out)
	switch format {
	case "json", "envelope":
		return export.WritePerShardEnvelope(out, buildPerShard(target, results))
	default:
		for _, sr := range results {
			status := "ok"
			if sr.Err != nil {
				status = "FAIL"
			}
			w.Printf("== shard %s (%s) ==\n", sr.Shard.LabelDB(), status)
			if sr.Err != nil {
				info := db.ClassifyError(sr.Err)
				if info.SQLState != "" {
					w.Printf("  [%s] %s\n", info.SQLState, info.Message)
				} else {
					w.Printf("  %s\n", info.Message)
				}
				continue
			}
			render.Single(w, sr.Result, 0, false)
		}
		return w.Err()
	}
}

func parseOrderBy(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if i := strings.LastIndexByte(s, ':'); i >= 0 {
		switch strings.ToLower(strings.TrimSpace(s[i+1:])) {
		case "desc":
			return strings.TrimSpace(s[:i]), true
		case "asc":
			return strings.TrimSpace(s[:i]), false
		}
	}
	return s, false
}

func buildEnvelope(target string, dataResults, metaResults []db.ShardResult, cols []string, rows [][]any) export.Envelope {
	schema := render.MergedSchema(dataResults, cols)
	env := export.Envelope{
		SchemaVersion: 1,
		Target:        target,
		Columns:       cols,
		Rows:          export.RowValues(rows),
		Warnings:      render.DetectTypeDrift(dataResults),
		Schema:        columnsToJSON(schema),
		SchemaCheck:   render.SchemaCheckStatus(schema),
		ShardMeta:     shardMetaOf(metaResults),
	}
	env.RowCount = len(env.Rows)
	env.Shards.Total = len(metaResults)
	for _, sr := range metaResults {
		if sr.Err != nil {
			env.Shards.Failed++
			info := db.ClassifyError(sr.Err)
			env.Errors = append(env.Errors, export.ShardError{
				Shard:    sr.Shard.LabelDB(),
				SQLState: info.SQLState,
				Severity: info.Severity,
				Message:  info.Message,
				Kind:     info.Kind,
			})
			continue
		}
		env.Shards.OK++
		if sr.Result != nil && sr.Result.Truncated {
			env.Shards.Truncated++
			env.Truncated = true
		}
	}
	return env
}

func shardMetaOf(results []db.ShardResult) []export.ShardMetaJSON {
	out := make([]export.ShardMetaJSON, 0, len(results))
	for _, sr := range results {
		m := export.ShardMetaJSON{Shard: sr.Shard.LabelDB()}
		if sr.Err != nil {
			info := db.ClassifyError(sr.Err)
			m.SQLState = info.SQLState
		} else if sr.Result != nil {
			m.OK = true
			m.ServerVersion = sr.Result.ServerVersion
			m.BackendPID = sr.Result.BackendPID
			m.DurationMS = sr.Result.Duration.Milliseconds()
		}
		out = append(out, m)
	}
	return out
}

func columnsToJSON(schema []db.Column) []export.ColumnJSON {
	out := make([]export.ColumnJSON, len(schema))
	for i, c := range schema {
		out[i] = export.ColumnJSON{
			Name:       c.Name,
			TypeOID:    c.DataTypeOID,
			TypeName:   c.TypeName,
			Typmod:     c.TypeModifier,
			Occurrence: c.Occurrence,
			Synthetic:  c.Synthetic,
		}
	}
	return out
}

// Plan writes JSON plan analysis for the first selected shard.
// ANALYZE executes the query in read-only mode.
func Plan(cfg *config.Config, target, sql string, analyze bool, out io.Writer) error {
	sql = strings.TrimSuffix(strings.TrimSpace(sql), ";")
	if sql == "" {
		return fmt.Errorf("no query given")
	}
	if err := singleStatement(sql); err != nil {
		return err
	}
	if analyze && execution.IsWrite(sql) {
		return fmt.Errorf("EXPLAIN ANALYZE would execute a writing query")
	}
	targets, err := targetpkg.Resolve(cfg, target)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("no shards selected")
	}
	mgr := db.NewManager()
	defer mgr.Close()
	mgr.SetReadTimeout(cfg.StatementTimeout)

	ctx, cancel := contextWithOptionalTimeout(context.Background(), time.Duration(cfg.QueryTimeout))
	defer cancel()
	// EXPLAIN options depend on the server version.
	ver := 0
	if vr, e := mgr.Exec(ctx, targets[0], `SELECT current_setting('server_version_num')::int`, true); e == nil && vr != nil && len(vr.Rows) > 0 && len(vr.Rows[0]) > 0 {
		ver = int(asInt64(vr.Rows[0][0]))
	}
	res, err := mgr.Exec(ctx, targets[0], explainSQLFor(explainOpts{analyze: analyze}, ver, sql), true)
	if err != nil {
		return err
	}
	if res == nil || len(res.Rows) == 0 || len(res.Rows[0]) == 0 {
		return fmt.Errorf("no plan returned")
	}
	planJSON, err := toJSON(res.Rows[0][0])
	if err != nil {
		return err
	}
	root, err := explain.Parse(planJSON)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		Shard string `json:"shard"`
		*explain.Analysis
	}{targets[0].Label, explain.AnalyzeVersion(root, ver)})
}
