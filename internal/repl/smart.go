package repl

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"terox/internal/catalog"
	"terox/internal/cluster"
	"terox/internal/complete"
	"terox/internal/db"
	"terox/internal/render"
	"terox/internal/sqlsplit"
)

func (r *REPL) fanoutRead(sql string) []db.ShardResult {
	return r.fanout(r.targets, sql, true, time.Duration(r.cfg.QueryTimeout))
}

// Return the current snapshot without blocking the editor on network I/O.
func (r *REPL) completeCatalog() *complete.Catalog {
	r.catalogMu.Lock()
	c := r.catalog
	r.catalogMu.Unlock()
	r.kickCatalog()
	return c
}

// Start at most one background load for the current catalog generation.
func (r *REPL) kickCatalog() {
	r.catalogMu.Lock()
	if r.catalog != nil || r.catalogLoading || len(r.targets) == 0 ||
		(!r.catalogAttempt.IsZero() && time.Since(r.catalogAttempt) < 3*time.Second) {
		r.catalogMu.Unlock()
		return
	}
	r.catalogLoading = true
	// Throttle retries so an unavailable catalog does not trigger a query per keystroke.
	r.catalogAttempt = time.Now()
	epoch := r.catalogEpoch
	targets := append([]cluster.Shard(nil), r.targets...)
	mgr, conc := r.mgr, r.cfg.ProbeConcurrency(len(r.targets))
	r.catalogMu.Unlock()

	go func() {
		cat, err := buildCatalog(mgr, targets, conc)
		if cat != nil {
			// Build lookup tables before publication so
			// concurrent readers never initialize them.
			cat.Index()
		}
		r.catalogMu.Lock()
		if epoch == r.catalogEpoch {
			r.catalog = cat
			r.catalogErr = err
			r.catalogLoading = false
			if cat != nil {
				r.catalogNotice = degradedNotice(cat.Segments)
			}
		}
		r.catalogMu.Unlock()
	}()
}

// Invalidate outstanding loads as well as cached results when the connection changes.
func (r *REPL) resetCatalog() {
	r.catalogMu.Lock()
	r.catalog = nil
	r.catalogLoading = false
	r.catalogEpoch++
	r.catalogAttempt = time.Time{}
	r.catalogErr = nil
	r.catalogNotice = ""
	r.colFetching = nil
	r.pkCache = nil
	r.pkFetching = nil
	r.serverVer = 0
	r.catalogMu.Unlock()
}

func (r *REPL) loadColumns(cat *complete.Catalog, targets []cluster.Shard, conc int, ref complete.RelRef) {
	cols, cov := fetchColumns(r.mgr, targets, conc, ref.Schema, ref.Name)
	r.catalogMu.Lock()
	if r.catalog == cat {
		cat.SetColumnsWithCoverage(ref.Schema, ref.Name, cols, cov)
	}
	r.catalogMu.Unlock()
}

// Inline suggestions must not wait for a network round trip.
func (r *REPL) loadColumnsAsync(cat *complete.Catalog, targets []cluster.Shard, conc int, ref complete.RelRef) {
	key := ref.Schema + "\x00" + ref.Name
	r.catalogMu.Lock()
	if cat != r.catalog || r.colFetching[key] {
		r.catalogMu.Unlock()
		return
	}
	if r.colFetching == nil {
		r.colFetching = map[string]bool{}
	}
	r.colFetching[key] = true
	r.catalogMu.Unlock()

	go func() {
		cols, cov := fetchColumns(r.mgr, targets, conc, ref.Schema, ref.Name)
		r.catalogMu.Lock()
		// Ignore late responses from the previous connection.
		if r.catalog == cat {
			cat.SetColumnsWithCoverage(ref.Schema, ref.Name, cols, cov)
			delete(r.colFetching, key)
		}
		r.catalogMu.Unlock()
	}()
}

type catSummary struct {
	ready                                  bool
	loading                                bool
	err                                    error
	relations, columns, functions, schemas int
	extensions, enums                      int
	searchPath                             []string
	shards                                 int
	coverage                               bool
	segments                               map[string]complete.LoadState
}

func (r *REPL) catalogStatus() catSummary {
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	s := catSummary{loading: r.catalogLoading, err: r.catalogErr}
	if c := r.catalog; c != nil {
		s.ready = true
		s.relations, s.columns = len(c.Relations), len(c.Columns)
		s.functions, s.schemas = len(c.Functions), len(c.Schemas)
		s.extensions, s.enums = len(c.Extensions), len(c.Enums)
		s.searchPath = append([]string(nil), c.SearchPath...)
		s.shards, s.coverage = c.Shards, c.Coverage != nil
		if len(c.Segments) > 0 {
			s.segments = make(map[string]complete.LoadState, len(c.Segments))
			for k, v := range c.Segments {
				s.segments[k] = v
			}
		}
	}
	return s
}

func segmentIssues(segs map[string]complete.LoadState) []string {
	var out []string
	for name, st := range segs {
		if st.Status == complete.StatusLoaded || st.Status == complete.StatusPending {
			continue
		}
		line := name + ": " + st.Status.String()
		if st.ShardsN > 0 && st.Status == complete.StatusPartial {
			line += fmt.Sprintf(" [%d/%d]", st.ShardsOK, st.ShardsN)
		}
		if st.Error != "" {
			line += " (" + st.Error + ")"
		}
		out = append(out, line)
	}
	sort.Strings(out)
	return out
}

func degradedNotice(segs map[string]complete.LoadState) string {
	type seg struct{ name, status, reason string }
	var bad []seg
	for name, st := range segs {
		if st.Status == complete.StatusLoaded || st.Status == complete.StatusPending {
			continue
		}
		bad = append(bad, seg{name, st.Status.String(), st.Error})
	}
	if len(bad) == 0 {
		return ""
	}
	sort.Slice(bad, func(i, j int) bool { return bad[i].name < bad[j].name })
	parts := make([]string, len(bad))
	for i, b := range bad {
		parts[i] = b.name + " " + b.status
	}
	reason := ""
	for _, b := range bad {
		if b.reason != "" {
			reason = " (" + b.reason + ")"
			break
		}
	}
	return "completion is degraded: " + strings.Join(parts, ", ") + reason + " — \\completion status for details"
}

