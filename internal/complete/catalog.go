package complete

import (
	"sort"
	"strings"

	"terox/internal/catalog"
)

// Status describes how much of a catalog segment is available.
type Status = catalog.Status

const (
	StatusPending   = catalog.StatusPending
	StatusLoaded    = catalog.StatusLoaded
	StatusPartial   = catalog.StatusPartial
	StatusForbidden = catalog.StatusForbidden
	StatusTimeout   = catalog.StatusTimeout
	StatusFailed    = catalog.StatusFailed
)

// LoadState records the outcome of loading one segment.
type LoadState = catalog.LoadState

// Relation identifies a PostgreSQL relation within a schema.
type Relation struct {
	Schema string
	Name   string
	Kind   string // pg_class.relkind, including foreign tables (f).
}

// SelectableKind reports whether a relation can appear in FROM.
func (r Relation) SelectableKind() bool {
	switch r.Kind {
	case "r", "v", "m", "p", "f":
		return true
	}
	return false
}

// Column describes a relation column for completion.
type Column struct {
	Schema, Relation, Name, Type string
}

// RelRef identifies a relation after schema resolution.
type RelRef struct {
	Schema, Name string
}

// Function describes a callable object or a SQL special form.
type Function struct {
	Schema    string
	Name      string
	Signature string
	Kind      string // pg_proc.prokind
	MinArgs   int    // Minimum arity across overloads.
	NoParen   bool   // SQL special forms such as current_user take no parentheses.
	RetSet    bool   // Set-returning functions are also candidates in FROM.
}

// Catalog is a snapshot of objects visible to the completion engine.
type Catalog struct {
	SearchPath []string // Resolved schemas in search_path order.
	Schemas    []string
	Relations  []Relation
	Columns    []Column
	Functions  []Function
	Extensions []string
	Enums      []string
	Keywords   []string
	Reserved   map[string]bool
	Shards     int
	Coverage   map[string]int // Number of shards containing each object.
	// Segments distinguishes missing metadata from a successful empty result.
	Segments map[string]LoadState

	// IncludeSystem makes system objects visible in ordinary completions.
	IncludeSystem bool

	relByName  map[string][]Relation
	colByRel   map[string][]Column // Keyed by schema, NUL, then relation.
	colByName  map[string][]Column
	schemaSet  map[string]bool
	inPathRank map[string]int
	loaded     map[string]bool
}

func relKey(schema, relation string) string { return schema + "\x00" + relation }

func (c *Catalog) index() {
	if c.relByName != nil {
		return
	}
	c.relByName = map[string][]Relation{}
	c.colByRel = map[string][]Column{}
	c.colByName = map[string][]Column{}
	c.schemaSet = map[string]bool{}
	c.inPathRank = map[string]int{}
	c.loaded = map[string]bool{}
	for _, s := range c.Schemas {
		c.schemaSet[s] = true
	}
	for i, s := range c.SearchPath {
		if _, ok := c.inPathRank[s]; !ok {
			c.inPathRank[s] = i
		}
	}
	for _, r := range c.Relations {
		// Use the same case folding as resolveRelations.
		k := strings.ToLower(r.Name)
		c.relByName[k] = append(c.relByName[k], r)
	}
	for _, col := range c.Columns {
		c.colByRel[relKey(col.Schema, col.Relation)] = append(c.colByRel[relKey(col.Schema, col.Relation)], col)
		c.colByName[strings.ToLower(col.Relation)] = append(c.colByName[strings.ToLower(col.Relation)], col)
		c.loaded[relKey(col.Schema, col.Relation)] = true
	}
}

// Index builds lookup tables. Call it before sharing the catalog so concurrent readers never
// race to initialize them.
func (c *Catalog) Index() { c.index() }

// ColumnsLoaded distinguishes a loaded empty relation from a cache miss.
func (c *Catalog) ColumnsLoaded(schema, relation string) bool {
	c.index()
	if schema == "" {
		rels := c.resolveRelations(relation)
		if len(rels) == 0 {
			return false
		}
		schema, relation = rels[0].Schema, rels[0].Name
	}
	return c.loaded[relKey(schema, relation)]
}

// SetColumns caches lazily fetched columns for a relation.
func (c *Catalog) SetColumns(schema, relation string, cols []Column) {
	c.index()
	key := relKey(schema, relation)
	if c.loaded[key] {
		return
	}
	c.loaded[key] = true
	for _, col := range cols {
		c.Columns = append(c.Columns, col)
		c.colByRel[relKey(col.Schema, col.Relation)] = append(c.colByRel[relKey(col.Schema, col.Relation)], col)
		c.colByName[strings.ToLower(col.Relation)] = append(c.colByName[strings.ToLower(col.Relation)], col)
	}
}

