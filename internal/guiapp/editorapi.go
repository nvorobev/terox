package guiapp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"terox/internal/catalog"
	"terox/internal/cluster"
	"terox/internal/complete"
	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/diag"
	"terox/internal/migration"
	"terox/internal/render"
	"terox/internal/store"
	targetpkg "terox/internal/target"
)

// EditorDiagnostic is one static finding inside one statement. Start/End are
// byte offsets in that statement's text.
type EditorDiagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Message  string `json:"message"`
	Subject  string `json:"subject,omitempty"`
}

type DiagnoseRequest struct {
	CatalogRequest
	Statements []string `json:"statements"`
}

// DiagnoseSQL runs the \lint checks of the CLI on each statement: the static
// diag rules plus unknown relations against the already loaded catalog. It
// never queries the database, so it is cheap enough to run while typing.
func (s *Service) DiagnoseSQL(req DiagnoseRequest) [][]EditorDiagnostic {
	s.catalogMu.Lock()
	cat := s.catalogs[catalogKey(req.CatalogRequest)]
	s.catalogMu.Unlock()
	out := make([][]EditorDiagnostic, len(req.Statements))
	for i, statement := range req.Statements {
		list := []EditorDiagnostic{}
		for _, finding := range diag.Analyze(statement) {
			if finding.Code == "multi-statement" {
				continue
			}
			list = append(list, EditorDiagnostic{Code: finding.Code, Severity: finding.Severity.String(), Start: finding.Start, End: finding.End, Message: finding.Message})
		}
		if cat != nil {
			s.catalogMu.Lock()
			issues := complete.LintRelations(statement, cat)
			s.catalogMu.Unlock()
			spans := complete.RelationIssueSpans(statement, issues)
			for j, issue := range issues {
				span := [2]int{0, 0}
				if j < len(spans) {
					span = spans[j]
				}
				code := "unknown-relation"
				if issue.Reason == "unknown-schema" {
					code = "unknown-schema"
				}
				list = append(list, EditorDiagnostic{Code: code, Severity: "error", Start: span[0], End: span[1], Message: issue.Reason, Subject: issue.Qualified()})
			}
		}
		out[i] = list
	}
	return out
}

// ForeignKey is one FK edge, column lists in key order.
type ForeignKey struct {
	Name       string   `json:"name"`
	Table      string   `json:"table"`
	Columns    []string `json:"columns"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
}

func quoteLiteral(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

func qualifiedName(schema, relation string) string {
	ident := func(part string) string { return `"` + strings.ReplaceAll(part, `"`, `""`) + `"` }
	if schema == "" {
		return ident(relation)
	}
	return ident(schema) + "." + ident(relation)
}

func (s *Service) firstTarget(req CatalogRequest) (*db.Manager, []cluster.Shard, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return nil, nil, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return nil, nil, err
	}
	if len(targets) == 0 {
		return nil, nil, fmt.Errorf("no shards selected")
	}
	return mgr, targets, nil
}

// ForeignKeys lists FKs from and to one table, read on the first targeted shard.
func (s *Service) ForeignKeys(req CatalogRequest, schema, relation string) ([]ForeignKey, error) {
	mgr, targets, err := s.firstTarget(req)
	if err != nil {
		return nil, err
	}
	reg := quoteLiteral(qualifiedName(schema, relation))
	sql := `SELECT c.conname, c.conrelid::regclass::text, c.confrelid::regclass::text,
  array_to_string(ARRAY(SELECT a.attname FROM unnest(c.conkey) WITH ORDINALITY k(n, i) JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.n ORDER BY k.i), ','),
  array_to_string(ARRAY(SELECT a.attname FROM unnest(c.confkey) WITH ORDINALITY k(n, i) JOIN pg_attribute a ON a.attrelid = c.confrelid AND a.attnum = k.n ORDER BY k.i), ',')
FROM pg_constraint c
WHERE c.contype = 'f' AND (c.conrelid = to_regclass(` + reg + `) OR c.confrelid = to_regclass(` + reg + `))
ORDER BY c.conname`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := mgr.Exec(ctx, targets[0], sql, true)
	if err != nil {
		return nil, err
	}
	out := []ForeignKey{}
	for _, row := range res.Rows {
		cell := func(i int) string { return render.FormatValue(row[i]) }
		out = append(out, ForeignKey{Name: cell(0), Table: cell(1), RefTable: cell(2), Columns: strings.Split(cell(3), ","), RefColumns: strings.Split(cell(4), ",")})
	}
	return out, nil
}

// ShardDDL is the reconstructed definition of a table on one shard.
type ShardDDL struct {
	Shard string `json:"shard"`
	DDL   string `json:"ddl"`
	Error string `json:"error,omitempty"`
}