// Consume the pending notice only once.
func (r *REPL) takeCatalogNotice() string {
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	n := r.catalogNotice
	r.catalogNotice = ""
	return n
}

func (r *REPL) doCompletion(args []string) error {
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "reload":
			if len(args) > 1 {
				return fmt.Errorf("usage: \\completion reload")
			}
			r.resetCatalog()
			r.kickCatalog()
			r.output().Println("completion: catalog reload started in the background")
			return nil
		case "system":
			if len(args) > 1 {
				on, err := parseOnOff(args[1:], r.showSystemCatalog)
				if err != nil {
					return fmt.Errorf("completion system: %w", err)
				}
				r.showSystemCatalog = on
			} else {
				r.showSystemCatalog = !r.showSystemCatalog
			}
			r.output().Printf("completion: system catalog objects %s\n", onOff(r.showSystemCatalog))
			return nil
		case "status":
			if len(args) > 1 {
				return fmt.Errorf("usage: \\completion status")
			}
		default:
			return fmt.Errorf("unknown \\completion subcommand %q (try: status, reload, system [on|off])", args[0])
		}
	}
	s := r.catalogStatus()
	switch {
	case s.ready:
		issues := segmentIssues(s.segments)
		state := "ready"
		if len(issues) > 0 {
			state = "ready (partial)"
		}
		r.output().Printf("completion: %s — %d relations, %d columns, %d functions, %d schemas, %d extensions, %d enums (search_path %s)\n",
			state, s.relations, s.columns, s.functions, s.schemas, s.extensions, s.enums, strings.Join(s.searchPath, ", "))
		for _, p := range issues {
			r.output().Printf("  %s\n", p)
		}
		if s.shards > 1 {
			covered := "no"
			if s.coverage {
				covered = "yes"
			}
			r.output().Printf("  shards=%d, per-object coverage probed: %s\n", s.shards, covered)
		}
	case s.loading:
		r.output().Println("completion: loading in the background…")
	case s.err != nil:
		r.output().Printf("completion: last load failed — %v (retries automatically)\n", s.err)
		r.output().Println("  use \\completion reload to retry now")
	default:
		r.output().Println("completion: not loaded yet (press Tab or run a query)")
	}
	return nil
}

// Build a snapshot incrementally so missing privileges
// on one catalog do not disable all completion.
func buildCatalog(mgr *db.Manager, targets []cluster.Shard, conc int) (*complete.Catalog, error) {
	if len(targets) == 0 {
		return nil, fmt.Errorf("no shards selected")
	}
	segs := map[string]complete.LoadState{}
	qseg := func(name, sql string) [][]any {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		res, err := mgr.Exec(ctx, targets[0], sql, true)
		segs[name] = segState(err)
		if err != nil || res == nil {
			return nil
		}
		return res.Rows
	}

	cat := &complete.Catalog{Shards: len(targets), Reserved: map[string]bool{}}

	rels := qseg("relations", `SELECT n.nspname, c.relname, c.relkind::text
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind = ANY('{r,v,m,p,i,S,f}') ORDER BY 1, 2`)
	if len(rels) == 0 {
		return nil, fmt.Errorf("catalog query failed (unreachable, timeout, or insufficient privileges)")
	}
	// Include schema names to distinguish relations with identical names.
	relSeen := make(map[string]bool, len(rels))
	for _, row := range rels {
		if len(row) < 3 {
			continue
		}
		schema, name := str(row[0]), str(row[1])
		relSeen[schema+"\x00"+name] = true
		cat.Relations = append(cat.Relations, complete.Relation{
			Schema: schema, Name: name, Kind: str(row[2])})
	}
	for _, row := range qseg("schemas", `SELECT nspname FROM pg_namespace ORDER BY 1`) {
		cat.Schemas = append(cat.Schemas, str(row[0]))
	}
	for _, row := range qseg("search_path", `SELECT s FROM unnest(current_schemas(true)) s`) {
		cat.SearchPath = append(cat.SearchPath, str(row[0]))
	}
	for _, row := range qseg("keywords", `SELECT word, catcode::text FROM pg_get_keywords()`) {
		w := str(row[0])
		cat.Keywords = append(cat.Keywords, w)
		if cc := str(row[1]); cc == "R" || cc == "T" {
			cat.Reserved[w] = true
		}
	}
	for _, row := range qseg("extensions", `SELECT extname FROM pg_extension ORDER BY 1`) {
		cat.Extensions = append(cat.Extensions, str(row[0]))
	}
	for _, row := range qseg("enums", `SELECT n.nspname, t.typname FROM pg_type t
		JOIN pg_namespace n ON n.oid = t.typnamespace
		WHERE t.typtype = 'e' ORDER BY 1, 2`) {
		if len(row) < 2 {
			continue
		}
		cat.Enums = append(cat.Enums, str(row[0])+"."+str(row[1]))
	}

	// Fetch columns on demand rather than loading every table at startup.
	for _, row := range qseg("functions", `SELECT DISTINCT ON (n.nspname, p.proname)
		n.nspname, p.proname, pg_get_function_arguments(p.oid), (p.pronargs - p.pronargdefaults)::int, p.prokind::text, p.proretset
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE p.prokind IN ('f','a','w')
		  AND p.prorettype <> ALL (ARRAY['internal','cstring','trigger','event_trigger',
		      'language_handler','fdw_handler','index_am_handler','tsm_handler','table_am_handler']::regtype[])
		  AND NOT (p.proargtypes::oid[] && ARRAY['internal','cstring']::regtype[]::oid[])
		  AND NOT EXISTS (SELECT 1 FROM pg_operator o WHERE p.oid IN (o.oprcode, o.oprrest, o.oprjoin))
		  AND NOT EXISTS (SELECT 1 FROM pg_cast ca WHERE ca.castfunc = p.oid)
		  AND NOT EXISTS (SELECT 1 FROM pg_aggregate a WHERE p.oid IN
		      (a.aggtransfn, a.aggfinalfn, a.aggcombinefn, a.aggserialfn, a.aggdeserialfn,
		       a.aggmtransfn, a.aggminvtransfn, a.aggmfinalfn))
		  AND NOT EXISTS (SELECT 1 FROM pg_type t WHERE p.oid IN
		      (t.typsend, t.typreceive, t.typinput, t.typoutput, t.typmodin, t.typmodout, t.typanalyze))
		ORDER BY n.nspname, p.proname, p.pronargs`) {
		if len(row) < 6 {
			continue
		}
		name := str(row[1])
		cat.Functions = append(cat.Functions, complete.Function{
			Schema: str(row[0]), Name: name, Signature: "(" + str(row[2]) + ")",
			MinArgs: int(asInt64(row[3])), Kind: str(row[4]), NoParen: noParenFuncs[name],
			RetSet: str(row[5]) == "true"})
	}

	// Merge relations from every shard so a table absent from the first shard is still
	// discoverable. Column coverage is loaded on demand.
	if len(targets) > 1 {
		cat.Coverage = map[string]int{}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		coverageOK := 0
		for _, sr := range mgr.Fanout(ctx, targets,
			`SELECT n.nspname, c.relname, c.relkind::text FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind = ANY('{r,v,m,p,f}')`,
			true, conc, 8*time.Second) {
			if sr.Err != nil || sr.Result == nil {
				continue
			}
			coverageOK++
			for _, row := range sr.Result.Rows {
				if len(row) < 2 || row[0] == nil || row[1] == nil {
					continue
				}
				schema, name := str(row[0]), str(row[1])
				cat.Coverage[complete.RelationCoverageKey(schema, name)]++
				if key := schema + "\x00" + name; !relSeen[key] {
					relSeen[key] = true
					kind := "r"
					if len(row) > 2 && row[2] != nil {
						kind = str(row[2])
					}
					cat.Relations = append(cat.Relations, complete.Relation{
						Schema: schema, Name: name, Kind: kind})
				}
			}
		}
		// Sort after merging so shard response order cannot change the completion menu.
		sort.Slice(cat.Relations, func(i, j int) bool {
			if cat.Relations[i].Schema != cat.Relations[j].Schema {
				return cat.Relations[i].Schema < cat.Relations[j].Schema
			}
			return cat.Relations[i].Name < cat.Relations[j].Name
		})
		segs["coverage"] = coverageSegState(coverageOK, len(targets))
	}
	cat.Segments = segs
	return cat, nil
}