// SetColumnsWithCoverage updates columns and shard counts together.
// The caller must hold the catalog lock.
func (c *Catalog) SetColumnsWithCoverage(schema, relation string, cols []Column, cov map[string]int) {
	c.SetColumns(schema, relation, cols)
	if len(cov) == 0 {
		return
	}
	if c.Coverage == nil {
		c.Coverage = map[string]int{}
	}
	for k, n := range cov {
		c.Coverage[k] = n
	}
}

// RelationCoverageKey uses NUL to separate identifiers because a dot can be
// part of a quoted schema or relation name.
func RelationCoverageKey(schema, relation string) string { return "rel:" + relKey(schema, relation) }

// ColumnCoverageKey distinguishes same-named columns in different relations.
func ColumnCoverageKey(schema, relation, column string) string {
	return "col:" + relKey(schema, relation) + "\x00" + column
}

func (c *Catalog) onSearchPath(schema string) bool {
	c.index()
	_, ok := c.inPathRank[schema]
	return ok
}

// HasSchema reports whether the snapshot includes name.
func (c *Catalog) HasSchema(name string) bool {
	c.index()
	return c.schemaSet[name]
}

// HasRelation checks for a relation in the specified schema.
func (c *Catalog) HasRelation(schema, name string) bool {
	c.index()
	if schema == "" {
		return len(c.resolveRelations(name)) > 0
	}
	for _, r := range c.Relations {
		if strings.EqualFold(r.Schema, schema) && strings.EqualFold(r.Name, name) {
			return true
		}
	}
	return false
}

// IsSystemSchema identifies schemas hidden by default.
func IsSystemSchema(schema string) bool {
	return schema == "pg_catalog" || schema == "information_schema" ||
		strings.HasPrefix(schema, "pg_toast") || strings.HasPrefix(schema, "pg_temp")
}

// RelationArgCandidates suggests table names for command arguments.
func RelationArgCandidates(c *Catalog) []string {
	if c == nil {
		return nil
	}
	c.index()
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range c.Schemas {
		if !c.IncludeSystem && IsSystemSchema(s) {
			continue
		}
		add(QuoteIdent(s, c.Reserved))
	}
	for _, r := range c.Relations {
		if !c.IncludeSystem && IsSystemSchema(r.Schema) {
			continue
		}
		if !r.SelectableKind() {
			continue
		}
		add(QuoteQualified(r.Schema, r.Name, c.Reserved)) // schema.name
		// Short names must resolve on the search path.
		if c.IncludeSystem || c.onSearchPath(r.Schema) {
			add(QuoteIdent(r.Name, c.Reserved))
		}
	}
	return out
}

func (c *Catalog) relationsInSchema(schema string) []Relation {
	var out []Relation
	for _, r := range c.Relations {
		if strings.EqualFold(r.Schema, schema) {
			out = append(out, r)
		}
	}
	return out
}

func (c *Catalog) functionsInSchema(schema string) []Function {
	var out []Function
	for _, f := range c.Functions {
		if strings.EqualFold(f.Schema, schema) {
			out = append(out, f)
		}
	}
	return out
}

// Prefer the first schema on the search path when several relations share a name.
func (c *Catalog) resolveRelations(name string) []Relation {
	c.index()
	rels := append([]Relation(nil), c.relByName[strings.ToLower(name)]...)
	if len(rels) == 0 {
		for _, r := range c.Relations {
			if strings.EqualFold(r.Name, name) {
				rels = append(rels, r)
			}
		}
	}
	sort.SliceStable(rels, func(i, j int) bool {
		ri, oki := c.inPathRank[rels[i].Schema]
		rj, okj := c.inPathRank[rels[j].Schema]
		if oki != okj {
			return oki
		}
		return ri < rj
	})
	return rels
}

func (c *Catalog) columnsOf(schema, relation string) []Column {
	c.index()
	if schema == "" {
		rels := c.resolveRelations(relation)
		if len(rels) > 0 {
			return c.colByRel[relKey(rels[0].Schema, rels[0].Name)]
		}
		return c.colByName[strings.ToLower(relation)]
	}
	out := c.colByRel[relKey(schema, relation)]
	if out == nil {
		for _, col := range c.Columns {
			if strings.EqualFold(col.Schema, schema) && strings.EqualFold(col.Relation, relation) {
				out = append(out, col)
			}
		}
	}
	return out
}

func (c *Catalog) coverageBadge(key string) string {
	if c.Shards <= 1 || c.Coverage == nil {
		return ""
	}
	n, ok := c.Coverage[key]
	if !ok || n >= c.Shards {
		return ""
	}
	return "[" + itoa(n) + "/" + itoa(c.Shards) + "]"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
