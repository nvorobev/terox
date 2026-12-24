package repl

import (
	"fmt"
	"sort"
	"strings"

	"terox/internal/catalog"
	"terox/internal/cluster"
	"terox/internal/ui"
)

var settingsOfInterest = []string{
	"work_mem", "maintenance_work_mem", "shared_buffers", "effective_cache_size",
	"random_page_cost", "seq_page_cost", "cpu_tuple_cost", "effective_io_concurrency",
	"max_parallel_workers_per_gather", "max_parallel_workers", "max_worker_processes",
	"jit", "jit_above_cost", "default_statistics_target", "from_collapse_limit",
	"join_collapse_limit", "max_wal_size", "checkpoint_completion_target",
	"autovacuum", "autovacuum_vacuum_scale_factor", "autovacuum_analyze_scale_factor",
	"statement_timeout", "lock_timeout", "idle_in_transaction_session_timeout",
}

func (r *REPL) doCompare(args []string) error {
	if len(r.targets) == 0 {
		return fmt.Errorf("no current storage selected")
	}
	if len(args) != 1 {
		return fmt.Errorf("usage: \\compare <service/storage>")
	}
	parts := strings.SplitN(args[0], "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("target must be service/storage, got %q", args[0])
	}
	svc, ok := r.cfg.Services[parts[0]]
	if !ok || svc == nil {
		return fmt.Errorf("unknown service %q", parts[0])
	}
	st, ok := svc.Storages[parts[1]]
	if !ok || st == nil {
		return fmt.Errorf("unknown or empty storage %q in service %q", parts[1], parts[0])
	}
	otherShards, err := cluster.Expand(st)
	if err != nil {
		return err
	}

	a := r.targets[0]
	b := otherShards[0]
	aName := r.service + "/" + r.storage + "(" + a.Label + ")"
	bName := args[0] + "(" + b.Label + ")"
	// Only one shard per side is compared. Make the sampling visible for larger selections.
	sample := ""
	if len(r.targets) > 1 || len(otherShards) > 1 {
		sample = ui.Dim.Render("  (first-shard sample; \\diff compares a table across all current shards)")
	}
	// A connection failure must not look like an empty schema.
	if err := r.reachable(a); err != nil {
		return fmt.Errorf("cannot read %s: %v", aName, oneLine(err.Error()))
	}
	if err := r.reachable(b); err != nil {
		return fmt.Errorf("cannot read %s: %v", bName, oneLine(err.Error()))
	}
	r.output().Printf("%s  %s ↔ %s%s\n", sevColor("compare"), aName, bName, sample)

	schemaA, schemaB := r.collectSchema(a), r.collectSchema(b)
	constraintsA, constraintsB := r.collectConstraints(a), r.collectConstraints(b)
	idxA, idxB := r.collectIndexes(a), r.collectIndexes(b)
	cfgA, cfgOKA := r.collectSettings(a)
	cfgB, cfgOKB := r.collectSettings(b)
	extA, extB := r.collectExtensions(a), r.collectExtensions(b)
	fnA, fnB := r.collectFunctions(a), r.collectFunctions(b)
	enA, enB := r.collectEnums(a), r.collectEnums(b)
	collA, collB := r.collectCollations(a), r.collectCollations(b)

	for _, section := range []struct {
		name               string
		missingA, missingB bool
	}{
		{"schema", schemaA == nil, schemaB == nil},
		{"constraints", constraintsA == nil, constraintsB == nil},
		{"indexes", idxA == nil, idxB == nil},
		{"extensions", extA == nil, extB == nil},
		{"functions", fnA == nil, fnB == nil},
		{"enums", enA == nil, enB == nil},
		{"collations", collA == nil, collB == nil},
	} {
		if section.missingA || section.missingB {
			target := aName
			if !section.missingA {
				target = bName
			}
			return fmt.Errorf("incomplete comparison: cannot read %s for %s", section.name, target)
		}
	}
	r.reportSchemaDiff(schemaA, schemaB)
	r.reportMapDiff("constraint differences", constraintsA, constraintsB, true)
	r.reportMapDiff("index differences", idxA, idxB, true)
	r.reportMapDiff("extension differences (name → version)", extA, extB, true)
	r.reportMapDiff("function differences (signature → volatility/security/body)", fnA, fnB, true)
	r.reportMapDiff("enum differences (type → labels)", enA, enB, true)
	r.reportMapDiff("collation differences (name → provider/locale)", collA, collB, true)
	r.reportSettingsDiff(cfgA, cfgB, cfgOKA && cfgOKB)
	return nil
}