func segState(err error) complete.LoadState {
	st := complete.LoadState{LoadedAt: time.Now()}
	if err == nil {
		st.Status = complete.StatusLoaded
		return st
	}
	info := db.ClassifyError(err)
	st.Error = oneLine(info.Message)
	switch {
	case info.SQLState == "42501":
		st.Status, st.Error = complete.StatusForbidden, "permission denied"
	case info.Kind == "timeout" || info.SQLState == "57014":
		st.Status = complete.StatusTimeout
	default:
		st.Status = complete.StatusFailed
	}
	return st
}

func coverageSegState(ok, total int) complete.LoadState {
	st := complete.LoadState{LoadedAt: time.Now(), ShardsOK: ok, ShardsN: total}
	switch {
	case ok == 0:
		st.Status = complete.StatusFailed
		st.Error = "no shard answered the coverage probe"
	case ok < total:
		st.Status = complete.StatusPartial
	default:
		st.Status = complete.StatusLoaded
	}
	return st
}

func fetchColumns(mgr *db.Manager, targets []cluster.Shard, conc int, schema, relation string) ([]complete.Column, map[string]int) {
	if len(targets) == 0 {
		return nil, nil
	}
	sql := `SELECT column_name, data_type FROM information_schema.columns
		WHERE table_schema = ` + sqlLiteral(schema) + ` AND table_name = ` + sqlLiteral(relation) + `
		ORDER BY ordinal_position`

	if len(targets) == 1 {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		res, err := mgr.Exec(ctx, targets[0], sql, true)
		if err != nil || res == nil {
			return nil, nil
		}
		var cols []complete.Column
		for _, row := range res.Rows {
			if len(row) >= 2 && row[0] != nil {
				cols = append(cols, complete.Column{Schema: schema, Relation: relation, Name: str(row[0]), Type: str(row[1])})
			}
		}
		return cols, nil
	}

	// Use the first available type information but measure coverage across all shards.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cov := map[string]int{}
	typeOf := map[string]string{}
	var order []string
	for _, sr := range mgr.Fanout(ctx, targets, sql, true, conc, 8*time.Second) {
		if sr.Err != nil || sr.Result == nil {
			continue
		}
		for _, row := range sr.Result.Rows {
			if len(row) < 2 || row[0] == nil {
				continue
			}
			name := str(row[0])
			cov[complete.ColumnCoverageKey(schema, relation, name)]++
			if _, seen := typeOf[name]; !seen {
				typeOf[name] = str(row[1])
				order = append(order, name)
			}
		}
	}
	cols := make([]complete.Column, 0, len(order))
	for _, name := range order {
		cols = append(cols, complete.Column{Schema: schema, Relation: relation, Name: name, Type: typeOf[name]})
	}
	return cols, cov
}

// Preserve column order for composite primary keys.
func fetchPrimaryKey(mgr *db.Manager, target cluster.Shard, schema, relation string) []string {
	ref := complete.QuoteIdent(relation, nil)
	if schema != "" {
		ref = complete.QuoteIdent(schema, nil) + "." + ref
	}
	sql := `SELECT a.attname FROM pg_index i
		JOIN LATERAL unnest(i.indkey) WITH ORDINALITY k(num, ord) ON k.ord <= i.indnkeyatts
  JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.num
		WHERE i.indrelid = ` + sqlLiteral(ref) + `::regclass AND i.indisprimary
		ORDER BY k.ord`
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	res, err := mgr.Exec(ctx, target, sql, true)
	if err != nil || res == nil {
		return nil
	}
	var out []string
	for _, row := range res.Rows {
		if len(row) > 0 && row[0] != nil {
			out = append(out, str(row[0]))
		}
	}
	return out
}

