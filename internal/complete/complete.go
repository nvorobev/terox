package complete

import (
	"sort"
	"strings"
)

// CandKind classifies completion suggestions for display.
type CandKind int

const (
	KKeyword CandKind = iota
	KRelation
	KColumn
	KFunction
	KSchema
)

// Candidate separates the display name from the SQL inserted into the editor.
type Candidate struct {
	Display  string // Unquoted display name.
	Insert   string // SQL spelling, quoted as needed.
	Detail   string
	Coverage string // Shard coverage for objects missing from part of the selection.
	Kind     CandKind
	score    int
}

// Result pairs the start of the replacement span with ranked candidates.
type Result struct {
	ReplaceStart int
	Candidates   []Candidate
}

// Expected keywords should outrank catalog matches in a grammar slot.
const explicitKeywordScore = 45

var topLevelPriority = map[string]int{
	"select": 100, "with": 90, "insert": 80, "update": 70, "delete": 60,
	"create": 50, "alter": 45, "drop": 40, "explain": 35, "merge": 30,
}

// These SQL constructs have no pg_proc entry.
var grammarSpecials = []string{
	"case", "cast(", "coalesce(", "nullif(", "greatest(", "least(", "extract(",
	"overlay(", "position(", "substring(", "trim(", "exists(",
	"current_date", "current_timestamp", "current_time", "localtimestamp",
	"current_user", "session_user", "true", "false", "null",
}

func analyze(head, scopeText string, cat *Catalog) (replaceStart int, partial string, ctx ctxResult, suppressed bool) {
	switch TrailingStateOf(head) {
	case StateString, StateComment:
		return len(head), "", ctxResult{}, true
	}
	toks := Lex(head)
	sig := significant(toks)
	scopeSig := sig
	if scopeText != head {
		scopeSig = significant(Lex(scopeText))
	}
	rs, p, quals := analyzePrefix(toks, head)
	return rs, p, classify(sig, scopeSig, p != "", quals, cat), false
}

// Complete suggests continuations at the end of the input.
func Complete(head string, cat *Catalog) Result { return completeFrom(head, head, cat) }

// CompleteAt uses the prefix for syntax and the whole statement for scope. A FROM clause after
// the cursor can still define an alias in the SELECT list.
func CompleteAt(line string, pos int, cat *Catalog) Result {
	if pos < 0 {
		pos = 0
	}
	if pos > len(line) {
		pos = len(line)
	}
	return completeFrom(line[:pos], line, cat)
}

func completeFrom(head, scopeText string, cat *Catalog) Result {
	if cat == nil {
		cat = &Catalog{}
	}
	replaceStart, partial, ctx, suppressed := analyze(head, scopeText, cat)
	if suppressed {
		return Result{ReplaceStart: replaceStart}
	}
	cands := generate(ctx, cat, partial)
	cands = rank(cands, partial)
	if ctx.schemaDrill {
		// Within an explicit schema, group by object type rather than relevance.
		sortByTypeName(cands)
	}
	return Result{ReplaceStart: replaceStart, Candidates: cands}
}

var relKindOrder = map[string]int{
	"table": 0, "partitioned": 1, "view": 2, "matview": 3,
	"foreign": 4, "sequence": 5, "index": 6,
}

func sortByTypeName(c []Candidate) {
	order := func(cd Candidate) (int, int) {
		switch cd.Kind {
		case KRelation:
			kind := cd.Detail
			if i := strings.IndexByte(kind, ' '); i >= 0 {
				kind = kind[:i]
			}
			o, ok := relKindOrder[kind]
			if !ok {
				o = 9
			}
			return 0, o
		case KFunction:
			return 1, 0
		case KSchema:
			return 2, 0
		default:
			return 3, 0
		}
	}
	sort.SliceStable(c, func(i, j int) bool {
		gi, si := order(c[i])
		gj, sj := order(c[j])
		if gi != gj {
			return gi < gj
		}
		if si != sj {
			return si < sj
		}
		return strings.ToLower(c[i].Display) < strings.ToLower(c[j].Display)
	})
}

// NeededColumns lists the relations to load before calling Complete.
func NeededColumns(head string, cat *Catalog) []RelRef {
	return neededColumnsFrom(head, head, cat)
}

// NeededColumnsAt resolves lazy column dependencies using aliases on either side of the cursor.
func NeededColumnsAt(line string, pos int, cat *Catalog) []RelRef {
	if pos < 0 {
		pos = 0
	}
	if pos > len(line) {
		pos = len(line)
	}
	return neededColumnsFrom(line[:pos], line, cat)
}

