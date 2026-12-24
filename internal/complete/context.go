package complete

import "strings"

func significant(toks []Token) []Token {
	out := make([]Token, 0, len(toks))
	for _, t := range toks {
		if t.Kind == TWhitespace || t.Kind == TComment {
			continue
		}
		out = append(out, t)
	}
	return out
}

func lowerWord(t Token) string {
	switch t.Kind {
	case TWord:
		return strings.ToLower(t.Text)
	case TQIdent:
		// Quoted identifiers are case-sensitive.
		return identName(t)
	}
	return ""
}

func identName(t Token) string {
	switch t.Kind {
	case TWord:
		return t.Text
	case TQIdent:
		s := strings.TrimPrefix(t.Text, `"`)
		s = strings.TrimSuffix(s, `"`)
		return strings.ReplaceAll(s, `""`, `"`)
	case TIncomplete:
		return strings.TrimPrefix(t.Text, `"`)
	}
	return t.Text
}

func analyzePrefix(toks []Token, head string) (replaceStart int, partial string, quals []string) {
	replaceStart = len(head)
	i := len(toks) - 1
	if i >= 0 && toks[i].End == len(head) {
		t := toks[i]
		if t.Kind == TWord || t.Kind == TQIdent ||
			(t.Kind == TIncomplete && strings.HasPrefix(t.Text, `"`)) {
			partial = t.Text
			replaceStart = t.Start
			i--
		}
	}
	// Walk backwards over dotted names, allowing whitespace around the dots.
	prev := func(k int) int {
		for k >= 0 && (toks[k].Kind == TWhitespace || toks[k].Kind == TComment) {
			k--
		}
		return k
	}
	i = prev(i)
	for i >= 1 && toks[i].Kind == TPunct && toks[i].Text == "." {
		j := prev(i - 1)
		if j < 0 || (toks[j].Kind != TWord && toks[j].Kind != TQIdent) {
			break
		}
		quals = append([]string{identName(toks[j])}, quals...)
		i = prev(j - 1)
	}
	return replaceStart, partial, quals
}

type scopeRel struct {
	schema, name, alias string
	isCTE               bool
	isDerived           bool
	derivedCols         []string
}

var clauseStop = map[string]bool{
	"where": true, "group": true, "order": true, "having": true, "limit": true,
	"offset": true, "returning": true, "set": true, "values": true, "on": true,
	"using": true, "union": true, "intersect": true, "except": true, "window": true,
	"fetch": true, "for": true, "into": true, ";": true,
}

var joinWords = map[string]bool{
	"join": true, "left": true, "right": true, "inner": true, "outer": true,
	"cross": true, "full": true, "natural": true, "lateral": true,
}

// A complete table reference admits clause keywords as well as an alias.
var clauseContinuationKeywords = []string{
	"where", "group by", "order by", "having", "limit", "offset",
	"join", "left join", "right join", "inner join", "cross join", "full join",
	"on", "using", "union", "union all", "intersect", "except", "as", "window",
	"fetch", "for update", "for share",
}

var selectListContinuation = []string{
	"from", "as", "into", "union", "union all", "intersect", "except",
}

func afterCompleteSelectItem(sig []Token) bool {
	if len(sig) == 0 {
		return false
	}
	t := sig[len(sig)-1]
	switch t.Kind {
	case TWord:
		switch strings.ToLower(t.Text) {
		case "select", "distinct", "all", "as", "and", "or", "not",
			"case", "when", "then", "else", "in", "like", "between":
			return false
		}
		return true
	case TNumber, TString:
		return true
	case TPunct:
		return t.Text == ")"
	case TOp:
		return t.Text == "*"
	}
	return false
}

func inImmediateTableSlot(sig []Token) bool {
	if len(sig) == 0 {
		return true
	}
	t := sig[len(sig)-1]
	if t.Kind == TPunct && t.Text == "," {
		return true
	}
	if t.Kind == TWord {
		w := strings.ToLower(t.Text)
		if w == "from" || w == "join" || w == "using" || joinWords[w] {
			return true
		}
	}
	return false
}