func (r *REPL) pkColumns(schema, relation string) (cols []string, ready bool) {
	key := schema + "\x00" + relation
	r.catalogMu.Lock()
	if c, ok := r.pkCache[key]; ok {
		r.catalogMu.Unlock()
		return c, true
	}
	if r.pkFetching[key] || len(r.targets) == 0 {
		r.catalogMu.Unlock()
		return nil, false
	}
	if r.pkFetching == nil {
		r.pkFetching = map[string]bool{}
	}
	r.pkFetching[key] = true
	mgr, target, epoch := r.mgr, r.targets[0], r.catalogEpoch
	r.catalogMu.Unlock()

	go func() {
		pk := fetchPrimaryKey(mgr, target, schema, relation)
		r.catalogMu.Lock()
		if epoch == r.catalogEpoch {
			if r.pkCache == nil {
				r.pkCache = map[string][]string{}
			}
			r.pkCache[key] = pk
			delete(r.pkFetching, key)
		}
		r.catalogMu.Unlock()
	}()
	return nil, false
}

func (r *REPL) primaryKeyColumns(schema, relation string) []string {
	key := schema + "\x00" + relation
	r.catalogMu.Lock()
	if c, ok := r.pkCache[key]; ok {
		r.catalogMu.Unlock()
		return c
	}
	r.catalogMu.Unlock()
	if len(r.targets) == 0 {
		return nil
	}
	pk := fetchPrimaryKey(r.mgr, r.targets[0], schema, relation)
	r.catalogMu.Lock()
	if r.pkCache == nil {
		r.pkCache = map[string][]string{}
	}
	r.pkCache[key] = pk
	r.catalogMu.Unlock()
	return pk
}

type pkeyShorthand struct {
	schema, table, col string // Unquoted name for catalog lookup.
	tableTok           string // Quoted SQL reference.
	op, val            string
	cond               string
}

var (
	simpleNumRe = regexp.MustCompile(`^[+-]?\d+(\.\d+)?$`)
	simpleStrRe = regexp.MustCompile(`^'([^']|'')*'$`)
)

// Accept one literal only. Expressions belong in an explicit predicate.
func isSimpleKeyValue(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return false
	}
	if simpleNumRe.MatchString(v) || simpleStrRe.MatchString(v) {
		return true
	}
	switch strings.ToLower(v) {
	case "true", "false", "null":
		return true
	}
	return false
}

func parsePkeyShorthand(args []string) (pkeyShorthand, bool) {
	var sh pkeyShorthand
	if len(args) == 0 {
		return sh, false
	}
	joined := strings.TrimSpace(strings.Join(args, " "))
	opIdx := strings.IndexAny(joined, "=<>!~")
	if opIdx <= 0 {
		return sh, false
	}
	parts, err := splitQualified(strings.TrimSpace(joined[:opIdx]))
	if err != nil || len(parts) < 2 {
		return sh, false
	}
	opEnd := opIdx
	for opEnd < len(joined) && strings.IndexByte("=<>!~", joined[opEnd]) >= 0 {
		opEnd++
	}
	sh.op = joined[opIdx:opEnd]
	sh.val = strings.TrimSpace(joined[opEnd:])
	sh.col = parts[len(parts)-1]
	tp := parts[:len(parts)-1]
	switch len(tp) {
	case 1:
		sh.table = tp[0]
		sh.tableTok = complete.QuoteIdent(tp[0], nil)
	case 2:
		sh.schema, sh.table = tp[0], tp[1]
		sh.tableTok = complete.QuoteIdent(tp[0], nil) + "." + complete.QuoteIdent(tp[1], nil)
	default:
		return sh, false
	}
	sh.cond = complete.QuoteIdent(sh.col, nil) + sh.op + sh.val
	return sh, true
}

func (r *REPL) countArgs(raw string) ([]string, error) {
	body := strings.TrimSpace(rawTail(raw, 1))
	if body == "" {
		return nil, fmt.Errorf("table name required")
	}
	if _, ok := parsePkeyShorthand([]string{body}); ok {
		return r.resolvePkeyShorthand([]string{body})
	}
	quoted := false
	for i, ch := range body {
		if ch == '"' {
			quoted = !quoted
		}
		if !quoted && unicode.IsSpace(ch) {
			table, where := body[:i], strings.TrimSpace(body[i:])
			if simpleNumRe.MatchString(where) && !strings.Contains(where, ".") {
				// A bare integer in the quick search field means the sole primary key.
				// Never guess a column for a composite key or an unavailable table.
				parts, err := splitQualified(table)
				if err != nil || len(parts) < 1 || len(parts) > 2 {
					return nil, fmt.Errorf("invalid table name %q", table)
				}
				schema := ""
				if len(parts) == 2 {
					schema = parts[0]
				}
				pk := r.primaryKeyColumns(schema, parts[len(parts)-1])
				if len(pk) != 1 {
					return nil, fmt.Errorf("lookup by ID requires a single-column primary key; specify a condition for %s", table)
				}
				where = complete.QuoteIdent(pk[0], nil) + " = " + where
			}
			return []string{table, where}, nil
		}
	}
	return r.resolvePkeyShorthand([]string{body})
}

func (r *REPL) resolvePkeyShorthand(args []string) ([]string, error) {
	sh, ok := parsePkeyShorthand(args)
	if !ok {
		// A bare schema.table.column is usually an unfinished key lookup,
		// not a three-part table name.
		if len(args) == 1 {
			if parts, err := splitQualified(args[0]); err == nil && len(parts) >= 3 {
				return nil, fmt.Errorf("provide a primary key value: %s.<pkey>=<value>",
					strings.Join(parts[:len(parts)-1], "."))
			}
		}
		return args, nil
	}
	pk := r.primaryKeyColumns(sh.schema, sh.table)
	if len(pk) == 0 {
		return nil, fmt.Errorf("cannot look up rows by key: %s has no primary key or is inaccessible", sh.tableTok)
	}
	if !containsFold(pk, sh.col) {
		return nil, fmt.Errorf("key lookup on %s requires a primary key column (%s), got %q",
			sh.tableTok, strings.Join(pk, ", "), sh.col)
	}
	// Reject expressions here rather than splicing unchecked SQL into the key predicate.
	if !isSimpleKeyValue(sh.val) {
		return nil, fmt.Errorf("key lookup requires a single literal (number, quoted string, true, false or null); for expressions use \\find %s <where>",
			sh.tableTok)
	}
	return []string{sh.tableTok, sh.cond}, nil
}

