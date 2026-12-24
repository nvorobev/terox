package repl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"terox/internal/db"
	"terox/internal/render"
	"terox/internal/sqlsplit"
)

const shortQueryExpr = `left(regexp_replace(coalesce(query,''), '\s+', ' ', 'g'), 60)`

func activitySQL(all bool) string {
	where := `datname = current_database() AND pid <> pg_backend_pid() AND backend_type = 'client backend'`
	if !all {
		// Hide idle sessions by default, but keep idle transactions visible.
		where += ` AND state IS DISTINCT FROM 'idle'`
	}
	return `SELECT pid,
       coalesce(usename,'') AS usr,
       coalesce(application_name,'') AS app,
       coalesce(host(client_addr),'local') AS client,
       coalesce(state,'') AS state,
       coalesce(round(extract(epoch FROM now()-state_change))::int::text,'') AS state_age_s,
       coalesce(round(extract(epoch FROM now()-xact_start))::int::text,'') AS xact_age_s,
       coalesce(wait_event_type,'') AS wait_type,
       coalesce(wait_event,'') AS wait,
       ` + shortQueryExpr + ` AS query
FROM pg_stat_activity
WHERE ` + where + `
ORDER BY xact_start NULLS LAST, state_change`
}

var activityHeaders = []string{"pid", "user", "app", "client", "state", "state_age_s", "xact_age_s", "wait_type", "wait", "query"}

func blockersSQL() string {
	return `SELECT a.pid,
       coalesce(a.usename,'') AS usr,
       pg_blocking_pids(a.pid)::text AS blocked_by,
       EXISTS (SELECT 1 FROM pg_stat_activity v
               WHERE v.pid = ANY(pg_blocking_pids(a.pid))
                 AND v.backend_type = 'autovacuum worker')::text AS by_autovacuum,
       coalesce(a.wait_event_type,'') AS wait_type,
       coalesce(a.wait_event,'') AS wait,
       coalesce(round(extract(epoch FROM now()-a.xact_start))::int::text,'') AS xact_age_s,
       ` + shortQueryExpr + ` AS query
FROM pg_stat_activity a
WHERE a.datname = current_database() AND cardinality(pg_blocking_pids(a.pid)) > 0
ORDER BY a.xact_start`
}

var blockersHeaders = []string{"pid", "user", "blocked_by", "by_autovacuum", "wait_type", "wait", "xact_age_s", "query"}

func locksSQL() string {
	return `SELECT mode, locktype, granted::text AS granted, count(*)::text AS n
FROM pg_locks l
WHERE l.database = (SELECT oid FROM pg_database WHERE datname=current_database())
   OR (coalesce(l.database,0) = 0 AND EXISTS (
       SELECT 1 FROM pg_stat_activity a WHERE a.pid=l.pid AND a.datname=current_database()))
GROUP BY mode, locktype, granted
ORDER BY granted, count(*) DESC`
}

var locksHeaders = []string{"mode", "locktype", "granted", "n"}

// Idle transactions can still hold locks.
func longtxSQL(thresholdSeconds float64) string {
	return fmt.Sprintf(`SELECT pid,
       coalesce(usename,'') AS usr,
       coalesce(state,'') AS state,
       round(extract(epoch FROM now()-xact_start))::int::text AS xact_age_s,
       coalesce(wait_event_type,'') AS wait_type,
       %s AS query
FROM pg_stat_activity
WHERE datname = current_database() AND xact_start IS NOT NULL
  AND now()-xact_start > interval '%s seconds'
  AND pid <> pg_backend_pid()
ORDER BY xact_start`, shortQueryExpr, strconv.FormatFloat(thresholdSeconds, 'f', -1, 64))
}

var longtxHeaders = []string{"pid", "user", "state", "xact_age_s", "wait_type", "query"}

func (r *REPL) runDiagQuery(sql string, headers []string) error {
	return r.runDiagQueryRedacted(sql, headers, false)
}

// ErrPartialDiagnostics marks usable results from a subset of shards. Wails drops results
// returned alongside errors, so Desktop must surface this as a warning.
var ErrPartialDiagnostics = errors.New("incomplete diagnostics")

func diagnosticFailure(total int, failed []string, cause error) error {
	if len(failed) == 0 {
		return nil
	}
	detail := fmt.Sprintf("%d/%d failed: %s", len(failed), total, strings.Join(trunc(failed, 12), ", "))
	if cause != nil {
		detail += "; " + failed[0] + ": " + oneLine(cause.Error())
	}
	if len(failed) < total {
		return fmt.Errorf("%w: %s", ErrPartialDiagnostics, detail)
	}
	return errors.New(detail)
}

