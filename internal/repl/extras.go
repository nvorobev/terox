package repl

import (
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"terox/internal/db"
	"terox/internal/execution"
	"terox/internal/export"
	"terox/internal/sqlsplit"
	"terox/internal/store"
)

func (r *REPL) doExport(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: \\export csv|json <file>")
	}
	format := strings.ToLower(args[0])
	path := args[1]
	if len(r.lastIncomplete) > 0 {
		return fmt.Errorf("incomplete result; export refused, missing shards: %s", strings.Join(r.lastIncomplete, ", "))
	}
	if r.lastCols == nil {
		return fmt.Errorf("nothing to export — run a SELECT first")
	}
	// Reject unknown formats before touching the destination file.
	if format != "csv" && format != "json" {
		return fmt.Errorf("unknown format %q (use csv or json)", format)
	}

	// A capped result contains only a preview. Export the full query by streaming it again.
	if r.lastTruncated {
		return r.exportStreaming(format, path)
	}

	err := export.WriteFileAtomically(path, func(w io.Writer) error {
		switch format {
		case "csv":
			return export.WriteCSV(w, r.lastCols, r.lastRows)
		default:
			return export.WriteJSON(w, r.lastCols, r.lastRows)
		}
	})
	if err != nil {
		return err
	}
	r.output().Printf("exported %d rows to %s\n", len(r.lastRows), path)
	return nil
}

// Reuse the preview's merged header so streamed rows
// keep the same column order across shards.
func (r *REPL) exportStreaming(format, path string) error {
	query := strings.TrimSpace(r.lastQuery)
	if query == "" {
		return fmt.Errorf("cannot re-stream export: no query recorded")
	}
	// Never replay a write to export its result.
	if execution.IsWrite(query) {
		return fmt.Errorf("last query is not a plain read; refusing to re-run it for export")
	}
	if len(r.targets) == 0 {
		return fmt.Errorf("no shard selected")
	}

	// Replay on the original shards even if the user has since changed the active connection.
	targets := r.lastTargets
	if len(targets) == 0 {
		targets = r.targets
	}
	if len(targets) == 0 {
		return fmt.Errorf("no shard selected")
	}

	header := r.lastCols
	// Account for the synthetic source column added by Merge.
	multi := len(targets) > 1
	dataStart := 0
	if multi {
		dataStart = 1
	}
	// Match duplicate column names by occurrence, just as Merge does.
	headerSlots := make(map[string][]int, len(header))
	for i := dataStart; i < len(header); i++ {
		headerSlots[header[i]] = append(headerSlots[header[i]], i)
	}

	defer r.mgr.ScopedReadTimeout(r.stmtTimeout)()
	ctx, cancel := interruptible()
	defer cancel()

	// Publish the temporary file only after all shards finish successfully.
	var sw export.RowStreamer
	err := export.WriteFileAtomically(path, func(tmp io.Writer) error {
		var err error
		switch format {
		case "csv":
			sw, err = export.NewCSVStream(tmp, header)
		case "json":
			sw, err = export.NewJSONStream(tmp, header)
		}
		if err != nil {
			return err
		}

		for _, shard := range targets {
			label := shard.LabelDB()
			var schemaErr error
			var colPos []int
			streamErr := r.mgr.StreamRead(ctx, shard, query,
				func(schema []db.Column) {
					if !slices.Equal(r.lastSchemas[shard.Position], schema) {
						schemaErr = fmt.Errorf("result schema changed on %s; rerun the query before exporting", label)
						return
					}
					colPos = make([]int, len(schema))
					occ := make(map[string]int, len(schema))
					for i, col := range schema {
						c := col.Name
						k := occ[c]
						occ[c]++
						if slots, ok := headerSlots[c]; ok && k < len(slots) {
							colPos[i] = slots[k]
						} else {
							schemaErr = fmt.Errorf("unexpected column %q on %s", c, label)
							return
						}
					}
				},
				func(row []any) error {
					if schemaErr != nil {
						return schemaErr
					}
					out := make([]any, len(header))
					if multi {
						out[0] = label
					}
					for i, v := range row {
						out[colPos[i]] = v
					}
					return sw.WriteRow(out)
				})
			if schemaErr != nil {
				streamErr = schemaErr
			}
			if streamErr != nil {
				_ = sw.Close()
				return fmt.Errorf("export streaming on shard %s: %v", label, oneLine(streamErr.Error()))
			}
		}
		return sw.Close()
	})
	if err != nil {
		return err
	}
	r.output().Printf("exported %d rows to %s (full result, re-streamed)\n", sw.Rows(), path)
	return nil
}