// TableDDL rebuilds CREATE TABLE (or VIEW) from the catalog on every
// targeted shard, so the same text can be compared across shards.
func (s *Service) TableDDL(req CatalogRequest, schema, relation string) ([]ShardDDL, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return nil, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return nil, err
	}
	name := qualifiedName(schema, relation)
	reg := "to_regclass(" + quoteLiteral(name) + ")"
	queries := []string{
		`SELECT c.relkind::text, CASE WHEN c.relkind IN ('v','m') THEN pg_get_viewdef(c.oid, true) ELSE '' END,
  coalesce(pg_get_partkeydef(c.oid), ''), CASE WHEN c.relispartition THEN pg_get_expr(c.relpartbound, c.oid) ELSE '' END,
  coalesce(obj_description(c.oid, 'pg_class'), ''), c.relpersistence::text,
  coalesce((SELECT quote_ident(n.nspname)||'.'||quote_ident(p.relname)
              FROM pg_inherits i JOIN pg_class p ON i.inhparent=p.oid
              JOIN pg_namespace n ON n.oid=p.relnamespace WHERE i.inhrelid=c.oid LIMIT 1), '')
FROM pg_class c WHERE c.oid = ` + reg,
		`SELECT a.attname, format_type(a.atttypid, a.atttypmod) || ` + catalog.ColumnCollation + `, a.attnotnull, coalesce(pg_get_expr(d.adbin, d.adrelid), ''), a.attidentity::text, a.attgenerated::text, ` + catalog.IdentityOptions + `
FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
WHERE a.attrelid = ` + reg + ` AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`,
		`SELECT conname, pg_get_constraintdef(oid), conislocal FROM pg_constraint WHERE conrelid = ` + reg + ` ORDER BY contype <> 'p', conname`,
		`SELECT pg_get_indexdef(i.indexrelid) || ` + catalog.IndexState + ` FROM pg_index i
WHERE i.indrelid = ` + reg + ` AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = i.indexrelid AND c.conrelid = i.indrelid)
ORDER BY 1`,
	}
	timeout := time.Duration(cfg.QueryTimeout)
	results := make([][]db.ShardResult, len(queries))
	for i, sql := range queries {
		results[i] = mgr.Fanout(context.Background(), targets, sql, true, cfg.ProbeConcurrency(len(targets)), timeout)
	}
	out := make([]ShardDDL, len(targets))
	for t, shard := range targets {
		out[t] = ShardDDL{Shard: shard.Label}
		var parts [4][][]any
		for q := range queries {
			sr := results[q][t]
			if sr.Err != nil {
				out[t].Error = db.ClassifyError(sr.Err).Message
				break
			}
			if sr.Result != nil {
				parts[q] = sr.Result.Rows
			}
		}
		if out[t].Error == "" {
			out[t].DDL, out[t].Error = buildDDL(name, parts)
		}
	}
	return out, nil
}

func buildDDL(name string, parts [4][][]any) (string, string) {
	str := func(v any) string { return render.FormatValue(v) }
	if len(parts[0]) == 0 {
		return "", "relation not found on this shard"
	}
	head := parts[0][0]
	kind, viewdef, partkey, bound, comment := str(head[0]), str(head[1]), str(head[2]), str(head[3]), str(head[4])
	var b strings.Builder
	table := "CREATE TABLE"
	if len(head) > 5 {
		switch str(head[5]) {
		case "u":
			table = "CREATE UNLOGGED TABLE"
		case "t":
			table = "CREATE TEMPORARY TABLE"
		}
	}
	switch kind {
	case "v":
		fmt.Fprintf(&b, "CREATE VIEW %s AS\n%s\n", name, strings.TrimRight(viewdef, "\n"))
		return b.String(), ""
	case "m":
		fmt.Fprintf(&b, "CREATE MATERIALIZED VIEW %s AS\n%s\n", name, strings.TrimRight(viewdef, "\n"))
	default:
		lines := []string{}
		for _, col := range parts[1] {
			line := "  " + qualifiedName("", str(col[0]))
			if bound != "" {
				// PARTITION OF accepts column options without repeating the inherited type.
				if str(col[5]) != "" || str(col[4]) != "" || (str(col[3]) == "" && str(col[2]) != "true") {
					continue
				}
				line += " WITH OPTIONS"
			} else {
				line += " " + str(col[1])
			}
			switch str(col[5]) {
			case "s":
				line += fmt.Sprintf(" GENERATED ALWAYS AS (%s) STORED", str(col[3]))
			default:
				switch str(col[4]) {
				case "a":
					line += " GENERATED ALWAYS AS IDENTITY" + str(col[6])
				case "d":
					line += " GENERATED BY DEFAULT AS IDENTITY" + str(col[6])
				default:
					if def := str(col[3]); def != "" {
						line += " DEFAULT " + def
					}
				}
			}
			if str(col[2]) == "true" {
				line += " NOT NULL"
			}
			lines = append(lines, line)
		}

		for _, con := range parts[2] {
			if bound != "" && con[2] != true {
				continue
			}
			lines = append(lines, fmt.Sprintf("  CONSTRAINT %s %s", qualifiedName("", str(con[0])), str(con[1])))
		}
		if bound != "" {
			if len(head) < 7 || str(head[6]) == "" {
				return "", "partition parent unavailable"
			}
			fmt.Fprintf(&b, "%s %s PARTITION OF %s", table, name, str(head[6]))
			if len(lines) > 0 {
				fmt.Fprintf(&b, " (\n%s\n)", strings.Join(lines, ",\n"))
			}
			fmt.Fprintf(&b, "\n  %s", bound)
		} else {
			fmt.Fprintf(&b, "%s %s (\n%s\n)", table, name, strings.Join(lines, ",\n"))
		}
		if partkey != "" {
			fmt.Fprintf(&b, " PARTITION BY %s", partkey)
		}
		b.WriteString(";\n")
	}
	for _, idx := range parts[3] {
		fmt.Fprintf(&b, "%s;\n", str(idx[0]))
	}
	if comment != "" {
		fmt.Fprintf(&b, "COMMENT ON TABLE %s IS %s;\n", name, quoteLiteral(comment))
	}
	return b.String(), ""
}