func containsFold(ss []string, s string) bool {
	for _, x := range ss {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func str(v any) string {
	if raw, ok := v.(json.RawMessage); ok {
		return string(raw)
	}
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", v)
}

func (r *REPL) serverVersion() int {
	r.catalogMu.Lock()
	if r.serverVer != 0 || len(r.targets) == 0 {
		v := r.serverVer
		r.catalogMu.Unlock()
		return v
	}
	target := r.targets[0]
	r.catalogMu.Unlock()
	// Hold catalogMu only for in-memory state, never across a network request.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ver := 0
	if res, err := r.mgr.Exec(ctx, target, `SELECT current_setting('server_version_num')::int`, true); err == nil && res != nil && len(res.Rows) > 0 && len(res.Rows[0]) > 0 {
		ver = int(asInt64(res.Rows[0][0]))
	}
	r.catalogMu.Lock()
	defer r.catalogMu.Unlock()
	// Another worker may have filled the cache while the query was running.
	if r.serverVer == 0 && ver != 0 {
		r.serverVer = ver
	}
	return r.serverVer
}

// SQL special forms such as current_user must not be followed by parentheses.
var noParenFuncs = map[string]bool{
	"current_catalog": true, "current_date": true, "current_role": true,
	"current_schema": true, "current_time": true, "current_timestamp": true,
	"current_user": true, "localtime": true, "localtimestamp": true,
	"session_user": true, "user": true, "system_user": true,
}

func funcToken(name string, minArgs int64) string {
	if noParenFuncs[name] {
		return name
	}
	if minArgs == 0 {
		return name + "()"
	}
	return name + "("
}

func asInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		return int64(n)
	case int16: // pgx decodes smallint, including pg_proc.pronargs, as int16.
		return int64(n)
	case int:
		return int64(n)
	default:
		return 0
	}
}

func asFloat64(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int64, int32, int16, int:
		return float64(asInt64(v))
	default:
		return 0
	}
}

func stripLeadingWhere(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 6 && strings.EqualFold(s[:5], "where") && strings.ContainsAny(s[5:6], " \t\r\n(") {
		return strings.TrimSpace(s[5:])
	}
	return s
}

var plainIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*$`)

func splitQualified(tok string) ([]string, error) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return nil, fmt.Errorf("empty table name")
	}
	var parts []string
	i := 0
	for i < len(tok) {
		if tok[i] == '"' {
			j := i + 1
			var sb strings.Builder
			for j < len(tok) {
				if tok[j] == '"' {
					if j+1 < len(tok) && tok[j+1] == '"' {
						sb.WriteByte('"')
						j += 2
						continue
					}
					break
				}
				sb.WriteByte(tok[j])
				j++
			}
			if j >= len(tok) || tok[j] != '"' {
				return nil, fmt.Errorf("unterminated quoted identifier in %q", tok)
			}
			if sb.Len() == 0 {
				return nil, fmt.Errorf("empty quoted identifier in %q", tok)
			}
			parts = append(parts, sb.String())
			i = j + 1
		} else {
			j := i
			for j < len(tok) && tok[j] != '.' {
				j++
			}
			seg := tok[i:j]
			if !plainIdentRe.MatchString(seg) {
				return nil, fmt.Errorf("invalid identifier %q (use a plain or \"quoted\" name)", seg)
			}
			parts = append(parts, seg)
			i = j
		}
		if i < len(tok) {
			if tok[i] != '.' {
				return nil, fmt.Errorf("invalid table name %q", tok)
			}
			i++
			if i >= len(tok) {
				return nil, fmt.Errorf("trailing '.' in %q", tok)
			}
		}
	}
	return parts, nil
}

func parseTableArg(tok string) (string, error) {
	parts, err := splitQualified(tok)
	if err != nil {
		return "", err
	}
	switch len(parts) {
	case 1:
		return complete.QuoteIdent(parts[0], nil), nil
	case 2:
		return complete.QuoteIdent(parts[0], nil) + "." + complete.QuoteIdent(parts[1], nil), nil
	default:
		return "", fmt.Errorf("table must be [schema.]name, got %q", tok)
	}
}

func (r *REPL) buildCountQuery(args []string) (string, error) {
	table, err := parseTableArg(args[0])
	if err != nil {
		return "", err
	}
	q := "SELECT count(*) AS count FROM " + table
	if where := stripLeadingWhere(strings.Join(args[1:], " ")); where != "" {
		if strings.Contains(sqlsplit.Mask(where), ";") {
			return "", fmt.Errorf("condition must be a single boolean expression (no ';')")
		}
		q += " WHERE (" + where + "\n)" // Keep the closing parenthesis outside any trailing line comment.
	}
	return q, nil
}

func shardCount(sr db.ShardResult) (int64, error) {
	if sr.Err != nil {
		return 0, sr.Err
	}
	if sr.Result == nil || len(sr.Result.Rows) != 1 || len(sr.Result.Rows[0]) != 1 {
		return 0, fmt.Errorf("expected exactly one count")
	}
	return asInt64(sr.Result.Rows[0][0]), nil
}

func (r *REPL) doCount(args []string, raw string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: \\count <table> [where ...]")
	}
	args, err := r.countArgs(raw)
	if err != nil {
		return err
	}
	q, err := r.buildCountQuery(args)
	if err != nil {
		return err
	}
	if r.mgr != nil {
		defer r.mgr.ScopedReadTimeout(r.stmtTimeout)()
	}
	results := r.fanoutRead(q)

	var rows [][]string
	var total int64
	fails := 0
	var firstError error
	for _, sr := range results {
		cnt, err := shardCount(sr)
		if err != nil {
			fails++
			if firstError == nil {
				firstError = fmt.Errorf("%s: %w", sr.Shard.LabelDB(), err)
			}
			rows = append(rows, []string{sr.Shard.LabelDB(), "ERR: " + oneLine(err.Error())})
			continue
		}
		total += cnt
		rows = append(rows, []string{sr.Shard.LabelDB(), fmt.Sprintf("%d", cnt)})
	}
	footer := fmt.Sprintf("TOTAL: %d across %d shard(s)", total, len(results)-fails)
	if fails > 0 {
		footer += fmt.Sprintf(" (%d failed)", fails)
	}
	render.Table(r.out, []string{"shard", "count"}, rows, footer)
	if fails > 0 {
		return fmt.Errorf("incomplete count: %d of %d shards failed; %w", fails, len(results), firstError)
	}
	return nil
}

// Switch shards only after a complete search with exactly one matching shard.
func (r *REPL) doLocate(args []string, raw string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: \\locate <table> [where ...]")
	}
	args, err := r.countArgs(raw)
	if err != nil {
		return err
	}
	q, err := r.buildCountQuery(args)
	if err != nil {
		return err
	}
	if r.mgr != nil {
		defer r.mgr.ScopedReadTimeout(r.stmtTimeout)()
	}
	results := r.fanoutRead(q)

	r.foundSelector = ""
	type hit struct {
		label    string
		position int
		cnt      int64
	}
	var hits []hit
	var failed []string
	for _, sr := range results {
		cnt, err := shardCount(sr)
		if err != nil {
			failed = append(failed, sr.Shard.Label)
			r.output().Printf("%s: count unavailable: %v\n", sr.Shard.Label, err)
			continue
		}
		if cnt > 0 {
			hits = append(hits, hit{sr.Shard.Label, sr.Shard.Position, cnt})
		}
	}
	if len(failed) > 0 {
		matches := make([]string, 0, len(hits))
		for _, h := range hits {
			matches = append(matches, fmt.Sprintf("%s (%d)", h.label, h.cnt))
		}
		err := fmt.Errorf("incomplete search: failed [%s], matches [%s]; target unchanged", strings.Join(failed, ", "), strings.Join(matches, ", "))
		r.output().Println(err)
		return err
	}
	if len(hits) == 0 {
		r.output().Printf("no matching rows on any of %d shard(s)", len(results))
		r.output().Println()
		return nil
	}

	rows := make([][]string, 0, len(hits))
	for _, h := range hits {
		rows = append(rows, []string{h.label, fmt.Sprintf("%d", h.cnt)})
	}
	render.Table(r.out, []string{"shard", "count"}, rows,
		fmt.Sprintf("found on %d/%d shard(s)", len(hits), len(results)))

	if len(hits) == 1 {
		selector := positionSelector(hits[0].position)
		if err := r.retarget(selector); err != nil {
			return err
		}
		r.foundSelector = selector
		return nil
	}
	// Keep copyable commands unambiguous even if a shard outside the search has a numeric label.
	shadowed := make(map[string]bool)
	for _, shard := range r.shards {
		if shard.Label != strconv.Itoa(shard.Position) {
			shadowed[shard.Label] = true
		}
	}
	for _, h := range hits {
		sel := strconv.Itoa(h.position)
		if shadowed[sel] {
			sel = positionSelector(h.position)
		}
		r.output().Printf("%s: \\s %s\n", h.label, sel)
	}
	return nil
}

func (r *REPL) doPing() error {
	if len(r.targets) == 0 {
		return fmt.Errorf("no shard selected")
	}
	var firstErr error
	var failed []string
	ctx, cancel := interruptible()
	defer cancel()
	results := r.mgr.ForEachShard(ctx, r.targets, r.cfg.ProbeConcurrency(len(r.targets)), time.Duration(r.cfg.QueryTimeout),
		false, // Continue after failures so each shard has a status.
		func(ctx context.Context, s cluster.Shard) (int64, error) {
			_, err := r.mgr.Exec(ctx, s, "select 1", true)
			return 0, err
		})
	rows := make([][]string, 0, len(results))
	ok := 0
	for _, res := range results {
		status := "OK"
		if res.Err != nil {
			failed = append(failed, res.Shard.LabelDB())
			if firstErr == nil {
				firstErr = res.Err
			}
			status = "FAIL: " + oneLine(res.Err.Error())
		} else {
			ok++
		}
		rows = append(rows, []string{res.Shard.LabelDB(), status, fmt.Sprintf("%dms", res.Duration.Milliseconds())})
	}
	render.Table(r.out, []string{"shard", "status", "latency"}, rows,
		fmt.Sprintf("%d/%d reachable", ok, len(results)))
	return diagnosticFailure(len(results), failed, firstErr)
}

func (r *REPL) doDiff(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: \\diff <table> | <schema>.<table>")
	}
	parts, err := splitQualified(args[0])
	if err != nil {
		return fmt.Errorf("\\diff: %v", err)
	}
	var schema, table string
	switch len(parts) {
	case 1:
		table = parts[0]
	case 2:
		schema, table = parts[0], parts[1]
	default:
		return fmt.Errorf("\\diff: expected <table> or <schema>.<table>, got %q", args[0])
	}
	// Resolve a single relation through search_path rather than combining same-named tables.
	qualified := complete.QuoteIdent(table, nil)
	if schema != "" {
		qualified = complete.QuoteIdent(schema, nil) + "." + complete.QuoteIdent(table, nil)
	}
	regclass := "to_regclass(" + sqlLiteral(qualified) + ")"

	colsQ := `SELECT coalesce(string_agg(
		a.attname || ' ' || format_type(a.atttypid, a.atttypmod)
		|| CASE WHEN a.attnotnull THEN ' NOT NULL' ELSE '' END
		|| coalesce(' DEFAULT ' || pg_get_expr(d.adbin, d.adrelid), '')
		|| CASE a.attidentity WHEN 'a' THEN ' GENERATED ALWAYS AS IDENTITY' WHEN 'd' THEN ' GENERATED BY DEFAULT AS IDENTITY' ELSE '' END
        || ` + catalog.IdentityOptions + `
		|| CASE WHEN a.attgenerated <> '' THEN ' GENERATED' ELSE '' END
		|| ` + catalog.ColumnCollation + `,
		', ' ORDER BY a.attnum), CASE WHEN ` + regclass + ` IS NULL THEN '<MISSING>' ELSE '<0 columns>' END)
		FROM pg_attribute a
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE a.attrelid = ` + regclass + ` AND a.attnum > 0 AND NOT a.attisdropped`
	// Include validity: a failed concurrent build
	// can leave an index with the expected definition.
	idxQ := `SELECT coalesce(string_agg(
		pg_get_indexdef(i.indexrelid)
		|| CASE WHEN NOT i.indisvalid THEN ' [INVALID]' ELSE '' END
		|| CASE WHEN NOT i.indisready THEN ' [NOT READY]' ELSE '' END,
		' | ' ORDER BY ic.relname), '<none>')
		FROM pg_index i JOIN pg_class ic ON ic.oid = i.indexrelid
		WHERE i.indrelid = ` + regclass
	// pg_get_constraintdef already includes NOT VALID for unvalidated constraints.
	constrQ := `SELECT coalesce(string_agg(pg_get_constraintdef(oid), ' | ' ORDER BY conname), '<none>')
		FROM pg_constraint WHERE conrelid = ` + regclass + ` AND contype IN ('c','f','u','p')`
	trigQ := `SELECT coalesce(string_agg(tgname || ' ' || tgenabled::text || ' ' || pg_get_triggerdef(oid), ' | ' ORDER BY tgname), '<none>')
		FROM pg_trigger WHERE tgrelid = ` + regclass + ` AND NOT tgisinternal`
	rlsQ := `SELECT coalesce(
		(SELECT CASE WHEN c.relrowsecurity THEN 'rls' ELSE 'no-rls' END
		   || CASE WHEN c.relforcerowsecurity THEN ' FORCE' ELSE '' END
		 FROM pg_class c WHERE c.oid = ` + regclass + `), '<MISSING>')
		|| coalesce(' | ' || (SELECT string_agg(
			polname || ':' || polcmd::text
 || CASE WHEN polpermissive THEN ' PERMISSIVE' ELSE ' RESTRICTIVE' END
 || ' TO ' || ARRAY(SELECT CASE WHEN role_id=0 THEN 'PUBLIC' ELSE role_id::regrole::text END FROM unnest(polroles) role_id ORDER BY 1)::text
			|| coalesce(' USING(' || pg_get_expr(polqual, polrelid) || ')', '')
			|| coalesce(' CHECK(' || pg_get_expr(polwithcheck, polrelid) || ')', ''),
			' | ' ORDER BY polname)
		   FROM pg_policy WHERE polrelid = ` + regclass + `), '')`
	defQ := `SELECT coalesce(pg_get_viewdef(` + regclass + `, true), '<not-a-view>')`
	metaQ := `SELECT coalesce((SELECT c.relkind::text || ` + catalog.Persistence + `
		|| CASE WHEN c.relispartition THEN ' [partition ' || coalesce(pg_get_expr(c.relpartbound, c.oid), '') || ']' ELSE '' END
		|| coalesce(' ' || pg_get_partkeydef(c.oid), '')
		FROM pg_class c WHERE c.oid = ` + regclass + `), '<MISSING>')`
	grantsQ := `SELECT coalesce(string_agg(
		CASE WHEN g.grantee = 0 THEN 'PUBLIC' ELSE g.grantee::regrole::text END || ':' || g.privilege_type,
		' | ' ORDER BY g.grantee, g.privilege_type), '<none>')
		FROM (SELECT (aclexplode(c.relacl)).* FROM pg_class c WHERE c.oid = ` + regclass + `) g`
	// Differences in extended statistics can explain different plans for the same query.
	statsQ := `SELECT coalesce(string_agg(
		stxname || ' (' || array_to_string(stxkind, ',') || ')', ' | ' ORDER BY stxname), '<none>')
		FROM pg_statistic_ext WHERE stxrelid = ` + regclass

	failures := map[string]string{}
	sig := func(results []db.ShardResult) map[string]string {
		m := map[string]string{}
		for _, sr := range results {
			if sr.Err != nil {
				failures[sr.Shard.Label] = oneLine(sr.Err.Error())
				continue
			}
			if sr.Result != nil && len(sr.Result.Rows) > 0 && len(sr.Result.Rows[0]) > 0 && sr.Result.Rows[0][0] != nil {
				m[sr.Shard.Label] = fmt.Sprintf("%v", sr.Result.Rows[0][0])
			} else {
				failures[sr.Shard.Label] = "missing catalog response"
			}
		}
		return m
	}

	colsResults := r.fanoutRead(colsQ)
	dims := []struct {
		name string
		sig  map[string]string
	}{
		{"table", sig(r.fanoutRead(metaQ))},
		{"columns", sig(colsResults)},
		{"indexes", sig(r.fanoutRead(idxQ))},
		{"constraints", sig(r.fanoutRead(constrQ))},
		{"triggers", sig(r.fanoutRead(trigQ))},
		{"rls", sig(r.fanoutRead(rlsQ))},
		{"grants", sig(r.fanoutRead(grantsQ))},
		{"statistics", sig(r.fanoutRead(statsQ))},
		{"definition", sig(r.fanoutRead(defQ))},
	}

	if len(failures) > 0 || len(colsResults) == 0 {
		for _, sr := range colsResults {
			if reason, ok := failures[sr.Shard.Label]; ok {
				r.output().Printf("%s: ERR: %s\n", sr.Shard.Label, reason)
			}
		}
		return fmt.Errorf("incomplete schema comparison for %s: %d shard(s) failed", args[0], len(failures))
	}
	// Group shards by the complete signature before identifying individual differences.
	type variant struct {
		vals   []string
		shards []string
	}
	groups := map[string]*variant{}
	var order []string
	for _, sr := range colsResults {
		label := sr.Shard.Label
		vals := make([]string, len(dims))
		var kb strings.Builder
		for i, dm := range dims {
			vals[i] = dm.sig[label]
			kb.WriteString(vals[i])
			kb.WriteByte(0)
		}
		key := kb.String()
		g, ok := groups[key]
		if !ok {
			g = &variant{vals: vals}
			groups[key] = g
			order = append(order, key)
		}
		g.shards = append(g.shards, label)
	}
	printVariant := func(v *variant) {
		for i, dm := range dims {
			r.output().Printf("  %-12s %s\n", dm.name+":", v.vals[i])
		}
	}

	if len(groups) == 1 && groups[order[0]].vals[0] == "<MISSING>" {
		return fmt.Errorf("relation %s not found on any shard", args[0])
	}
	if len(groups) <= 1 {
		r.output().Printf("all %d shard(s) identical for %s\n", len(colsResults), args[0])
		if len(order) == 1 {
			printVariant(groups[order[0]])
		}
		return nil
	}

	r.output().Printf("DRIFT: %d schema variants for %s across %d shard(s)\n", len(groups), args[0], len(colsResults))
	var differing []string
	for i, dm := range dims {
		seen := map[string]bool{}
		for _, key := range order {
			seen[groups[key].vals[i]] = true
		}
		if len(seen) > 1 {
			differing = append(differing, dm.name)
		}
	}
	if len(differing) > 0 {
		r.output().Printf("differing dimensions: %s\n", strings.Join(differing, ", "))
	}
	for i, key := range order {
		g := groups[key]
		sort.Strings(g.shards)
		r.output().Printf("\nvariant %d — %d shard(s): %s\n", i+1, len(g.shards), strings.Join(g.shards, ", "))
		printVariant(g)
	}
	return nil
}

func sqlLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

var (
	dmlUpdateLeadRe = regexp.MustCompile(`^update\s+`)
	dmlDeleteLeadRe = regexp.MustCompile(`^delete\s+from\s+`)
)

func validTarget(t string) bool {
	return t != "" && !strings.ContainsAny(t, "(),") && strings.Count(t, `"`)%2 == 0
}

