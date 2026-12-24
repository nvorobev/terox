package repl

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"terox/internal/db"
	"terox/internal/render"
	"terox/internal/ui"
)

type workloadStat struct {
	calls   int64
	totalMs float64
	query   string
}

func (s workloadStat) meanMs() float64 {
	if s.calls <= 0 {
		return 0
	}
	return s.totalMs / float64(s.calls)
}

type workloadKey struct{ id, database, role string }

// An aggregate is comparable only with the same successful endpoints.
type workloadSnapshot struct {
	stats     map[workloadKey]workloadStat
	endpoints []string
	shards    int
}

func buildWorkloadSnapshot(results []db.ShardResult) workloadSnapshot {
	snap := workloadSnapshot{stats: map[workloadKey]workloadStat{}}
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil {
			continue
		}
		snap.shards++
		sh := sr.Shard
		snap.endpoints = append(snap.endpoints, fmt.Sprintf("%q:%d/%q/%q", sh.Host, sh.Port, sh.DB, sh.Label))
		for _, row := range sr.Result.Rows {
			if len(row) < 5 {
				continue
			}
			qid := str(row[0])
			if qid == "" {
				continue
			}
			key := workloadKey{qid, str(row[1]), str(row[2])}
			st := snap.stats[key]
			st.calls += asInt64viaString(str(row[3]))
			tot, _ := strconv.ParseFloat(str(row[4]), 64)
			st.totalMs += tot
			if st.query == "" {
				st.query = str(row[len(row)-1])
			}
			snap.stats[key] = st
		}
	}
	sort.Strings(snap.endpoints)
	return snap
}

type workloadDelta struct {
	queryid        string
	database, role string
	reset          bool
	isNew          bool
	callsDelta     int64
	totalDelta     float64 // Increase in total execution time, in milliseconds.
	meanBefore     float64
	meanAfter      float64
	query          string
}

func (d workloadDelta) meanRatio() float64 {
	if d.meanBefore <= 0 {
		return 0
	}
	return d.meanAfter / d.meanBefore
}

func diffWorkload(before, after workloadSnapshot) []workloadDelta {
	var out []workloadDelta
	for qid, a := range after.stats {
		b, ok := before.stats[qid]
		d := workloadDelta{
			queryid: qid.id, database: qid.database, role: qid.role,
			isNew:      !ok,
			callsDelta: a.calls - b.calls,
			totalDelta: a.totalMs - b.totalMs,
			meanBefore: b.meanMs(),
			meanAfter:  a.meanMs(),
			query:      a.query,
		}
		if d.callsDelta < 0 || d.totalDelta < 0 {
			d.reset = true
			d.callsDelta, d.totalDelta, d.meanBefore = a.calls, a.totalMs, 0
		}
		if !d.isNew && !d.reset && d.callsDelta == 0 && d.totalDelta == 0 {
			continue
		}
		out = append(out, d)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].totalDelta != out[j].totalDelta {
			return out[i].totalDelta > out[j].totalDelta
		}
		if out[i].queryid != out[j].queryid {
			return out[i].queryid < out[j].queryid
		}
		if out[i].database != out[j].database {
			return out[i].database < out[j].database
		}
		return out[i].role < out[j].role
	})
	return out
}

// A partial snapshot would make missing shards look like a drop in workload.
func (r *REPL) captureWorkload() (*workloadSnapshot, error) {
	if len(r.targets) == 0 {
		return nil, fmt.Errorf("no shard selected")
	}
	sql, _ := statementsQuery(r.serverVersion(), statementsOpts{orderBy: "total", limit: 500})
	results := r.fanoutRead(sql)
	r.statementsDegradationNotice(results)
	var failures []string
	for _, sr := range results {
		if sr.Err != nil {
			failures = append(failures, sr.Shard.LabelDB()+": "+oneLine(sr.Err.Error()))
		}
	}
	if len(failures) > 0 {
		return nil, fmt.Errorf("incomplete workload snapshot: %s", strings.Join(trunc(failures, 5), "; "))
	}
	snap := buildWorkloadSnapshot(results)
	if snap.shards != len(r.targets) {
		return nil, fmt.Errorf("incomplete workload snapshot: %d/%d shards; cannot compare", snap.shards, len(r.targets))
	}
	return &snap, nil
}

func (r *REPL) doWorkloadSnapshot() error {
	snap, err := r.captureWorkload()
	if err != nil {
		return err
	}
	r.lastWorkload = snap
	r.output().Printf("captured workload snapshot: %d queryid(s) across %d shard(s)\n", len(snap.stats), snap.shards)
	r.output().Println(ui.Dim.Render("generate more workload, then \\statements diff to see regressions (queryid is server-local)"))
	return nil
}

func (r *REPL) doWorkloadDiff() error {
	if r.lastWorkload == nil {
		return fmt.Errorf("no snapshot captured yet — run \\statements snapshot first")
	}
	after, err := r.captureWorkload()
	if err != nil {
		return err
	}
	if !slices.Equal(r.lastWorkload.endpoints, after.endpoints) {
		return fmt.Errorf("workload targets changed; capture a new snapshot")
	}
	deltas := diffWorkload(*r.lastWorkload, *after)
	if len(deltas) == 0 {
		r.output().Println("no workload change since the snapshot")
		return nil
	}
	headers := []string{"queryid", "db", "role", "calls_d", "total_ms_d", "mean_before", "mean_after", "mean_ratio", "query"}
	var rows [][]string
	const limit = 20
	for i, d := range deltas {
		if i >= limit {
			break
		}
		ratio := "—"
		switch {
		case d.reset:
			ratio = "reset"
		case d.isNew:
			ratio = "new"
		case d.meanRatio() > 0:
			ratio = fmt.Sprintf("%.2fx", d.meanRatio())
		}
		rows = append(rows, []string{
			d.queryid, d.database, d.role,
			fmt.Sprintf("%+d", d.callsDelta),
			fmt.Sprintf("%+.1f", d.totalDelta),
			fmt.Sprintf("%.2f", d.meanBefore),
			fmt.Sprintf("%.2f", d.meanAfter),
			ratio,
			d.query,
		})
	}
	title := fmt.Sprintf("%d queryid(s) changed since snapshot (by added total time)", len(deltas))
	render.Table(r.out, headers, rows, title)
	r.statementsCaveats()
	return nil
}