func (r *REPL) doSave(raw string) error {
	name, sql, err := cutCommandArg(raw)
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("usage: \\save <name> [sql] (omit sql to save the last query)")
	}
	sql = strings.TrimSpace(sql)
	if sql == "" {
		sql = r.lastQuery
	}
	if sql == "" {
		return fmt.Errorf("no SQL to save")
	}
	if err := r.queries.Set(name, sql); err != nil {
		return err
	}
	r.output().Printf("saved %q\n", name)
	return nil
}

func (r *REPL) doRun(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: \\run <name>")
	}
	fresh, err := store.LoadQueries()
	if err != nil {
		return err
	}
	old, seen := r.queries.Get(args[0])
	sql, ok := fresh.Get(args[0])
	if ok && (!seen || old != sql) {
		return fmt.Errorf("saved query %q changed; review it with \\queries before running", args[0])
	}
	if !ok {
		return fmt.Errorf("no saved query %q (see \\queries)", args[0])
	}
	bound, err := r.bindParams(sql)
	if err != nil {
		return err
	}
	out := r.output()
	out.Println(bound)
	if out.Err() != nil {
		return out.Err()
	}
	return r.runStatement(strings.TrimSuffix(strings.TrimSpace(bound), ";"))
}

var (
	paramRe  = regexp.MustCompile(`:[a-zA-Z_][a-zA-Z0-9_]*`)
	numLitRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
)

// Insert numeric values directly and quote other
// parameters as SQL literals, never as expressions.
func (r *REPL) bindParams(sql string) (string, error) {
	names := queryParams(sql)
	if len(names) == 0 {
		return sql, nil
	}
	values := map[string]string{}
	for _, name := range names {
		v, err := r.promptAnswer(fmt.Sprintf("  :%s = ", name))
		if err != nil {
			return "", err
		}
		values[name] = paramLiteral(strings.TrimSpace(v))
	}
	return applyParams(sql, values), nil
}

type paramOcc struct {
	start, end int
	name       string
}

// Ignore placeholders in literals and the double colon in PostgreSQL casts.
func paramOccs(sql string) []paramOcc {
	masked := sqlsplit.Mask(sql)
	var occs []paramOcc
	for _, m := range paramRe.FindAllStringIndex(masked, -1) {
		if m[0] > 0 && masked[m[0]-1] == ':' {
			continue
		}
		occs = append(occs, paramOcc{m[0], m[1], masked[m[0]+1 : m[1]]})
	}
	return occs
}

func queryParams(sql string) []string {
	var names []string
	seen := map[string]bool{}
	for _, o := range paramOccs(sql) {
		if !seen[o.name] {
			seen[o.name] = true
			names = append(names, o.name)
		}
	}
	return names
}

func applyParams(sql string, values map[string]string) string {
	var b strings.Builder
	prev := 0
	for _, o := range paramOccs(sql) {
		b.WriteString(sql[prev:o.start])
		if value, ok := values[o.name]; ok {
			b.WriteString(value)
		} else {
			b.WriteString(sql[o.start:o.end])
		}
		prev = o.end
	}
	b.WriteString(sql[prev:])
	return b.String()
}

func paramLiteral(v string) string {
	if numLitRe.MatchString(v) {
		// In x-:n a bare negative number starts a SQL line comment.
		if strings.HasPrefix(v, "-") {
			return "(" + v + ")"
		}
		return v
	}
	return sqlLiteral(v)
}