func (r *REPL) collectFunctions(s cluster.Shard) map[string]string {
	out := map[string]string{}
	res, _ := r.docQuery(s, `SELECT n.nspname||'.'||p.proname||'('||pg_get_function_identity_arguments(p.oid)||')',
		CASE p.provolatile WHEN 'v' THEN 'volatile' WHEN 's' THEN 'stable' ELSE 'immutable' END
		|| CASE WHEN p.prosecdef THEN ' secdef' ELSE '' END
		|| ' -> ' || coalesce(pg_get_function_result(p.oid), '<procedure>')
		|| ' #' || substr(md5(coalesce(p.prosrc,'')), 1, 8)
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname NOT IN ('pg_catalog','information_schema')
		ORDER BY 1`)
	if res == nil {
		return nil
	}
	for _, row := range res.Rows {
		out[cellStr(row, 0)] = cellStr(row, 1)
	}
	return out
}

func (r *REPL) collectEnums(s cluster.Shard) map[string]string {
	out := map[string]string{}
	res, _ := r.docQuery(s, `SELECT n.nspname||'.'||t.typname,
		json_agg(e.enumlabel ORDER BY e.enumsortorder)::text
		FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid
		JOIN pg_namespace n ON n.oid = t.typnamespace
		WHERE n.nspname NOT IN ('pg_catalog','information_schema')
		GROUP BY 1 ORDER BY 1`)
	if res == nil {
		return nil
	}
	for _, row := range res.Rows {
		out[cellStr(row, 0)] = cellStr(row, 1)
	}
	return out
}

func (r *REPL) collectCollations(s cluster.Shard) map[string]string {
	out := map[string]string{}
	// Restrict the query to columns available across supported server versions.
	res, _ := r.docQuery(s, `SELECT n.nspname||'.'||c.collname,
		c.collprovider::text || ' ' || coalesce(c.collcollate,'') ||
		CASE WHEN coalesce(c.collctype,'') <> coalesce(c.collcollate,'') THEN '/'||coalesce(c.collctype,'') ELSE '' END
		FROM pg_collation c JOIN pg_namespace n ON n.oid = c.collnamespace
		WHERE n.nspname NOT IN ('pg_catalog','information_schema')
		ORDER BY 1`)
	if res == nil {
		return nil
	}
	for _, row := range res.Rows {
		out[cellStr(row, 0)] = cellStr(row, 1)
	}
	return out
}

func (r *REPL) collectSchema(s cluster.Shard) map[string]map[string]string {
	out := map[string]map[string]string{}
	res, _ := r.docQuery(s, `SELECT format('%I.%I',n.nspname,c.relname),a.attname,
 pg_catalog.format_type(a.atttypid,a.atttypmod) || `+catalog.ColumnCollation+` ||
 CASE WHEN a.attnotnull THEN ' NOT NULL' ELSE '' END ||
 CASE WHEN a.attidentity='a' THEN ' GENERATED ALWAYS AS IDENTITY'
 WHEN a.attidentity='d' THEN ' GENERATED BY DEFAULT AS IDENTITY'
 WHEN a.attgenerated<>'' THEN ' GENERATED '||pg_get_expr(d.adbin,d.adrelid)
 WHEN d.oid IS NOT NULL THEN ' DEFAULT '||pg_get_expr(d.adbin,d.adrelid) ELSE '' END
 || `+catalog.IdentityOptions+` || `+catalog.Persistence+`
 || format(' [position %s]',row_number() OVER (PARTITION BY c.oid ORDER BY a.attnum))
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid
 JOIN information_schema.columns visible ON visible.table_schema=n.nspname
  AND visible.table_name=c.relname AND visible.column_name=a.attname
 LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid=c.oid AND d.adnum=a.attnum
 WHERE c.relkind IN ('r','p','v','f') AND a.attnum>0 AND NOT a.attisdropped
 AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname !~ '^pg_(temp|toast)'`)
	if res == nil {
		return nil
	}
	for _, row := range res.Rows {
		table := cellStr(row, 0)
		if out[table] == nil {
			out[table] = map[string]string{}
		}
		out[table][cellStr(row, 1)] = cellStr(row, 2)
	}
	return out
}

func (r *REPL) collectConstraints(s cluster.Shard) map[string]string {
	res, _ := r.docQuery(s, `SELECT format('%I.%I.%I',n.nspname,c.relname,k.conname),pg_get_constraintdef(k.oid)
 FROM pg_catalog.pg_constraint k JOIN pg_catalog.pg_class c ON c.oid=k.conrelid
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname !~ '^pg_(temp|toast)'
 AND EXISTS (SELECT FROM information_schema.columns visible
  WHERE visible.table_schema=n.nspname AND visible.table_name=c.relname)`)
	if res == nil {
		return nil
	}
	out := map[string]string{}
	for _, row := range res.Rows {
		out[cellStr(row, 0)] = cellStr(row, 1)
	}
	return out
}

func (r *REPL) collectIndexes(s cluster.Shard) map[string]string {
	out := map[string]string{}
	res, _ := r.docQuery(s, `SELECT format('%I.%I',n.nspname,c.relname),
 pg_get_indexdef(i.indexrelid) || `+catalog.IndexState+`
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname !~ '^pg_(temp|toast)'`)
	if res == nil {
		return nil
	}
	for _, row := range res.Rows {
		// Include the schema to distinguish identically named indexes.
		out[cellStr(row, 0)] = cellStr(row, 1)
	}
	return out
}