func (r *REPL) renderDiagResults(headers []string, results []db.ShardResult) error {
	var firstErr error
	full := append([]string{"shard"}, headers...)
	var rows [][]string
	var failed []string
	okShards, total := 0, 0
	for _, sr := range results {
		if sr.Err != nil {
			failed = append(failed, sr.Shard.LabelDB())
			if firstErr == nil {
				firstErr = sr.Err
			}
			rec := make([]string, len(full))
			rec[0] = sr.Shard.LabelDB()
			if len(rec) > 1 {
				rec[1] = "ERR: " + oneLine(sr.Err.Error())
			}
			rows = append(rows, rec)
			continue
		}
		okShards++
		if sr.Result == nil {
			continue
		}
		for _, row := range sr.Result.Rows {
			rec := make([]string, len(full))
			rec[0] = sr.Shard.LabelDB()
			for i := range headers {
				if i < len(row) {
					rec[i+1] = str(row[i])
				}
			}
			rows = append(rows, rec)
			total++
		}
	}
	footer := fmt.Sprintf("%d row(s) across %d shard(s)", total, okShards)
	if len(failed) > 0 {
		footer += fmt.Sprintf(" — %d shard(s) failed", len(failed))
	}
	render.Table(r.out, full, rows, footer)
	return diagnosticFailure(len(results), failed, firstErr)
}

// Find complete numbers, not fragments of identifiers such as col42 and v1.2.
var diagnosticNumber = regexp.MustCompile(`(?i)0x[0-9a-f_]+|0b[01_]+|0o[0-7_]+|(?:[0-9][0-9_]*(?:\.[0-9_]*)?|\.[0-9][0-9_]*)(?:e[+-]?[0-9][0-9_]*)?`)

func maskQueryText(s string) string {
	b := []byte(sqlsplit.Mask(s))
	for _, span := range diagnosticNumber.FindAllIndex(b, -1) {
		start, end := span[0], span[1]
		if start > 0 && (identByte(b[start-1]) || b[start-1] == '.') {
			continue
		}
		for i := start; i < end; i++ {
			b[i] = ' '
		}
	}
	return string(b)
}

// Redact literals before displaying SQL from other sessions.
func maskQueryColumn(results []db.ShardResult, queryIdx int) {
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil {
			continue
		}
		for _, row := range sr.Result.Rows {
			if queryIdx < len(row) {
				if s, ok := row[queryIdx].(string); ok {
					row[queryIdx] = maskQueryText(s)
				}
			}
		}
	}
}

func (r *REPL) runDiagQueryRedacted(sql string, headers []string, raw bool) error {
	if len(r.targets) == 0 {
		return fmt.Errorf("no shard selected")
	}
	results := r.fanoutRead(sql)
	if !raw && len(headers) > 0 && headers[len(headers)-1] == "query" {
		maskQueryColumn(results, len(headers)-1)
	}
	return r.renderDiagResults(headers, results)
}

func (r *REPL) doActivity(args []string) error {
	all, raw := false, false
	for _, a := range args {
		switch a {
		case "--all", "-a":
			all = true
		case "--raw":
			raw = true
		default:
			return fmt.Errorf("usage: \\activity [--all] [--raw]")
		}
	}
	return r.runDiagQueryRedacted(activitySQL(all), activityHeaders, raw)
}

func (r *REPL) doBlockers(args []string) error {
	if len(args) > 1 || len(args) == 1 && !hasRaw(args) {
		return fmt.Errorf("usage: \\blockers [--raw]")
	}
	return r.runDiagQueryRedacted(blockersSQL(), blockersHeaders, hasRaw(args))
}

func (r *REPL) doLocks() error { return r.runDiagQuery(locksSQL(), locksHeaders) }

func hasRaw(args []string) bool {
	for _, a := range args {
		if a == "--raw" {
			return true
		}
	}
	return false
}

func (r *REPL) doLongtx(args []string) error {
	threshold := time.Minute
	raw, seen := false, false
	for _, a := range args {
		if a == "--raw" && !raw {
			raw = true
			continue
		}
		d, ok := pgDurationToGo(a)
		if !ok || d <= 0 || seen {
			return fmt.Errorf("usage: \\longtx [duration] [--raw] (e.g. 30s, 5min); got %q", a)
		}
		threshold, seen = d, true
	}
	return r.runDiagQueryRedacted(longtxSQL(threshold.Seconds()), longtxHeaders, raw)
}