// MigrationStages is the rollout a migration would follow, computed exactly
// as ApplyMigration does, without touching the database.
type MigrationStages struct {
	Prod             bool       `json:"prod"`
	NonTransactional bool       `json:"nonTransactional"`
	Confirmation     string     `json:"confirmation"`
	PlanToken        string     `json:"planToken"`
	Stages           [][]string `json:"stages"`
	Skipped          []string   `json:"skipped"`
	Applied          []string   `json:"applied"`
	Changed          bool       `json:"changed"`
}

func (s *Service) MigrationStages(req MigrationPreviewRequest) (MigrationStages, error) {
	cfg, _, err := s.dbSnapshot()
	if err != nil {
		return MigrationStages{}, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return MigrationStages{}, err
	}
	ledger, err := store.LoadApplied()
	if err != nil {
		return MigrationStages{}, err
	}
	return s.migrationStages(cfg, targets, req, ledger)
}

func (s *Service) migrationStages(cfg *config.Config, targets []cluster.Shard, req MigrationPreviewRequest, ledger *store.Applied) (MigrationStages, error) {
	if req.Batch < 0 {
		return MigrationStages{}, fmt.Errorf("batch must be non-negative")
	}
	name := filepath.Base(strings.TrimSpace(req.Name))
	ctxKey := req.Service + "/" + req.Storage
	if err := ledger.CheckTargets(ctxKey, name, targets); err != nil && (req.Resume || !req.Force) {
		return MigrationStages{}, err
	}
	labels := make([]string, len(targets))
	for i, shard := range targets {
		labels[i] = shard.Label
	}
	previous, known := ledger.Checksum(ctxKey, name)
	// A status-only request has no SQL. Report the latest recorded revision.
	version := previous
	if strings.TrimSpace(req.SQL) != "" {
		version = migration.Checksum(req.SQL)
	}
	applied := migration.AppliedSetFromShards(ledger.TargetShardsForVersion(ctxKey, name, targets, version))
	changed := known && previous != version
	appliedSet := map[string]bool{}
	if req.Resume && !changed {
		appliedSet = applied
	}
	rollout := migration.PlanRollout(labels, appliedSet, req.Resume, req.Canary, req.Batch)
	out := MigrationStages{Stages: rollout.Stages, Skipped: rollout.Skipped, Applied: []string{}}
	for _, label := range labels {
		if applied[label] {
			out.Applied = append(out.Applied, label)
		}
	}
	out.Changed = changed
	storage, err := storageConfig(cfg, req.Service, req.Storage)
	if err != nil {
		return MigrationStages{}, err
	}
	// Even a read-only migration writes to the shared rollout ledger.
	out.Prod = storage.Prod
	if sql := strings.TrimSpace(req.SQL); sql != "" {
		plan, err := migration.PlanBody(sql, storage.Prod && cfg.MigrationTimeout <= 0)
		if err != nil {
			return MigrationStages{}, err
		}
		out.NonTransactional = plan.NonTransactional
	}
	out.Confirmation = writeConfirmation(req.Storage, out.Prod, out.NonTransactional)
	// Bind confirmation to the exact target configuration, request, stage and ledger revision.
	s.mu.Lock()
	generation := s.runGen
	s.mu.Unlock()
	data, err := json.Marshal([]any{req, targets, cfg, generation, ledger.Revision[ctxKey][name], previous, out})
	if err != nil {
		return MigrationStages{}, err
	}
	out.PlanToken = migration.Checksum(string(data))
	if out.Stages == nil {
		out.Stages = [][]string{}
	}
	if out.Skipped == nil {
		out.Skipped = []string{}
	}
	return out, nil
}
