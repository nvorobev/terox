package pgquery

import "strings"

// Kind classifies a lexical token.
type Kind int

const (
	Whitespace Kind = iota
	Word
	QuotedIdent  // Double-quoted or Unicode-escaped identifier.
	Number       // 42, 3.14, 1e9
	String       // '...', E'...', U&'...'
	DollarString // $tag$...$tag$
	Param
	Punct // ( ) , . ; [ ]
	Operator
	Comment
	Backslash
	Incomplete // Unterminated token at end of input.
)

// Token records a lexeme and its byte offsets in the original SQL.
type Token struct {
	Kind       Kind
	Text       string
	Start, End int
}

// Lex tokenizes PostgreSQL input, including incomplete editor text.
func Lex(s string) []Token {
	var toks []Token
	i, n := 0, len(s)
	add := func(k Kind, start, end int) {
		toks = append(toks, Token{Kind: k, Text: s[start:end], Start: start, End: end})
	}
	for i < n {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			j := i
			for j < n && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r' || s[j] == '\f' || s[j] == '\v') {
				j++
			}
			add(Whitespace, i, j)
			i = j
		case c == '-' && i+1 < n && s[i+1] == '-':
			j := ScanLineComment(s, i)
			add(Comment, i, j)
			i = j
		case c == '/' && i+1 < n && s[i+1] == '*':
			end, ok := ScanBlockComment(s, i)
			if ok {
				add(Comment, i, end)
			} else {
				add(Incomplete, i, n)
			}
			i = end
		case c == '\'':
			end, ok := ScanQuoted(s, i, false)
			emitQuoted(add, String, i, end, ok, n)
			i = end
		case c == '"':
			end, ok := ScanQuoted(s, i, false)
			emitQuoted(add, QuotedIdent, i, end, ok, n)
			i = end
		case IsEscapeStringStart(s, i+1):
			// E starts an escape string only at a token boundary.
			end, ok := ScanQuoted(s, i+1, true)
			emitQuoted(add, String, i, end, ok, n)
			i = end
		case IsUAmpStart(s, i):
			k := String
			if s[i+2] == '"' {
				k = QuotedIdent
			}
			end, ok := ScanQuoted(s, i+2, false)
			emitQuoted(add, k, i, end, ok, n)
			i = end
		case c == '$':
			if tag, end, terminated, ok := ScanDollar(s, i); ok {
				if terminated {
					add(DollarString, i, end)
				} else {
					add(Incomplete, i, n)
				}
				i = end
				_ = tag
			} else if i+1 < n && s[i+1] >= '0' && s[i+1] <= '9' {
				j := i + 1
				for j < n && s[j] >= '0' && s[j] <= '9' {
					j++
				}
				add(Param, i, j)
				i = j
			} else {
				add(Operator, i, i+1)
				i++
			}
		case c >= '0' && c <= '9':
			j := i
			for j < n && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.' || s[j] == 'e' || s[j] == 'E' ||
				((s[j] == '+' || s[j] == '-') && j > i && (s[j-1] == 'e' || s[j-1] == 'E'))) {
				j++
			}
			add(Number, i, j)
			i = j
		case IsIdentStart(c):
			j := i
			for j < n && IsIdentCont(s[j]) {
				j++
			}
			add(Word, i, j)
			i = j
		case c == '(' || c == ')' || c == ',' || c == '.' || c == ';' || c == '[' || c == ']':
			add(Punct, i, i+1)
			i++
		case c == '\\':
			add(Backslash, i, i+1)
			i++
		case IsOpByte(c):
			j := i
			for j < n && IsOpByte(s[j]) {
				// A comment opener ends an operator even without intervening whitespace.
				if s[j] == '-' && j+1 < n && s[j+1] == '-' {
					break
				}
				if s[j] == '/' && j+1 < n && s[j+1] == '*' {
					break
				}
				j++
			}
			add(Operator, i, j)
			i = j
		default:
			add(Operator, i, i+1)
			i++
		}
	}
	return toks
}

func emitQuoted(add func(Kind, int, int), k Kind, start, end int, terminated bool, n int) {
	if terminated {
		add(k, start, end)
	} else {
		add(Incomplete, start, n)
	}
}

// TrailingState describes the lexical context at the cursor.
type TrailingState int

const (
	StateCode TrailingState = iota
	StateString
	StateComment
	StateQIdent
)

// TrailingStateOf reports whether input ends inside a literal, identifier or comment.
func TrailingStateOf(s string) TrailingState {
	toks := Lex(s)
	if len(toks) == 0 {
		return StateCode
	}
	last := toks[len(toks)-1]
	if last.End != len(s) {
		return StateCode
	}
	switch last.Kind {
	case Incomplete:
		switch {
		case strings.HasPrefix(last.Text, "/*"):
			return StateComment
		case strings.HasPrefix(last.Text, `"`),
			strings.HasPrefix(strings.ToUpper(last.Text), `U&"`):
			return StateQIdent
		default:
			return StateString // ' E' U&' $tag$
		}
	case Comment:
		// A line comment remains active until the newline, even at the end of the editor buffer.
		if strings.HasPrefix(last.Text, "--") {
			return StateComment
		}
	}
	return StateCode
}
