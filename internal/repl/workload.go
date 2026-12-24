package repl

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"terox/internal/db"
	"terox/internal/render"
	"terox/internal/ui"
)

type statementsOpts struct {
	orderBy string // total|mean|calls|rows|max
	limit   int
	user    string
	db      string
	queryid string
}

// PostgreSQL 13 separates planning and execution time in pg_stat_statements.
func statementsQuery(serverVer int, o statementsOpts) (string, []string) {
	pg13 := serverVer == 0 || serverVer >= 130000
	totalCol, meanCol := "total_exec_time", "mean_exec_time"
	if !pg13 {
		totalCol, meanCol = "total_time", "mean_time"
	}
	order := totalCol
	switch o.orderBy {
	case "mean":
		order = meanCol
	case "calls":
		order = "s.calls"
	case "rows":
		order = "s.rows"
	case "max":
		if pg13 {
			order = "s.max_exec_time"
		}
	}

	cols := []string{
		"s.queryid::text AS queryid",
		"d.datname AS db",
		"r.rolname AS role",
		"s.calls::text AS calls",
		fmt.Sprintf("round(s.%s::numeric, 1)::text AS total_ms", totalCol),
		fmt.Sprintf("round(s.%s::numeric, 2)::text AS mean_ms", meanCol),
	}
	headers := []string{"queryid", "db", "role", "calls", "total_ms", "mean_ms"}
	if pg13 {
		cols = append(cols,
			"round(s.max_exec_time::numeric, 2)::text AS max_ms",
			"round(s.stddev_exec_time::numeric, 2)::text AS stddev_ms",
			"s.wal_bytes::text AS wal_bytes")
		headers = append(headers, "max_ms", "stddev_ms", "wal_bytes")
	}
	cols = append(cols,
		"s.rows::text AS rows",
		"(s.shared_blks_hit + s.shared_blks_read)::text AS shared_blks",
		`left(regexp_replace(s.query, '\s+', ' ', 'g'), 60) AS query`)
	headers = append(headers, "rows", "shared_blks", "query")

	var where []string
	if o.user != "" {
		where = append(where, "r.rolname = "+sqlLiteral(o.user))
	}
	if o.db != "" {
		where = append(where, "d.datname = "+sqlLiteral(o.db))
	} else {
		// pg_stat_statements spans the server. Avoid counting the same database once per shard.
		where = append(where, "d.datname = current_database()")
	}
	if o.queryid != "" {
		where = append(where, "s.queryid::text = "+sqlLiteral(o.queryid))
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "\nWHERE " + strings.Join(where, " AND ")
	}
	limit := o.limit
	if limit <= 0 {
		limit = 20
	}
	sql := "SELECT " + strings.Join(cols, ",\n       ") + `
FROM pg_stat_statements s
LEFT JOIN pg_database d ON d.oid = s.dbid
LEFT JOIN pg_roles r ON r.oid = s.userid` + whereSQL + fmt.Sprintf(`
ORDER BY %s DESC NULLS LAST
LIMIT %d`, order, limit)
	return sql, headers
}

func statementsSQL(serverVer int, orderBy string, limit int) string {
	sql, _ := statementsQuery(serverVer, statementsOpts{orderBy: orderBy, limit: limit})
	return sql
}

func (r *REPL) doStatements(args []string) error {
	if len(args) > 0 {
		if (args[0] == "snapshot" || args[0] == "diff") && len(args) != 1 {
			return fmt.Errorf("statements %s does not take arguments", args[0])
		}
		switch args[0] {
		case "snapshot":
			return r.doWorkloadSnapshot()
		case "diff":
			return r.doWorkloadDiff()
		}
	}
	o := statementsOpts{orderBy: "total", limit: 20}
	skew := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--mean":
			o.orderBy = "mean"
		case "--calls":
			o.orderBy = "calls"
		case "--rows":
			o.orderBy = "rows"
		case "--max":
			o.orderBy = "max"
		case "--skew":
			skew = true
		case "--user", "--db", "--queryid":
			// Reject an option without its value rather than broadening the query silently.
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return fmt.Errorf("flag %s needs a value", a)
			}
			i++
			switch a {
			case "--user":
				o.user = args[i]
			case "--db":
				o.db = args[i]
			case "--queryid":
				o.queryid = args[i]
			}
		default:
			if n, err := strconv.Atoi(a); err == nil && n > 0 {
				o.limit = n
			} else {
				return fmt.Errorf("invalid statements option or limit: %q", a)
			}
		}
	}
	if len(r.targets) == 0 {
		return fmt.Errorf("no shard selected")
	}
	if skew {
		return r.statementsSkew(o)
	}
	sql, headers := statementsQuery(r.serverVersion(), o)
	results := r.fanoutRead(sql)
	if r.statementsDegradationNotice(results) {
		return nil
	}
	err := r.renderDiagResults(headers, results)
	r.statementsCaveats()
	return err
}

