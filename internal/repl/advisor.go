package repl

import (
	"fmt"
	"strings"
	"time"

	"terox/internal/advisor"
	"terox/internal/explain"
)

// Use EXPLAIN without ANALYZE so collecting advice does not run the query.
func (r *REPL) doAdvise(raw string) error {
	query := strings.TrimSpace(rawTail(raw, 1))
	if query == "" {
		return fmt.Errorf("usage: \\advise <query>  — suggests indexes from the query plan (does not run it)")
	}
	if len(r.targets) == 0 {
		return fmt.Errorf("no shard selected")
	}
	target := r.targets[0]
	ctx, cancel := interruptible()
	defer cancel()
	cctx, c2 := contextWithOptionalTimeout(ctx, time.Duration(r.cfg.QueryTimeout))
	defer c2()

	// VERBOSE supplies schema names for relations with ambiguous names.
	if err := singleStatement(query); err != nil {
		return err
	}
	res, err := r.mgr.Exec(cctx, target, "EXPLAIN (VERBOSE, FORMAT JSON) "+query, true)
	if err != nil {
		return fmt.Errorf("advise: %v", err)
	}
	if res == nil || len(res.Rows) == 0 || len(res.Rows[0]) == 0 {
		return fmt.Errorf("advise: no plan returned")
	}
	planJSON, err := toJSON(res.Rows[0][0])
	if err != nil {
		return err
	}
	root, err := explain.Parse(planJSON)
	if err != nil {
		return err
	}

	props := advisor.DedupeOverlap(advisor.CollectProposals(&root.Plan))
	if len(props) == 0 {
		r.output().Printf("index advisor (%s): no filtered scans, join probes, or sort/group keys on a sequential scan — nothing to suggest\n", target.LabelDB())
		return nil
	}

	r.output().Printf("index advisor for the plan on %s (heuristic — limited live statistics):\n", target.LabelDB())

	idxCache := map[string][][]string{}
	existingOf := func(schema, table string) [][]string {
		key := schema + "." + table
		if m, ok := idxCache[key]; ok {
			return m
		}
		var cols [][]string
		if ir, err := r.mgr.Exec(cctx, target, advisor.IndexColumnsSQL(schema, table), true); err == nil && ir != nil {
			cols = advisor.ParseIndexColumns(ir.Rows)
		}
		idxCache[key] = cols
		return cols
	}
	type tstat struct {
		rows int64
		size string
		ok   bool
	}
	statCache := map[string]tstat{}
	statOf := func(schema, table string) tstat {
		key := schema + "." + table
		if s, ok := statCache[key]; ok {
			return s
		}
		var s tstat
		if sr, err := r.mgr.Exec(cctx, target, advisor.TableStatsSQL(schema, table), true); err == nil && sr != nil && len(sr.Rows) > 0 && len(sr.Rows[0]) >= 3 {
			s.rows = asInt64(sr.Rows[0][0])
			s.size = str(sr.Rows[0][2])
			s.ok = true
		}
		statCache[key] = s
		return s
	}

	shown, skipped := 0, 0
	const maxShown = 20
	const tinyRows = 1000
	for _, p := range props {
		existing := existingOf(p.Schema, p.Table)
		// Only an ordered prefix of an existing key establishes coverage.
		if advisor.CoveredByExisting(p.Cols, existing) {
			skipped++
			continue
		}
		st := statOf(p.Schema, p.Table)
		// Index maintenance can outweigh scan savings on very small tables.
		if st.ok && st.rows >= 0 && st.rows < tinyRows {
			skipped++
			continue
		}
		if shown >= maxShown {
			continue
		}
		shown++
		suggest, rollback := p.IndexDDL()
		r.output().Printf("  • [%s/%s] %s\n", p.Kind, p.Confidence, p.Evidence)
		if st.ok {
			r.output().Printf("    table:    ~%d row(s), %s heap — a new index also costs storage and slows writes\n", st.rows, st.size)
		}
		if cs, err := r.mgr.Exec(cctx, target, advisor.ColumnStatsSQL(p.Schema, p.Table, p.Cols[0]), true); err == nil && cs != nil && len(cs.Rows) > 0 && len(cs.Rows[0]) > 0 {
			if note := advisor.SelectivityNote(asFloat64(cs.Rows[0][0])); note != "" {
				r.output().Printf("    stats:    %s\n", note)
			}
		}
		if advisor.SharesLeadingColumn(p.Cols, existing) {
			r.output().Printf("    note:     an existing index shares the leading column; this composite may still help\n")
		}
		if p.LikeLead {
			r.output().Printf("    opclass:  leading column uses LIKE — for left-anchored patterns add a text_pattern_ops opclass (… (%s text_pattern_ops)) outside the C locale\n", advisor.QuoteIdentDDL(p.Cols[0]))
		}
		r.output().Printf("    suggest:  %s\n", suggest)
		r.output().Printf("    rollback: %s\n", rollback)
		r.output().Printf("    validate: after CREATE, EXPLAIN the query — expect an Index Scan using %s instead of a Seq Scan\n", p.IndexName())
	}
	if shown == 0 {
		r.output().Printf("  all candidate columns are already covered by an index or sit on tiny tables — no suggestion\n")
		return nil
	}
	if skipped > 0 {
		r.output().Printf("  (%d candidate(s) skipped: already covered by an index, or on a table under %d rows)\n", skipped, tinyRows)
	}
	if len(props) > maxShown {
		r.output().Printf("  (showing %d of %d proposals)\n", maxShown, len(props))
	}
	r.output().Printf("  shards:   analyzed on canary shard %s only; plans/stats can differ — re-check on all %d selected shard(s)\n", target.LabelDB(), len(r.targets))
	r.output().Println("  heuristic: confidence is from plan shape + table size only — still verify selectivity (pg_stats), multi-column order and write/storage cost; one heuristic is not enough")
	return nil
}
