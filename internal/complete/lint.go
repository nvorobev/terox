package complete

import "strings"

// RelationIssue identifies an unresolved reference in FROM or JOIN.
type RelationIssue struct {
	Schema string
	Name   string
	Reason string
}

// Qualified returns the reference with its original schema qualification.
func (i RelationIssue) Qualified() string {
	if i.Schema != "" {
		return i.Schema + "." + i.Name
	}
	return i.Name
}

// LintRelations reports unresolved references only when a catalog is available. It skips CTEs,
// derived tables and function calls and accepts known relations outside the search path.
func LintRelations(sql string, cat *Catalog) []RelationIssue {
	if cat == nil || len(cat.Relations) == 0 {
		return nil
	}
	sig := significant(Lex(sql))
	scope := gatherScope(sig)
	if len(scope) == 0 {
		return nil
	}
	funcCall := map[string]bool{}
	for i := 0; i+1 < len(sig); i++ {
		if (sig[i].Kind == TWord || sig[i].Kind == TQIdent) &&
			sig[i+1].Kind == TPunct && sig[i+1].Text == "(" {
			funcCall[strings.ToLower(identName(sig[i]))] = true
		}
	}
	cteNames := map[string]bool{}
	for _, sr := range scope {
		if sr.isCTE {
			cteNames[strings.ToLower(sr.name)] = true
		}
	}
	var out []RelationIssue
	seen := map[string]bool{}
	for _, sr := range scope {
		if sr.isCTE || sr.isDerived || sr.name == "" {
			continue
		}
		lname := strings.ToLower(sr.name)
		if cteNames[lname] || funcCall[lname] {
			continue
		}
		key := strings.ToLower(sr.schema) + "." + lname
		if seen[key] {
			continue
		}
		seen[key] = true
		if sr.schema != "" {
			switch {
			case !cat.isSchema(sr.schema):
				out = append(out, RelationIssue{Schema: sr.schema, Name: sr.name, Reason: "unknown-schema"})
			case !cat.HasRelation(sr.schema, sr.name):
				out = append(out, RelationIssue{Schema: sr.schema, Name: sr.name, Reason: "unknown-relation"})
			}
			continue
		}
		if !cat.HasRelation("", sr.name) {
			out = append(out, RelationIssue{Name: sr.name, Reason: "unknown-relation"})
		}
	}
	return out
}

// RelationIssueSpans returns byte ranges in sql of every reference to the
// relations reported by LintRelations, for underlining in an editor.
func RelationIssueSpans(sql string, issues []RelationIssue) [][2]int {
	if len(issues) == 0 {
		return nil
	}
	sig := significant(Lex(sql))
	var out [][2]int
	for i, tok := range sig {
		if tok.Kind != TWord && tok.Kind != TQIdent {
			continue
		}
		name := strings.ToLower(identName(tok))
		for _, issue := range issues {
			if name != strings.ToLower(issue.Name) {
				continue
			}
			qualified := i >= 2 && sig[i-1].Kind == TPunct && sig[i-1].Text == "." && (sig[i-2].Kind == TWord || sig[i-2].Kind == TQIdent)
			if issue.Schema == "" && qualified {
				continue
			}
			if issue.Schema != "" && (!qualified || !strings.EqualFold(identName(sig[i-2]), issue.Schema)) {
				continue
			}
			start := tok.Start
			if qualified {
				start = sig[i-2].Start
			}
			out = append(out, [2]int{start, tok.End})
			break
		}
	}
	return out
}