func (r *REPL) statementsDegradationNotice(results []db.ShardResult) bool {
	missing, denied, ok := 0, 0, 0
	for _, sr := range results {
		if sr.Err == nil {
			ok++
			continue
		}
		switch db.ClassifyError(sr.Err).SQLState {
		case "42P01", "42704": // The extension may not be installed in this database.
			missing++
		case "55000": // The module may be missing from shared_preload_libraries.
			missing++
		case "42501": // insufficient_privilege
			denied++
		}
	}
	if ok > 0 || missing+denied != len(results) {
		if denied > 0 {
			r.output().Println(ui.Dim.Render("note: some shards hid query text — the role lacks pg_read_all_stats (only its own statements are visible)"))
		}
		return false
	}
	switch {
	case missing > 0:
		r.output().Println("pg_stat_statements is not available on the selected shard(s).")
		r.output().Println(ui.Dim.Render("enable it: add 'pg_stat_statements' to shared_preload_libraries (needs restart), then CREATE EXTENSION pg_stat_statements;"))
		return true
	case denied > 0:
		r.output().Println("pg_stat_statements: permission denied — the connection role lacks pg_read_all_stats.")
		return true
	}
	return false
}

func (r *REPL) statementsCaveats() {
	r.output().Println(ui.Dim.Render("queryid is server-local — NOT comparable across shards/servers or major versions; planning columns need track_planning (off by default, has overhead)"))
}

func (r *REPL) statementsSkew(o statementsOpts) error {
	limit := o.limit
	o.limit = max(500, limit) // Widen the sample before ranking. Zero would restore the default limit of 20.
	sql, _ := statementsQuery(r.serverVersion(), o)
	results := r.fanoutRead(sql)
	if r.statementsDegradationNotice(results) {
		return nil
	}
	type agg struct {
		shards       int
		shardSeen    map[string]struct{}
		minMs, maxMs float64
		totalCalls   int64
		sample       string
	}
	byQid := map[workloadKey]*agg{}
	var order []workloadKey
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil {
			r.output().Printf("incomplete workload: %s: %v\n", sr.Shard.LabelDB(), sr.Err)
			return fmt.Errorf("cannot compare workload: %s failed", sr.Shard.LabelDB())
		}
		shardKey := sr.Shard.LabelDB()
		for _, row := range sr.Result.Rows {
			if len(row) < 5 {
				continue
			}
			qid := workloadKey{str(row[0]), str(row[1]), str(row[2])}
			totalMs, _ := strconv.ParseFloat(str(row[4]), 64)
			calls := asInt64viaString(str(row[3]))
			a := byQid[qid]
			if a == nil {
				a = &agg{
					shardSeen: map[string]struct{}{},
					minMs:     totalMs,
					maxMs:     totalMs,
					sample:    str(row[len(row)-1]),
				}
				byQid[qid] = a
				order = append(order, qid)
			}
			if _, seen := a.shardSeen[shardKey]; !seen {
				a.shardSeen[shardKey] = struct{}{}
				a.shards++
			}
			a.totalCalls += calls
			if totalMs < a.minMs {
				a.minMs = totalMs
			}
			if totalMs > a.maxMs {
				a.maxMs = totalMs
			}
		}
	}
	// Break skew ties by the maximum observed value.
	sort.SliceStable(order, func(i, j int) bool {
		a, b := byQid[order[i]], byQid[order[j]]
		left, right := skewRatio(a.minMs, a.maxMs), skewRatio(b.minMs, b.maxMs)
		if left == right {
			return a.maxMs > b.maxMs
		}
		return left > right
	})
	headers := []string{"queryid", "db", "role", "shards", "min_total_ms", "max_total_ms", "skew_ratio", "calls", "query"}
	var rows [][]string
	for i, qid := range order {
		if i >= limit {
			break
		}
		a := byQid[qid]
		rows = append(rows, []string{
			qid.id, qid.database, qid.role,
			strconv.Itoa(a.shards),
			strconv.FormatFloat(a.minMs, 'f', 1, 64),
			strconv.FormatFloat(a.maxMs, 'f', 1, 64),
			fmt.Sprintf("%.1fx", skewRatio(a.minMs, a.maxMs)),
			strconv.FormatInt(a.totalCalls, 10),
			a.sample,
		})
	}
	if len(rows) == 0 {
		r.output().Println("no statements to compare across shards")
		return nil
	}
	render.Table(r.out, headers, rows, fmt.Sprintf("%d queryid(s) by cross-shard skew (max/min total_ms)", len(rows)))
	r.statementsCaveats()
	return nil
}

func skewRatio(min, max float64) float64 {
	if min <= 0 {
		return 1
	}
	return max / min
}

func asInt64viaString(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}