func gatherScope(sig []Token) []scopeRel {
	low := make([]string, len(sig))
	for i, t := range sig {
		low[i] = lowerWord(t)
	}
	var out []scopeRel

	// WITH names can have a column list and an optional
	// MATERIALIZED or NOT MATERIALIZED modifier.
	if len(low) > 0 && low[0] == "with" {
		i := 1
		if i < len(low) && low[i] == "recursive" {
			i++
		}
		depth := 0
		for i < len(sig) {
			if sig[i].Kind == TPunct && sig[i].Text == "(" {
				depth++
				i++
				continue
			}
			if sig[i].Kind == TPunct && sig[i].Text == ")" {
				if depth > 0 {
					depth--
				}
				i++
				continue
			}
			if depth == 0 {
				if low[i] == "select" || low[i] == "insert" || low[i] == "update" ||
					low[i] == "delete" || low[i] == "merge" {
					break
				}
				if sig[i].Kind == TWord || sig[i].Kind == TQIdent {
					name := identName(sig[i])
					j := i + 1
					if j < len(sig) && sig[j].Kind == TPunct && sig[j].Text == "(" {
						d := 1
						j++
						for j < len(sig) && d > 0 {
							if sig[j].Kind == TPunct && sig[j].Text == "(" {
								d++
							} else if sig[j].Kind == TPunct && sig[j].Text == ")" {
								d--
							}
							j++
						}
					}
					if j < len(sig) && lowerWord(sig[j]) == "as" {
						out = append(out, scopeRel{name: name, alias: name, isCTE: true})
					}
				}
			}
			i++
		}
	}

	readRef := func(i int) (scopeRel, int) {
		var sr scopeRel
		if sig[i].Kind != TWord && sig[i].Kind != TQIdent {
			return sr, i + 1
		}
		sr.name = identName(sig[i])
		i++
		if i+1 < len(sig) && sig[i].Kind == TPunct && sig[i].Text == "." &&
			(sig[i+1].Kind == TWord || sig[i+1].Kind == TQIdent) {
			sr.schema = sr.name
			sr.name = identName(sig[i+1])
			i += 2
		}
		if i < len(sig) && low[i] == "as" {
			i++
			if i < len(sig) && (sig[i].Kind == TWord || sig[i].Kind == TQIdent) {
				sr.alias = identName(sig[i])
				i++
			}
		} else if i < len(sig) && (sig[i].Kind == TWord || sig[i].Kind == TQIdent) &&
			!clauseStop[low[i]] && !joinWords[low[i]] && low[i] != "on" {
			sr.alias = identName(sig[i])
			i++
		}
		if sr.alias == "" {
			sr.alias = sr.name
		}
		return sr, i
	}

	for i := 0; i < len(sig); i++ {
		w := low[i]
		switch w {
		case "from", "join", "using", "update", "into":
		default:
			continue
		}
		j := i + 1
		// A comma can introduce another FROM item without a JOIN keyword.
		for j < len(sig) {
			if low[j] == "lateral" {
				j++
				continue
			}
			if sig[j].Kind == TPunct && sig[j].Text == "(" {
				if sr, nj, ok := readDerived(sig, low, j); ok {
					out = append(out, sr)
					j = nj
				} else {
					j = skipParenGroup(sig, j) // Always advance on incomplete aliases.
				}
				if j < len(sig) && sig[j].Kind == TPunct && sig[j].Text == "," {
					j++
					continue
				}
				break
			}
			if low[j] != "" && (clauseStop[low[j]] || joinWords[low[j]]) {
				break
			}
			var sr scopeRel
			sr, j = readRef(j)
			if sr.name != "" {
				out = append(out, sr)
			}
			if j < len(sig) && sig[j].Kind == TPunct && sig[j].Text == "," {
				j++
				continue
			}
			break
		}
	}
	return out
}