func neededColumnsFrom(head, scopeText string, cat *Catalog) []RelRef {
	if cat == nil {
		return nil
	}
	_, _, ctx, suppressed := analyze(head, scopeText, cat)
	if suppressed || ctx.expect&eColumns == 0 {
		return nil
	}
	var out []RelRef
	seen := map[string]bool{}
	for _, sr := range ctx.scope {
		if sr.name == "" || sr.isCTE || sr.isDerived {
			continue
		}
		schema, name := sr.schema, sr.name
		if schema == "" {
			rels := cat.resolveRelations(name)
			if len(rels) == 0 {
				continue
			}
			schema, name = rels[0].Schema, rels[0].Name
		}
		key := schema + "\x00" + name
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, RelRef{Schema: schema, Name: name})
	}
	return out
}

func generate(ctx ctxResult, cat *Catalog, partial string) []Candidate {
	cat.index()
	quoted := strings.HasPrefix(partial, `"`)
	insertIdent := func(name string) string {
		if quoted {
			return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
		}
		return QuoteIdent(name, cat.Reserved)
	}

	var out []Candidate
	add := func(c Candidate) { out = append(out, c) }

	if ctx.expect&eNewName != 0 {
		return nil
	}

	if len(ctx.keywords) > 0 {
		for _, kw := range ctx.keywords {
			add(Candidate{Display: kw, Insert: kw, Kind: KKeyword, score: explicitKeywordScore})
		}
	}

	if ctx.expect&eTopLevel != 0 {
		for _, kw := range topLevelCommands {
			add(Candidate{Display: kw, Insert: kw, Kind: KKeyword, score: topLevelPriority[kw]})
		}
		return out
	}

	if ctx.expect&eSchemas != 0 {
		for _, s := range cat.Schemas {
			if !cat.IncludeSystem && IsSystemSchema(s) {
				continue
			}
			add(Candidate{Display: s, Insert: insertIdent(s), Kind: KSchema, Detail: "schema"})
		}
	}

	// CTE names belong to the statement, not the catalog.
	if ctx.expect&eCTE != 0 {
		seenCTE := map[string]bool{}
		for _, sr := range ctx.scope {
			if sr.isCTE && sr.name != "" && !seenCTE[sr.name] {
				seenCTE[sr.name] = true
				add(Candidate{Display: sr.name, Insert: insertIdent(sr.name), Kind: KRelation, Detail: "CTE", score: 60})
			}
		}
	}

	if ctx.expect&eRelations != 0 {
		fromPos := ctx.expect&eCTE != 0
		var rels []Relation
		schemaScoped := len(ctx.scope) == 1 && ctx.scope[0].schema != "" && ctx.scope[0].name == ""
		if schemaScoped {
			rels = cat.relationsInSchema(ctx.scope[0].schema)
		} else {
			rels = cat.Relations
		}
		for _, r := range rels {
			if (fromPos || schemaScoped) && !r.SelectableKind() {
				continue
			}
			if !schemaScoped && !cat.IncludeSystem {
				if IsSystemSchema(r.Schema) {
					continue
				}
				// Unqualified names must resolve on the search path.
				if !cat.onSearchPath(r.Schema) {
					continue
				}
			}
			cov := cat.coverageBadge(RelationCoverageKey(r.Schema, r.Name))
			add(Candidate{
				Display: r.Name, Insert: insertIdent(r.Name), Kind: KRelation,
				Detail: relKindName(r.Kind) + " " + r.Schema, Coverage: cov,
				score: schemaBonus(cat, r.Schema),
			})
		}
	}

	if ctx.expect&eColumns != 0 {
		seen := map[string]bool{}
		emit := func(col Column, local bool) {
			key := strings.ToLower(col.Name)
			if seen[key] {
				return
			}
			seen[key] = true
			bonus := 0
			if local {
				bonus += 50
			}
			cov := cat.coverageBadge(ColumnCoverageKey(col.Schema, col.Relation, col.Name))
			add(Candidate{
				Display: col.Name, Insert: insertIdent(col.Name), Kind: KColumn,
				Detail: col.Type, Coverage: cov, score: bonus,
			})
		}
		if len(ctx.scope) > 0 {
			for _, sr := range ctx.scope {
				for _, col := range cat.columnsOf(sr.schema, sr.name) {
					emit(col, true)
				}
				// Derived tables supply their own output columns.
				for _, name := range sr.derivedCols {
					emit(Column{Name: name}, true)
				}
			}
		}
		if len(ctx.scope) == 0 && partial != "" {
			// Without a FROM clause, avoid enumerating every column on each keystroke. Leave
			// quoted case matching to rank.
			lp := strings.ToLower(strings.TrimPrefix(partial, `"`))
			for _, col := range cat.Columns {
				if strings.HasPrefix(strings.ToLower(col.Name), lp) {
					emit(col, false)
				}
			}
		}
	}

	if ctx.expect&eFunctions != 0 {
		fromPos := ctx.expect&eCTE != 0
		var funcs []Function
		if len(ctx.scope) == 1 && ctx.scope[0].schema != "" && ctx.scope[0].name == "" {
			funcs = cat.functionsInSchema(ctx.scope[0].schema)
		} else {
			funcs = cat.Functions
		}
		schemaScoped := len(ctx.scope) == 1 && ctx.scope[0].schema != "" && ctx.scope[0].name == ""
		for _, f := range funcs {
			if fromPos && !f.RetSet {
				continue
			}
			// Hide built-ins on empty input unless the user explicitly browses their schema or
			// requests system objects.
			if partial == "" && !schemaScoped && !cat.IncludeSystem && IsSystemSchema(f.Schema) {
				continue
			}
			add(Candidate{
				Display: f.Name, Insert: funcInsert(f, insertIdent), Kind: KFunction,
				Detail: f.Signature, score: schemaBonus(cat, f.Schema),
			})
		}
	}

	if ctx.expect&eKeywords != 0 {
		for _, kw := range grammarSpecials {
			add(Candidate{Display: kw, Insert: kw, Kind: KKeyword})
		}
		for _, kw := range cat.Keywords {
			add(Candidate{Display: kw, Insert: kw, Kind: KKeyword})
		}
	}
	return out
}