func topLevelWhere(s string) string {
	low := strings.ToLower(sqlsplit.Mask(s))
	depth := 0
	for i := 0; i < len(low); i++ {
		switch low[i] {
		case '(':
			depth++
			continue
		case ')':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 && low[i] == 'w' && i+5 <= len(low) && low[i:i+5] == "where" {
			beforeOK := i == 0 || !identByte(low[i-1])
			afterOK := i+5 == len(low) || !identByte(low[i+5])
			if beforeOK && afterOK {
				// Mask preserves byte positions,
				// so slice the original SQL to retain literal values.
				tail := s[i+5:]
				if retIdx := topLevelClauseIndex(low[i+5:], "returning"); retIdx >= 0 {
					tail = tail[:retIdx]
				}
				return strings.TrimSuffix(strings.TrimSpace(tail), ";")
			}
		}
	}
	return ""
}

func identByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func parseDML(sql string) (table, where string, ok bool) {
	s := strings.TrimSpace(sql)
	masked := strings.ToLower(sqlsplit.Mask(s))
	switch {
	case dmlUpdateLeadRe.MatchString(masked):
		// A count on the target alone cannot reproduce the join in UPDATE ... FROM.
		if hasTopLevelClause(masked, "from") {
			return "", "", false
		}
		verbEnd := len(dmlUpdateLeadRe.FindString(masked))
		setPos := topLevelClauseIndex(masked, "set")
		if setPos <= verbEnd {
			return "", "", false
		}
		table = strings.TrimSpace(s[verbEnd:setPos])
	case dmlDeleteLeadRe.MatchString(masked):
		if hasTopLevelClause(masked, "using") {
			return "", "", false
		}
		verbEnd := len(dmlDeleteLeadRe.FindString(masked))
		end := len(s)
		if p := topLevelClauseIndex(masked, "where"); p >= 0 {
			end = p
		} else if p := topLevelClauseIndex(masked, "returning"); p >= 0 {
			end = p
		}
		table = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s[verbEnd:end]), ";"))
	default:
		return "", "", false
	}
	if !validTarget(table) {
		return "", "", false
	}
	return table, topLevelWhere(s), true
}

