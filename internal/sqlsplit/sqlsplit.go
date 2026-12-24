// Package sqlsplit finds PostgreSQL statement boundaries
// without splitting quoted text or comments.
package sqlsplit

import (
	"strings"

	"terox/internal/pgquery"
)

// Terminated reports a final SQL semicolon, ignoring closed comments only.
// Mask also blanks unfinished block comments, so it cannot decide this.
func Terminated(source string) bool {
	tokens := pgquery.Lex(source)
	for i := len(tokens) - 1; i >= 0; i-- {
		t := tokens[i]
		if t.Kind != pgquery.Whitespace && t.Kind != pgquery.Comment {
			return t.Text == ";"
		}
	}
	return false
}

// Split returns nonempty top-level statements in source order.
func Split(src string) []string {
	var stmts []string
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" && hasSQL(s) {
			stmts = append(stmts, s)
		}
		cur.Reset()
	}
	i, n := 0, len(src)
	for i < n {
		c := src[i]
		switch {
		case c == '-' && i+1 < n && src[i+1] == '-':
			j := pgquery.ScanLineComment(src, i)
			cur.WriteString(src[i:j])
			i = j
		case c == '/' && i+1 < n && src[i+1] == '*':
			end, _ := pgquery.ScanBlockComment(src, i)
			cur.WriteString(src[i:end])
			i = end
		case c == '\'':
			end, _ := pgquery.ScanQuoted(src, i, pgquery.IsEscapeStringStart(src, i))
			cur.WriteString(src[i:end])
			i = end
		case c == '"':
			end, _ := pgquery.ScanQuoted(src, i, false)
			cur.WriteString(src[i:end])
			i = end
		case pgquery.IsIdentStart(c):
			// A dollar sign inside an identifier does not start a dollar quote.
			j := i + 1
			for j < n && pgquery.IsIdentCont(src[j]) {
				j++
			}
			cur.WriteString(src[i:j])
			i = j
		case c == '$':
			if _, end, _, ok := pgquery.ScanDollar(src, i); ok {
				cur.WriteString(src[i:end])
				i = end
			} else {
				cur.WriteByte(c)
				i++
			}
		case c == ';':
			flush()
			i++
		default:
			cur.WriteByte(c)
			i++
		}
	}
	flush()
	return stmts
}

// Ignore comment-only tails, not literals or unterminated comments.
func hasSQL(s string) bool {
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "--"):
			i = pgquery.ScanLineComment(s, i)
		case strings.HasPrefix(s[i:], "/*"):
			end, closed := pgquery.ScanBlockComment(s, i)
			if !closed {
				return true
			}
			i = end
		case strings.ContainsRune(" \t\r\n\f\v", rune(s[i])):
			i++
		default:
			return true
		}
	}
	return false
}

// InStringOrComment reports whether the input ends inside a literal or comment.
func InStringOrComment(s string) bool {
	return pgquery.TrailingStateOf(s) != pgquery.StateCode
}

// Mask hides literal, quoted identifier and comment contents while preserving delimiters,
// newlines and byte offsets.
// Callers can slice the original SQL using matches in the masked text.
func Mask(s string) string {
	out := make([]byte, len(s))
	n := len(s)
	blank := func(from, to int, fill byte) {
		for k := from; k < to; k++ {
			if s[k] == '\n' {
				out[k] = '\n'
			} else {
				out[k] = fill
			}
		}
	}
	i := 0
	for i < n {
		c := s[i]
		switch {
		case c == '-' && i+1 < n && s[i+1] == '-':
			j := pgquery.ScanLineComment(s, i)
			blank(i, j, ' ')
			i = j
		case c == '/' && i+1 < n && s[i+1] == '*':
			end, _ := pgquery.ScanBlockComment(s, i)
			blank(i, end, ' ')
			i = end
		case c == '\'' || c == '"':
			fill := byte(' ')
			if c == '"' {
				fill = 'x'
			}
			esc := c == '\'' && pgquery.IsEscapeStringStart(s, i)
			end, terminated := pgquery.ScanQuoted(s, i, esc)
			out[i] = c
			contentEnd := end
			if terminated {
				contentEnd = end - 1
			}
			blank(i+1, contentEnd, fill)
			if terminated {
				out[end-1] = c
			}
			i = end
		case pgquery.IsIdentStart(c):
			// Consume the entire identifier so embedded dollar signs stay part of the name.
			j := i + 1
			for j < n && pgquery.IsIdentCont(s[j]) {
				j++
			}
			copy(out[i:j], s[i:j])
			i = j
		case c == '$':
			if tag, end, terminated, ok := pgquery.ScanDollar(s, i); ok {
				for k := 0; k < len(tag); k++ {
					out[i+k] = s[i+k]
				}
				contentEnd := end
				if terminated {
					contentEnd = end - len(tag)
				}
				blank(i+len(tag), contentEnd, ' ')
				if terminated {
					for k := 0; k < len(tag); k++ {
						out[end-len(tag)+k] = s[end-len(tag)+k]
					}
				}
				i = end
			} else {
				out[i] = c
				i++
			}
		default:
			out[i] = c
			i++
		}
	}
	return string(out)
}

// MaskKeepQuoted exposes quoted and Unicode-escaped identifiers for name checks while hiding
// strings and comments. Unlike Mask, it does not preserve byte offsets.
func MaskKeepQuoted(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i, n := 0, len(s)
	for i < n {
		c := s[i]
		switch {
		case c == '-' && i+1 < n && s[i+1] == '-':
			i = pgquery.ScanLineComment(s, i)
			b.WriteByte(' ')
		case c == '/' && i+1 < n && s[i+1] == '*':
			i, _ = pgquery.ScanBlockComment(s, i)
			b.WriteByte(' ')
		case c == '\'':
			i, _ = pgquery.ScanQuoted(s, i, pgquery.IsEscapeStringStart(s, i))
			b.WriteByte(' ')
		case pgquery.IsUAmpStart(s, i):
			// Decode Unicode escapes before matching protected names.
			decoded, ni := pgquery.DecodeUEscaped(s, i+2)
			if s[i+2] == '"' {
				b.WriteString(decoded)
			} else {
				b.WriteByte(' ')
			}
			i = ni
		case c == '"':
			i++
			for i < n {
				ch := s[i]
				if ch == '"' {
					if i+1 < n && s[i+1] == '"' {
						b.WriteByte('"')
						i += 2
						continue
					}
					i++
					break
				}
				b.WriteByte(ch)
				i++
			}
		case pgquery.IsIdentStart(c):
			j := i + 1
			for j < n && pgquery.IsIdentCont(s[j]) {
				j++
			}
			b.WriteString(s[i:j])
			i = j
		case c == '$':
			if _, end, _, ok := pgquery.ScanDollar(s, i); ok {
				i = end
				b.WriteByte(' ')
			} else {
				b.WriteByte(c)
				i++
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}
