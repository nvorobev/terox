package repl

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/chzyer/readline"

	"terox/internal/complete"
	"terox/internal/ui"
)

const (
	cReset   = "\x1b[0m"
	cKeyword = "\x1b[36m"
	cString  = "\x1b[32m"
	cNumber  = "\x1b[33m"
	cComment = "\x1b[90m"
	cMeta    = "\x1b[35m"
	cGhost   = "\x1b[90m"
)

// Fallback display width when terminal dimensions are unavailable.
const ghostMaxLine = 40

var hlKeywords = func() map[string]bool {
	words := []string{
		"select", "from", "where", "order", "by", "group", "having", "limit",
		"offset", "join", "left", "right", "inner", "outer", "cross", "full",
		"on", "using", "and", "or", "not", "in", "exists", "any", "all",
		"between", "like", "ilike", "is", "null", "insert", "into", "values",
		"update", "set", "delete", "returning", "with", "recursive", "union",
		"intersect", "except", "distinct", "as", "asc", "desc", "nulls", "first",
		"last", "case", "when", "then", "else", "end", "cast", "begin", "commit",
		"rollback", "savepoint", "explain", "analyze", "verbose", "create",
		"table", "index", "view", "unique", "concurrently", "alter", "drop",
		"add", "column", "primary", "key", "foreign", "references", "check",
		"default", "for", "share", "window", "partition", "over", "filter",
		"truncate", "vacuum", "reindex", "grant", "revoke", "role", "true",
		"false", "exists", "ilike",
	}
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}()

func highlightSQL(s string) string {
	var b strings.Builder
	toks := complete.Lex(s)
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.Kind {
		case complete.TBackslash:
			if (t.Start == 0 || (i > 0 && toks[i-1].Kind == complete.TWhitespace)) &&
				i+1 < len(toks) && toks[i+1].Kind == complete.TWord {
				b.WriteString(cMeta + t.Text + toks[i+1].Text + cReset)
				i++
			} else {
				b.WriteString(t.Text)
			}
		case complete.TWord:
			if hlKeywords[strings.ToLower(t.Text)] {
				b.WriteString(cKeyword + t.Text + cReset)
			} else {
				b.WriteString(t.Text)
			}
		case complete.TNumber, complete.TParam:
			b.WriteString(cNumber + t.Text + cReset)
		case complete.TString, complete.TDollar:
			b.WriteString(cString + t.Text + cReset)
		case complete.TComment:
			b.WriteString(cComment + t.Text + cReset)
		case complete.TIncomplete:
			col := cString
			if strings.HasPrefix(t.Text, "/*") {
				col = cComment
			}
			b.WriteString(col + t.Text + cReset)
		default:
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

type painter struct {
	r    *REPL
	comp *completer
}

func (p *painter) Paint(line []rune, pos int) []rune {
	if !ui.Enabled {
		return line
	}
	out := highlightSQL(string(line))
	// Backspace cannot reliably cross a soft wrap.
	// Keep the entire inline hint short of the right margin.
	if p.r.suggest && pos == len(line) && len(line) > 0 {
		avail := ghostMaxLine - len(line)
		if w := readline.GetScreenWidth(); w > 0 {
			avail = w - p.r.promptWidth() - len(line) - 1
		}
		if ghost, annot := p.comp.ghostHint(string(line)); ghost != "" {
			gw := len([]rune(ghost))
			if gw <= avail {
				shown := cGhost + ghost
				vis := gw
				// Include the annotation in the same display width budget.
				if aw := len([]rune(annot)); aw > 0 && gw+aw <= avail {
					shown += cReset + cComment + annot
					vis += aw
				}
				out += shown + cReset + strings.Repeat("\b", vis)
			}
		}
	}
	return []rune(out)
}

func (r *REPL) promptWidth() int {
	return lipgloss.Width(r.contextLabel()+" "+r.statusPlain()) + len(" => ")
}
