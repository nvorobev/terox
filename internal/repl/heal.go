package repl

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"terox/internal/cluster"
	"terox/internal/complete"
	"terox/internal/db"
	"terox/internal/ui"
)

var createIndexConcurrentlyRe = regexp.MustCompile(`(?is)create\s+(unique\s+)?index\s+concurrently`)

func hasCreateIndexConcurrently(statements []string) bool {
	for _, s := range statements {
		if createIndexConcurrentlyRe.MatchString(s) {
			return true
		}
	}
	return false
}

func anyExecError(results []db.ExecResult) bool {
	for _, res := range results {
		if res.Err != nil {
			return true
		}
	}
	return false
}

// A failed concurrent build can leave an invalid index behind.
func (r *REPL) warnInvalidIndexLeftover() {
	r.output().Println(ui.Danger.Render("⚠ a failed CREATE INDEX CONCURRENTLY can leave an INVALID index behind"))
	r.output().Println("  it still takes up space and is ignored by the planner — run \\heal to find and drop the leftovers.")
}

const invalidIndexQuery = `SELECT n.nspname, c.relname, t.relname, c.oid::text
FROM pg_index i
JOIN pg_class c ON c.oid=i.indexrelid
JOIN pg_class t ON t.oid=i.indrelid
JOIN pg_namespace n ON n.oid=c.relnamespace
WHERE NOT i.indisvalid AND i.indislive AND c.relkind='i'
 AND n.nspname NOT IN ('pg_catalog','information_schema')
 AND NOT EXISTS (
   SELECT 1 FROM pg_catalog.pg_stat_progress_create_index p
   WHERE p.datid=(SELECT oid FROM pg_database WHERE datname=current_database())
     AND (p.index_relid=i.indexrelid OR p.relid=i.indrelid OR p.relid IS NULL)
 )
ORDER BY 1,2`

type invalidIndex struct {
	oid    string
	schema string
	index  string
	table  string
}

// A concurrent cleanup may already have removed the index by the time this statement runs.
func (ix invalidIndex) dropStmt() string {
	return fmt.Sprintf("DROP INDEX CONCURRENTLY IF EXISTS %s.%s",
		complete.QuoteIdent(ix.schema, nil), complete.QuoteIdent(ix.index, nil))
}

func (ix invalidIndex) label() string {
	return fmt.Sprintf("%s.%s on %s", ix.schema, ix.index, ix.table)
}

func (r *REPL) detectInvalidIndexes(shard cluster.Shard) ([]invalidIndex, bool) {
	res, isErr := r.docQuery(shard, invalidIndexQuery)
	if res == nil {
		return nil, true
	}
	out := make([]invalidIndex, 0, len(res.Rows))
	for _, row := range res.Rows {
		out = append(out, invalidIndex{
			schema: cellStr(row, 0),
			index:  cellStr(row, 1),
			table:  cellStr(row, 2), oid: cellStr(row, 3),
		})
	}
	return out, isErr
}

// Diagnosis is read-only unless the operator explicitly requests cleanup.
func (r *REPL) doHeal(args []string) error {
	apply := false
	for _, a := range args {
		switch a {
		case "--apply":
			apply = true
		default:
			return fmt.Errorf("usage: \\heal [--apply]")
		}
	}
	if len(r.targets) == 0 {
		return fmt.Errorf("no shard selected")
	}
	if apply {
		return r.healApply()
	}
	return r.healDiagnose()
}

func (r *REPL) healDiagnose() error {
	r.output().Printf("%s scanning %d shard(s) [%s] for invalid indexes\n",
		sevColor("heal"), len(r.targets), r.targetLabel)
	found := 0
	incomplete := false
	for _, shard := range r.targets {
		if err := r.reachable(shard); err != nil {
			r.output().Printf("\n  [%s] unreachable: %v\n", shard.Label, oneLine(err.Error()))
			incomplete = true
			continue
		}
		ixs, errored := r.detectInvalidIndexes(shard)
		if errored {
			r.output().Printf("\n  [%s] could not check (query errored)\n", shard.Label)
			incomplete = true
			continue
		}
		if len(ixs) == 0 {
			continue
		}
		found += len(ixs)
		r.output().Printf("\n  [%s] %d invalid index(es):\n", shard.Label, len(ixs))
		for _, ix := range ixs {
			r.output().Printf("    - %s\n", ix.label())
			r.output().Printf("        %s;\n", ix.dropStmt())
		}
	}
	if incomplete {
		return fmt.Errorf("incomplete index scan")
	}
	if found == 0 {
		r.output().Println("no invalid indexes")
		return nil
	}
	r.output().Println(ui.Dim.Render("run \\heal --apply to drop them (requires \\write on)"))
	return nil
}