func funcInsert(f Function, insertIdent func(string) string) string {
	name := insertIdent(f.Name)
	if f.NoParen {
		return name
	}
	if f.MinArgs == 0 {
		return name + "()"
	}
	return name + "("
}

func schemaBonus(cat *Catalog, schema string) int {
	if schema == "pg_catalog" || schema == "information_schema" {
		return 0
	}
	if cat.onSearchPath(schema) {
		if r, ok := cat.inPathRank[schema]; ok {
			return 30 - r
		}
		return 20
	}
	return 5
}

func relKindName(k string) string {
	switch k {
	case "r":
		return "table"
	case "v":
		return "view"
	case "m":
		return "matview"
	case "p":
		return "partitioned"
	case "f":
		return "foreign"
	case "i":
		return "index"
	case "S":
		return "sequence"
	}
	return "relation"
}

func rank(cands []Candidate, partial string) []Candidate {
	lp := strings.ToLower(partial)
	upper := isUpper(partial)
	// A leading double quote makes prefix matching case-sensitive.
	quoted := strings.HasPrefix(partial, `"`)
	out := make([]Candidate, 0, len(cands))
	seen := map[string]bool{}
	for _, c := range cands {
		ins := c.Insert
		// Follow the typed keyword case, e.g. SEL becomes SELECT.
		if c.Kind == KKeyword && upper {
			ins = strings.ToUpper(ins)
			c.Insert = ins
			c.Display = strings.ToUpper(c.Display)
		}
		if quoted {
			if !strings.HasPrefix(ins, partial) {
				continue
			}
		} else if !strings.HasPrefix(strings.ToLower(ins), lp) {
			continue
		}
		dedupe := string(rune(c.Kind)) + "\x00" + ins
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		s := c.score
		if strings.HasPrefix(ins, partial) {
			s += 5
		}
		// Exact name matches take precedence over scope bonuses.
		if partial != "" && strings.EqualFold(c.Display, partial) {
			s += 100
		}
		switch c.Kind {
		case KColumn:
			s += 8
		case KRelation:
			s += 6
		case KFunction:
			s += 4
		case KSchema:
			s += 5
		}
		c.score = s
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		if len(out[i].Display) != len(out[j].Display) {
			return len(out[i].Display) < len(out[j].Display)
		}
		return out[i].Display < out[j].Display
	})
	return out
}

func isUpper(s string) bool {
	has := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			return false
		}
		if c >= 'A' && c <= 'Z' {
			has = true
		}
	}
	return has
}