// Backend PIDs are local to a server. Never broadcast a signal across shards.
func (r *REPL) doSignalBackend(args []string, terminate bool) error {
	verb := "cancel"
	fn := "pg_cancel_backend"
	if terminate {
		verb, fn = "terminate", "pg_terminate_backend"
	}
	if len(args) != 1 {
		return fmt.Errorf("usage: \\%s <pid> (select a single shard first; pid is backend-local)", verb)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(args[0]))
	if err != nil || pid <= 0 {
		return fmt.Errorf("\\%s: invalid pid %q", verb, args[0])
	}
	if len(r.targets) != 1 {
		return fmt.Errorf("\\%s targets a single backend — narrow to one shard first (\\shard) ; current selection has %d shards", verb, len(r.targets))
	}
	target := r.targets[0]
	// Limit the preview separately from the signal.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	info, err := r.mgr.Exec(ctx, target, fmt.Sprintf(`SELECT coalesce(usename,''), coalesce(application_name,''),
		coalesce(host(client_addr),'local'), coalesce(state,''),
		coalesce(round(extract(epoch FROM now()-xact_start))::int::text,''),
		pid = pg_backend_pid(), (extract(epoch from backend_start)*1000000)::bigint
		FROM pg_stat_activity WHERE datname=current_database() AND pid = %d`, pid), true)
	if err != nil {
		return fmt.Errorf("\\%s: %v", verb, err)
	}
	if info == nil || len(info.Rows) == 0 {
		return fmt.Errorf("\\%s: no backend with pid %d on %s", verb, pid, target.LabelDB())
	}
	row := info.Rows[0]
	// PID can be reused while the operator is confirming termination.
	if len(row) < 7 || row[6] == nil {
		return fmt.Errorf("\\%s: unexpected backend row for pid %d on %s", verb, pid, target.LabelDB())
	}
	started, ok := row[6].(int64)
	if !ok {
		return fmt.Errorf("cannot verify backend start for pid %d", pid)
	}
	usr, app, client, state, age := str(row[0]), str(row[1]), str(row[2]), str(row[3]), str(row[4])
	isSelf := str(row[5]) == "true"
	r.output().Printf("%s on %s: pid=%d user=%s app=%s client=%s state=%s xact_age=%ss\n",
		strings.ToUpper(verb), target.LabelDB(), pid, usr, app, client, state, age)
	if isSelf {
		return fmt.Errorf("refused: pid %d is terox's own backend on this connection", pid)
	}
	if app == "terox" {
		return fmt.Errorf("refused: pid %d is a terox backend (application_name=terox) — not signaling our own tooling", pid)
	}
	if terminate {
		if strings.TrimSpace(r.readLine("type 'yes' to terminate this backend: ")) != "yes" {
			r.output().Println("cancelled")
			return nil
		}
	}
	// Start a fresh deadline after confirmation.
	// Time spent reading the preview must not cancel the signal.
	sigCtx, sigCancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer sigCancel()
	res, err := r.mgr.Exec(sigCtx, target, fmt.Sprintf(`SELECT %s(pid) FROM pg_stat_activity
 WHERE datname=current_database() AND pid = %d AND (extract(epoch from backend_start)*1000000)::bigint = %d
 AND pid <> pg_backend_pid() AND application_name IS DISTINCT FROM 'terox'`, fn, pid, started), true)
	if err != nil {
		logOperatorAction(verb, target.LabelDB(), pid, "error: "+oneLine(err.Error()))
		return fmt.Errorf("\\%s: %v", verb, err)
	}
	ok = res != nil && len(res.Rows) > 0 && len(res.Rows[0]) > 0 && str(res.Rows[0][0]) == "true"
	if ok {
		r.output().Printf("%s signal sent to pid %d on %s\n", verb, pid, target.LabelDB())
		logOperatorAction(verb, target.LabelDB(), pid, "sent (user="+usr+" app="+app+")")
	} else {
		logOperatorAction(verb, target.LabelDB(), pid, "no-op (gone or denied)")
		return fmt.Errorf("%s: server returned false for pid %d (already gone or insufficient privilege)", verb, pid)
	}
	return nil
}

// Record operator actions locally for later review.
func logOperatorAction(verb, shard string, pid int, result string) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		dir = filepath.Join(home, ".config")
	}
	clean := strings.NewReplacer("\n", " ", "\r", " ", "\t", " ")
	path := filepath.Join(dir, "terox", "operator.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%s\t%s\tshard=%s\tpid=%d\t%s\n", time.Now().Format(time.RFC3339), verb, clean.Replace(shard), pid, clean.Replace(result))
}