func matchParen(sig []Token, open int) int {
	depth := 0
	for i := open; i < len(sig); i++ {
		if sig[i].Kind == TPunct && sig[i].Text == "(" {
			depth++
		} else if sig[i].Kind == TPunct && sig[i].Text == ")" {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func skipParenGroup(sig []Token, open int) int {
	if c := matchParen(sig, open); c >= 0 {
		return c + 1
	}
	return len(sig)
}

func readDerived(sig []Token, low []string, open int) (scopeRel, int, bool) {
	closeIdx := matchParen(sig, open)
	if closeIdx < 0 {
		return scopeRel{}, open, false
	}
	inner := sig[open+1 : closeIdx]
	j := closeIdx + 1
	if j < len(sig) && low[j] == "as" {
		j++
	}
	if j >= len(sig) || (sig[j].Kind != TWord && sig[j].Kind != TQIdent) ||
		clauseStop[low[j]] || joinWords[low[j]] || low[j] == "on" {
		return scopeRel{}, j, false
	}
	alias := identName(sig[j])
	j++
	cols := derivedOutputCols(inner)
	// An explicit alias list overrides names inferred from the subquery.
	if j < len(sig) && sig[j].Kind == TPunct && sig[j].Text == "(" {
		if explicit := parenIdentList(sig, j); explicit != nil {
			cols = explicit
		}
		j = skipParenGroup(sig, j)
	}
	return scopeRel{name: alias, alias: alias, isDerived: true, derivedCols: cols}, j, true
}

func parenIdentList(sig []Token, open int) []string {
	closeIdx := matchParen(sig, open)
	if closeIdx < 0 {
		return nil
	}
	var out []string
	for i := open + 1; i < closeIdx; i++ {
		switch {
		case sig[i].Kind == TWord || sig[i].Kind == TQIdent:
			out = append(out, identName(sig[i]))
		case sig[i].Kind == TPunct && sig[i].Text == ",":
		default:
			return nil
		}
	}
	return out
}

var stopOutputList = map[string]bool{
	"from": true, "where": true, "group": true, "order": true, "having": true,
	"limit": true, "offset": true, "union": true, "intersect": true, "except": true,
	"window": true, "for": true, "fetch": true,
}

// Infer only names that can be determined without consulting the server.
func derivedOutputCols(inner []Token) []string {
	low := make([]string, len(inner))
	for i, t := range inner {
		low[i] = lowerWord(t)
	}
	i := 0
	if i >= len(inner) || low[i] != "select" {
		return nil
	}
	i++
	if i < len(inner) && (low[i] == "distinct" || low[i] == "all") {
		i++
		if i < len(inner) && low[i] == "on" && i+1 < len(inner) &&
			inner[i+1].Kind == TPunct && inner[i+1].Text == "(" {
			i = skipParenGroup(inner, i+1)
		}
	}
	var cols []string
	depth := 0
	itemStart := i
	flush := func(end int) {
		if name := outputColName(inner[itemStart:end], low[itemStart:end]); name != "" {
			cols = append(cols, name)
		}
	}
	for ; i < len(inner); i++ {
		switch {
		case inner[i].Kind == TPunct && inner[i].Text == "(":
			depth++
		case inner[i].Kind == TPunct && inner[i].Text == ")":
			if depth > 0 {
				depth--
			}
		case depth == 0 && inner[i].Kind == TPunct && inner[i].Text == ",":
			flush(i)
			itemStart = i + 1
		case depth == 0 && stopOutputList[low[i]]:
			flush(i)
			return cols
		}
	}
	flush(len(inner))
	return cols
}

var reservedOutputWord = map[string]bool{
	"null": true, "true": true, "false": true,
}

func outputColName(item []Token, low []string) string {
	if len(item) == 0 {
		return ""
	}
	depth := 0
	for i := 0; i < len(item); i++ {
		switch {
		case item[i].Kind == TPunct && item[i].Text == "(":
			depth++
		case item[i].Kind == TPunct && item[i].Text == ")":
			if depth > 0 {
				depth--
			}
		case depth == 0 && low[i] == "as":
			if i+1 < len(item) && (item[i+1].Kind == TWord || item[i+1].Kind == TQIdent) {
				return identName(item[i+1])
			}
			return ""
		}
	}
	for _, t := range item {
		switch {
		case t.Kind == TWord || t.Kind == TQIdent:
		case t.Kind == TPunct && t.Text == ".":
		default:
			return "" // Expressions and wildcards need catalog or server information.
		}
	}
	last := item[len(item)-1]
	if last.Kind != TWord && last.Kind != TQIdent {
		return ""
	}
	name := identName(last)
	if reservedOutputWord[strings.ToLower(name)] {
		return ""
	}
	return name
}

// The INSERT column list is inside unmatched parentheses.
// A top-level clause scan would miss it.
func insertColumnTarget(sig []Token, low []string) (scopeRel, bool) {
	intoIdx, depth := -1, 0
	for i := range sig {
		switch {
		case sig[i].Kind == TPunct && sig[i].Text == "(":
			depth++
		case sig[i].Kind == TPunct && sig[i].Text == ")":
			if depth > 0 {
				depth--
			}
		}
		if depth == 0 && intoIdx == -1 && low[i] == "into" {
			intoIdx = i
		}
	}
	if intoIdx == -1 {
		return scopeRel{}, false
	}
	j := intoIdx + 1
	if j >= len(sig) || (sig[j].Kind != TWord && sig[j].Kind != TQIdent) {
		return scopeRel{}, false
	}
	var rel scopeRel
	rel.name = identName(sig[j])
	j++
	if j+1 < len(sig) && sig[j].Kind == TPunct && sig[j].Text == "." &&
		(sig[j+1].Kind == TWord || sig[j+1].Kind == TQIdent) {
		rel.schema = rel.name
		rel.name = identName(sig[j+1])
		j += 2
	}
	if j >= len(sig) || sig[j].Kind != TPunct || sig[j].Text != "(" {
		return scopeRel{}, false
	}
	// The cursor is inside the INSERT column list only
	// while its opening parenthesis remains unmatched.
	d := 0
	for k := j; k < len(sig); k++ {
		if sig[k].Kind == TPunct && sig[k].Text == "(" {
			d++
		} else if sig[k].Kind == TPunct && sig[k].Text == ")" {
			d--
		}
	}
	if d <= 0 {
		return scopeRel{}, false
	}
	rel.alias = rel.name
	return rel, true
}

type expectKind int

const (
	eRelations expectKind = 1 << iota
	eColumns
	eFunctions
	eKeywords
	eSchemas
	eNewName // CREATE expects a new name, not an existing object.
	eTopLevel
	eCTE
)

type ctxResult struct {
	expect      expectKind
	scope       []scopeRel
	keywords    []string
	schemaDrill bool
}

var topLevelCommands = []string{
	"select", "insert", "update", "delete", "merge", "with",
	"create", "alter", "drop", "truncate", "comment",
	"grant", "revoke", "explain", "analyze", "vacuum", "reindex", "cluster",
	"copy", "begin", "commit", "rollback", "savepoint", "set", "show", "call",
	"refresh", "table", "values",
}

func pairKeywords(prev1, prev2 string) []string {
	switch prev1 {
	case "order", "group", "partition":
		return []string{"by"}
	case "nulls":
		return []string{"first", "last"}
	case "is":
		return []string{"null", "not", "true", "false", "unknown", "distinct"}
	case "for":
		return []string{"update", "share", "no key update", "key share", "no", "key"}
	case "union", "intersect", "except":
		return []string{"all", "select"}
	case "insert":
		return []string{"into"}
	case "delete":
		return []string{"from"}
	case "left", "right", "full":
		return []string{"join", "outer join"}
	case "inner", "cross":
		return []string{"join"}
	case "primary", "foreign":
		return []string{"key"}
	case "not":
		if prev2 == "is" {
			return []string{"null", "true", "false", "distinct"}
		}
	}
	return nil
}

func classify(sigAll, scopeSig []Token, partialPresent bool, quals []string, cat *Catalog) ctxResult {
	// The partial token under the cursor is already excluded.
	sig := sigAll
	if partialPresent && len(sig) > 0 {
		last := sig[len(sig)-1]
		if last.Kind == TWord || last.Kind == TQIdent ||
			(last.Kind == TIncomplete && strings.HasPrefix(last.Text, `"`)) {
			sig = sig[:len(sig)-1]
		}
	}
	// Remove the qualifier before matching the preceding SQL grammar.
	for n := 0; n < len(quals); n++ {
		if len(sig) >= 2 && sig[len(sig)-1].Kind == TPunct && sig[len(sig)-1].Text == "." {
			sig = sig[:len(sig)-2]
		} else if len(sig) >= 1 && sig[len(sig)-1].Kind == TPunct && sig[len(sig)-1].Text == "." {
			sig = sig[:len(sig)-1]
		}
	}

	scope := gatherScope(scopeSig)

	if len(quals) > 0 {
		return classifyQualified(quals, scope, cat)
	}

	low := make([]string, len(sig))
	for i, t := range sig {
		low[i] = lowerWord(t)
	}

	if len(nonPunct(low)) == 0 {
		return ctxResult{expect: eTopLevel}
	}

	// Match specific token sequences before the broader clause rules.
	p1, p2 := lastTwo(low)
	if ks := pairKeywords(p1, p2); ks != nil {
		return ctxResult{keywords: ks}
	}

	stmt := statementKind(low)
	clause, prevWord := currentClause(sig, low)

	if stmt == "insert" {
		if rel, ok := insertColumnTarget(sig, low); ok {
			return ctxResult{expect: eColumns, scope: []scopeRel{rel}}
		}
	}

	switch clause {
	case "from", "join", "into-target", "update", "truncate", "references":
		// CREATE TABLE declares a name rather than referencing a relation.
		if (clause == "into-target" || clause == "update" || clause == "truncate") && stmt == "create" {
			return ctxResult{expect: eNewName}
		}
		res := ctxResult{expect: eRelations | eCTE | eFunctions | eSchemas, scope: scope}
		if !inImmediateTableSlot(sig) {
			switch clause {
			case "from", "join":
				res.keywords = clauseContinuationKeywords
			case "update":
				res.keywords = []string{"set"}
			}
		}
		return res
	case "using":
		// DELETE and MERGE take a relation after USING; JOIN takes a column list.
		if stmt == "delete" || stmt == "merge" {
			res := ctxResult{expect: eRelations | eCTE | eFunctions | eSchemas, scope: scope}
			if !inImmediateTableSlot(sig) {
				res.keywords = clauseContinuationKeywords
			}
			return res
		}
		return ctxResult{expect: eColumns | eFunctions | eKeywords, scope: scope}
	case "table-kw":
		if stmt == "create" {
			return ctxResult{expect: eNewName}
		}
		return ctxResult{expect: eRelations | eCTE, scope: scope}
	case "select-list":
		res := ctxResult{expect: eColumns | eFunctions | eKeywords, scope: scope}
		if afterCompleteSelectItem(sig) {
			res.keywords = selectListContinuation
		}
		return res
	case "where", "having", "on", "set", "returning", "groupby", "orderby", "conflict-cols":
		return ctxResult{expect: eColumns | eFunctions | eKeywords, scope: scope}
	case "values":
		return ctxResult{expect: eColumns | eFunctions, scope: scope}
	case "create-kw":
		return ctxResult{keywords: []string{
			"table", "index", "unique index", "view", "materialized view",
			"sequence", "schema", "database", "extension", "function", "role"}}
	case "explain-opts":
		return ctxResult{keywords: []string{
			"analyze", "verbose", "costs", "settings", "buffers", "wal", "timing",
			"summary", "format", "generic_plan", "serialize", "memory"}}
	}

	_ = prevWord
	if len(scope) > 0 {
		return ctxResult{expect: eColumns | eFunctions | eKeywords, scope: scope}
	}
	return ctxResult{expect: eKeywords | eRelations | eFunctions}
}

func classifyQualified(quals []string, scope []scopeRel, cat *Catalog) ctxResult {
	last := quals[len(quals)-1]
	// An explicit schema must bypass search_path resolution.
	if cat != nil && len(quals) >= 2 && cat.isSchema(quals[len(quals)-2]) {
		return ctxResult{expect: eColumns, scope: []scopeRel{{schema: quals[len(quals)-2], name: last}}}
	}
	if cat != nil && len(quals) == 1 && (cat.onSearchPath(last) || cat.isSchema(last)) {
		return ctxResult{expect: eRelations | eFunctions, scope: []scopeRel{{schema: last}}, schemaDrill: true}
	}
	for _, sr := range scope {
		if strings.EqualFold(sr.alias, last) || strings.EqualFold(sr.name, last) {
			return ctxResult{expect: eColumns, scope: []scopeRel{sr}}
		}
	}
	return ctxResult{expect: eColumns, scope: []scopeRel{{name: last}}}
}

func (c *Catalog) isSchema(name string) bool {
	c.index()
	if c.schemaSet[name] {
		return true
	}
	for s := range c.schemaSet {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

func nonPunct(low []string) []string {
	var out []string
	for _, w := range low {
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

func lastTwo(low []string) (p1, p2 string) {
	words := nonPunct(low)
	if len(words) >= 1 {
		p1 = words[len(words)-1]
	}
	if len(words) >= 2 {
		p2 = words[len(words)-2]
	}
	return
}

func statementKind(low []string) string {
	for _, w := range low {
		switch w {
		case "select", "insert", "update", "delete", "merge", "create", "alter",
			"drop", "truncate", "explain", "with", "grant", "revoke", "copy":
			if w == "with" {
				continue
			}
			return w
		}
	}
	return ""
}

func currentClause(sig []Token, low []string) (clause, prevWord string) {
	depth := 0
	// Ignore clauses in nested expressions that have closed before the cursor.
	depthAt := make([]int, len(sig))
	for i, t := range sig {
		if t.Kind == TPunct && t.Text == "(" {
			depthAt[i] = depth
			depth++
			continue
		}
		if t.Kind == TPunct && t.Text == ")" {
			if depth > 0 {
				depth--
			}
			depthAt[i] = depth
			continue
		}
		depthAt[i] = depth
	}
	cur := depth
	for i := len(sig) - 1; i >= 0; i-- {
		if depthAt[i] != cur {
			continue
		}
		w := low[i]
		if w == "" {
			continue
		}
		if i > 0 {
			prevWord = low[i-1]
		}
		switch w {
		case "from":
			return "from", prevWord
		case "join":
			return "join", prevWord
		case "using":
			return "using", prevWord
		case "into":
			return "into-target", prevWord
		case "update":
			return "update", prevWord
		case "truncate":
			return "truncate", prevWord
		case "references":
			return "references", prevWord
		case "where":
			return "where", prevWord
		case "having":
			return "having", prevWord
		case "on":
			return "on", prevWord
		case "set":
			return "set", prevWord
		case "returning":
			return "returning", prevWord
		case "select":
			return "select-list", prevWord
		case "values":
			return "values", prevWord
		case "by":
			if prevWord == "order" {
				return "orderby", prevWord
			}
			if prevWord == "group" {
				return "groupby", prevWord
			}
		case "table":
			return "table-kw", prevWord
		case "create":
			return "create-kw", prevWord
		case "explain":
			return "explain-opts", prevWord
		case "conflict":
			return "conflict-cols", prevWord
		}
	}
	return "", prevWord
}