func topLevelClauseIndex(masked, kw string) int {
	depth := 0
	for i := 0; i < len(masked); i++ {
		switch masked[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
		if depth != 0 {
			continue
		}
		if i+len(kw) <= len(masked) && masked[i:i+len(kw)] == kw {
			before := i == 0 || !identByte(masked[i-1])
			after := i+len(kw) == len(masked) || !identByte(masked[i+len(kw)])
			if before && after {
				return i
			}
		}
	}
	return -1
}

func hasTopLevelClause(masked, kw string) bool { return topLevelClauseIndex(masked, kw) >= 0 }

// Only preview statements whose target and predicate can be recovered reliably.
func (r *REPL) previewImpact(sql string) {
	if !r.impact {
		return
	}
	table, where, ok := parseDML(sql)
	if !ok {
		return
	}
	q := "SELECT count(*) AS would_affect FROM " + table
	if where != "" {
		q += " WHERE " + where
	}
	defer r.mgr.ScopedReadTimeout(r.stmtTimeout)()
	results := r.fanoutRead(q)
	if len(results) == 0 {
		r.output().Println("impact preview unavailable; proceeding because write mode is on")
		return
	}
	var rows [][]string
	var total int64
	parsed := false
	hadError := false
	for _, sr := range results {
		if sr.Err != nil {
			hadError = true
			rows = append(rows, []string{sr.Shard.LabelDB(), "?"})
			continue
		}
		var cnt int64
		if sr.Result != nil && len(sr.Result.Rows) > 0 && len(sr.Result.Rows[0]) > 0 {
			cnt = asInt64(sr.Result.Rows[0][0])
			parsed = true
		}
		total += cnt
		rows = append(rows, []string{sr.Shard.LabelDB(), fmt.Sprintf("%d", cnt)})
	}
	if !parsed {
		r.output().Println("impact preview unavailable: no shard returned a row count")
		return
	}
	warn := ""
	if where == "" {
		warn = "  ⚠ no WHERE — affects ALL rows"
	}
	r.output().Printf("impact preview — rows that match%s\n", warn)
	render.Table(r.out, []string{"shard", "would_affect"}, rows,
		fmt.Sprintf("TOTAL: %d rows would be affected", total))
	if hadError {
		r.output().Println("impact preview is incomplete ('?' marks unknown shard counts); proceeding because write mode is on")
	}
}