func (r *REPL) collectExtensions(s cluster.Shard) map[string]string {
	out := map[string]string{}
	res, _ := r.docQuery(s, `SELECT extname, extversion FROM pg_extension ORDER BY extname`)
	if res == nil {
		return nil
	}
	for _, row := range res.Rows {
		out[cellStr(row, 0)] = cellStr(row, 1)
	}
	return out
}

func (r *REPL) collectSettings(s cluster.Shard) (map[string]string, bool) {
	out := map[string]string{}
	quoted := make([]string, len(settingsOfInterest))
	for i, n := range settingsOfInterest {
		quoted[i] = "'" + n + "'"
	}
	// PostgreSQL units can include a multiplier, e.g. 8kB per page.
	sql := `SELECT name, CASE
		WHEN unit ~ '^[0-9]' THEN pg_size_pretty(setting::bigint * pg_size_bytes(unit))
		WHEN unit = ANY('{kB,MB,GB,TB}') THEN pg_size_pretty(pg_size_bytes(setting || unit))
		WHEN coalesce(unit,'') = '' THEN setting
		ELSE setting || unit END
		FROM pg_settings WHERE name IN (` + strings.Join(quoted, ",") + ")"
	res, _ := r.docQuery(s, sql)
	if res == nil {
		return out, false
	}
	for _, row := range res.Rows {
		out[cellStr(row, 0)] = cellStr(row, 1)
	}
	return out, true
}

func (r *REPL) reportSchemaDiff(a, b map[string]map[string]string) {
	var lines []string
	tables := unionKeys2(a, b)
	for _, t := range tables {
		ca, oka := a[t]
		cb, okb := b[t]
		switch {
		case oka && !okb:
			lines = append(lines, fmt.Sprintf("table %s: only in A", t))
		case !oka && okb:
			lines = append(lines, fmt.Sprintf("table %s: only in B", t))
		default:
			for _, col := range unionKeys(ca, cb) {
				va, oka := ca[col]
				vb, okb := cb[col]
				switch {
				case oka && !okb:
					lines = append(lines, fmt.Sprintf("%s.%s: only in A (%s)", t, col, va))
				case !oka && okb:
					lines = append(lines, fmt.Sprintf("%s.%s: only in B (%s)", t, col, vb))
				case va != vb:
					lines = append(lines, fmt.Sprintf("%s.%s: A %s / B %s", t, col, va, vb))
				}
			}
		}
	}
	printDiffSection(r, "schema differences", lines)
}

func (r *REPL) reportMapDiff(title string, a, b map[string]string, defAware bool) {
	var lines []string
	for _, k := range unionKeys(a, b) {
		va, oka := a[k]
		vb, okb := b[k]
		switch {
		case oka && !okb:
			lines = append(lines, fmt.Sprintf("%s: only in A", k))
		case !oka && okb:
			lines = append(lines, fmt.Sprintf("%s: only in B", k))
		case defAware && va != vb:
			if len(va) <= 60 && len(vb) <= 60 || strings.Contains(va, "/* INVALID */") || strings.Contains(vb, "/* INVALID */") {
				lines = append(lines, fmt.Sprintf("%s: %s ↔ %s", k, va, vb))
			} else {
				lines = append(lines, fmt.Sprintf("%s: definition differs", k))
			}
		}
	}
	printDiffSection(r, title, lines)
}

func (r *REPL) reportSettingsDiff(a, b map[string]string, available bool) {
	// Unavailable settings are not evidence of configuration drift.
	if !available {
		r.output().Println("config differences: unavailable (could not read pg_settings on one or both sides)")
		return
	}
	var lines []string
	for _, n := range settingsOfInterest {
		va, oka := a[n]
		vb, okb := b[n]
		switch {
		case oka && !okb:
			lines = append(lines, fmt.Sprintf("%s: only in A (%s)", n, va))
		case !oka && okb:
			lines = append(lines, fmt.Sprintf("%s: only in B (%s)", n, vb))
		case oka && okb && va != vb:
			lines = append(lines, fmt.Sprintf("%s: A %s / B %s", n, va, vb))
		}
	}
	printDiffSection(r, "config differences", lines)
}

func printDiffSection(r *REPL, title string, lines []string) {
	if len(lines) == 0 {
		r.output().Printf("%s: none\n", title)
		return
	}
	r.output().Printf("%s (%d):\n", title, len(lines))
	limit := 30
	for i, l := range lines {
		if i >= limit {
			r.output().Printf("  … and %d more\n", len(lines)-limit)
			break
		}
		r.output().Printf("  %s\n", l)
	}
}

func unionKeys(a, b map[string]string) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func unionKeys2(a, b map[string]map[string]string) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