func (r *REPL) healApply() error {
	if !r.writeMode {
		return fmt.Errorf("\\heal --apply drops indexes — enable write mode first (\\write on)")
	}

	if r.prod && r.cfg.MigrationTimeout <= 0 {
		return fmt.Errorf("set migration_timeout before dropping indexes on PROD")
	}
	// Recheck each shard before cleanup.
	// The set of invalid indexes may have changed since diagnosis.
	perShard := make(map[string][]invalidIndex)
	var order []cluster.Shard
	total := 0
	for _, shard := range r.targets {
		if err := r.reachable(shard); err != nil {
			r.output().Printf("  [%s] unreachable: %v\n", shard.Label, oneLine(err.Error()))
			return fmt.Errorf("incomplete index scan; refusing to drop indexes")
		}
		ixs, errored := r.detectInvalidIndexes(shard)
		if errored {
			r.output().Printf("  [%s] could not check (query errored)\n", shard.Label)
			return fmt.Errorf("incomplete index scan; refusing to drop indexes")
		}
		if len(ixs) == 0 {
			continue
		}
		perShard[shard.Label] = ixs
		order = append(order, shard)
		total += len(ixs)
	}
	if total == 0 {
		r.output().Println("no invalid indexes")
		return nil
	}

	r.output().Printf("%s will DROP %d invalid index(es) across %d shard(s):\n",
		ui.Danger.Render("⚠ heal --apply"), total, len(order))
	for _, shard := range order {
		for _, ix := range perShard[shard.Label] {
			r.output().Printf("  [%s] %s;\n", shard.Label, ix.dropStmt())
		}
	}
	r.output().Println(ui.Dim.Render("  DROP INDEX CONCURRENTLY runs UNPROTECTED (outside any transaction; only the client migration_timeout applies)."))

	// Production cleanup requires its own confirmation.
	if r.prod {
		r.output().Printf("%s dropping indexes on PROD across %d shard(s) [%s] — this is irreversible.\n",
			ui.Danger.Render("⚠ PROD"), len(order), r.targetLabel)
		if strings.TrimSpace(r.readLine("Type 'drop' to proceed: ")) != "drop" {
			r.output().Println("cancelled")
			return nil
		}
	}

	ctx, cancel := interruptible()
	defer cancel()
	timeout := time.Duration(r.cfg.MigrationTimeout)

	var okShards, failShards []string
	for _, shard := range order {
		ixs := perShard[shard.Label]
		cctx, c2 := contextWithOptionalTimeout(ctx, timeout)
		var err error
		for _, ix := range ixs {
			current, failed := r.detectInvalidIndexes(shard)
			if failed || ix.oid == "" || !slices.Contains(current, ix) {
				err = fmt.Errorf("index %s changed, active or no longer verifiable", ix.label())
				break
			}
			if _, err = r.mgr.ExecOnce(cctx, shard, ix.dropStmt()); err != nil {
				break
			}
			r.resetCatalog()
		}
		c2()
		if err != nil {
			failShards = append(failShards, shard.Label)
			r.output().Printf("  [%s] error: %v\n", shard.Label, oneLine(err.Error()))
			continue
		}
		okShards = append(okShards, shard.Label)
		r.output().Printf("  [%s] dropped %d index(es)\n", shard.Label, len(ixs))
	}

	sort.Strings(okShards)
	sort.Strings(failShards)
	r.output().Printf("%s healed %d shard(s)", sevColor("heal"), len(okShards))
	if len(failShards) > 0 {
		r.output().Printf(", %d shard(s) had errors (%s)", len(failShards), strings.Join(failShards, ", "))
	}
	r.output().Println()
	if len(failShards) > 0 {
		return fmt.Errorf("index cleanup failed on %v", failShards)
	}
	return nil
}