func (r *REPL) doQueries() error {
	fresh, err := store.LoadQueries()
	if err != nil {
		return err
	}
	out := r.output()
	names := fresh.Names()
	if len(names) == 0 {
		out.Println("no saved queries (\\save <name> [sql])")
	}
	for _, n := range names {
		sql, _ := fresh.Get(n)
		out.Printf("  %-16s %q\n", n, sql)
	}
	if out.Err() != nil {
		return out.Err()
	}
	r.queries = fresh
	return nil
}

func (r *REPL) doUnsave(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: \\unsave <name>")
	}
	if _, ok := r.queries.Get(args[0]); !ok {
		return fmt.Errorf("no saved query %q", args[0])
	}
	if err := r.queries.Delete(args[0]); err != nil {
		return err
	}
	r.output().Printf("removed %q\n", args[0])
	return nil
}

// Restrict automatic repeats to diagnostics without side effects.
var watchableMeta = map[string]bool{
	"\\activity": true, "\\blockers": true, "\\locks": true, "\\longtx": true,
	"\\statements": true, "\\workload": true,
}

const watchableMetaList = "\\activity, \\blockers, \\locks, \\longtx, \\statements"

func (r *REPL) doWatch(args []string, raw string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: \\watch [interval] <query>")
	}
	interval := 2 * time.Second
	skip := 1 // "\watch"
	// Reject malformed intervals rather than interpreting them as query text.
	if looksLikeInterval(args[0]) {
		d, ok := parseInterval(args[0])
		if !ok {
			return fmt.Errorf("invalid interval %q (must be positive, e.g. 500ms, 5s, 2m, or bare seconds)", args[0])
		}
		interval = d
		skip = 2 // "\watch <interval>"
	}
	// Splitting and rejoining arguments would change whitespace inside literals.
	sql := strings.TrimSpace(rawTail(raw, skip))
	if sql == "" {
		return fmt.Errorf("usage: \\watch [interval] <query | \\diag-command>")
	}
	isMeta := strings.HasPrefix(sql, "\\")
	if isMeta {
		fields := strings.Fields(sql)
		cmd := strings.ToLower(fields[0])
		if !watchableMeta[cmd] {
			return fmt.Errorf("\\watch can refresh read SQL or a diagnostic command: %s", watchableMetaList)
		}
		// Snapshot and diff commands depend on a baseline that must not change on every tick.
		if (cmd == "\\statements" || cmd == "\\workload") && len(fields) > 1 {
			sub := strings.ToLower(fields[1])
			if sub == "snapshot" || sub == "diff" {
				return fmt.Errorf("\\watch cannot loop %s %s (it would clobber the workload baseline each tick); watch the bare %s instead", cmd, sub, cmd)
			}
		}
	} else {
		if execution.IsWrite(sql) {
			return fmt.Errorf("\\watch is read-only")
		}
		sql = strings.TrimSuffix(sql, ";")
		if err := singleStatement(sql); err != nil {
			return err
		}
	}

	ctx, cancel := interruptible()
	defer cancel()

	for {
		r.output().Print("\x1b[H\x1b[2J")
		r.output().Printf("%s  every %s  (%s) — Ctrl-C to stop\n\n", r.now(), interval, r.contextLabel())
		if isMeta {
			if _, err := r.runMeta(sql); err != nil {
				return err
			}
		} else {
			_ = r.execReadCtx(ctx, sql)
		}
		if err := r.output().Err(); err != nil {
			return err
		}
		if ctx.Err() != nil {
			r.output().Println("\nstopped")
			return nil
		}
		select {
		case <-ctx.Done():
			r.output().Println("\nstopped")
			return nil
		case <-time.After(interval):
		}
	}
}

func parseInterval(s string) (time.Duration, bool) {
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return 0, false
		}
		return d, true
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 && n <= int64(math.MaxInt64/time.Second) {
		return time.Duration(n) * time.Second, true
	}
	return 0, false
}

var intervalRe = regexp.MustCompile(`(?i)^-?[0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h)?$`)

func looksLikeInterval(s string) bool { return intervalRe.MatchString(s) }
