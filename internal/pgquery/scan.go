// Package pgquery provides a common PostgreSQL scanner for completion,
// statement splitting and safety checks.
package pgquery

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// IsIdentByte recognizes ASCII letters, digits and underscores.
func IsIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// IsIdentStart reports whether a byte can begin an unquoted identifier.
func IsIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// IsIdentCont reports whether a byte can continue an unquoted identifier.
func IsIdentCont(c byte) bool {
	return IsIdentStart(c) || (c >= '0' && c <= '9') || c == '$'
}

// IsOpByte recognizes PostgreSQL operator characters.
func IsOpByte(c byte) bool {
	switch c {
	case '+', '-', '*', '/', '<', '>', '=', '~', '!', '@', '#', '%', '^', '&', '|', '`', '?', ':':
		return true
	}
	return false
}

// IsEscapeStringStart recognizes the opening quote of an escape string.
func IsEscapeStringStart(s string, i int) bool {
	return i < len(s) && s[i] == '\'' && i > 0 && (s[i-1] == 'e' || s[i-1] == 'E') &&
		(i < 2 || !IsIdentCont(s[i-2]))
}

// IsUAmpStart recognizes the U& prefix of a Unicode literal or identifier.
func IsUAmpStart(s string, i int) bool {
	return i+2 < len(s) && (s[i] == 'u' || s[i] == 'U') && s[i+1] == '&' &&
		(s[i+2] == '"' || s[i+2] == '\'') && (i == 0 || !IsIdentByte(s[i-1]))
}

// DollarTag returns the dollar-quote delimiter starting at the given offset.
func DollarTag(s string, i int) (string, bool) {
	if i >= len(s) || s[i] != '$' {
		return "", false
	}
	for j := i + 1; j < len(s); j++ {
		c := s[j]
		if c == '$' {
			return s[i : j+1], true
		}
		if j == i+1 && c >= '0' && c <= '9' {
			return "", false
		}
		if !IsIdentCont(c) {
			return "", false
		}
	}
	return "", false
}

// ScanDollar distinguishes a missing opener from an unfinished dollar quote. An unfinished
// string consumes the rest of the input.
func ScanDollar(s string, i int) (tag string, end int, terminated, ok bool) {
	tag, ok = DollarTag(s, i)
	if !ok {
		return "", i, false, false
	}
	j := i + len(tag)
	if idx := strings.Index(s[j:], tag); idx >= 0 {
		return tag, j + idx + len(tag), true, true
	}
	return tag, len(s), false, true
}

// ScanQuoted returns the offset after a quoted token and whether it closed. Doubled quotes
// always escape; backslashes escape in E strings.
func ScanQuoted(s string, i int, escString bool) (end int, terminated bool) {
	q := s[i]
	j := i + 1
	for j < len(s) {
		ch := s[j]
		if escString && ch == '\\' && j+1 < len(s) {
			j += 2
			continue
		}
		if ch == q {
			if j+1 < len(s) && s[j+1] == q { // Doubled delimiters represent one literal quote.
				j += 2
				continue
			}
			if escString && q == '\'' {
				if next := continuedQuote(s, j+1); next >= 0 {
					j = next + 1
					continue
				}
			}
			return j + 1, true
		}
		j++
	}
	return len(s), false
}

// A newline (possibly after a line comment) continues the same E literal.
// PostgreSQL keeps escape processing in the continuation even without another E.
func continuedQuote(s string, i int) int {
	newline := false
	for i < len(s) {
		switch s[i] {
		case '\n', '\r':
			newline = true
		case ' ', '\t', '\f':
		case '-':
			if i+1 >= len(s) || s[i+1] != '-' {
				return -1
			}
			i = ScanLineComment(s, i)
			continue
		case '\'':
			if newline {
				return i
			}
			return -1
		default:
			return -1
		}
		i++
	}
	return -1
}

// ScanLineComment scans a SQL line comment starting at the given offset.
func ScanLineComment(s string, i int) int {
	j := i + 2
	for j < len(s) && s[j] != '\n' && s[j] != '\r' {
		j++
	}
	return j
}

// ScanBlockComment scans a block comment, accounting for nested comments.
func ScanBlockComment(s string, i int) (end int, terminated bool) {
	depth, j := 1, i+2
	for j < len(s) && depth > 0 {
		if s[j] == '/' && j+1 < len(s) && s[j+1] == '*' {
			depth, j = depth+1, j+2
			continue
		}
		if s[j] == '*' && j+1 < len(s) && s[j+1] == '/' {
			depth, j = depth-1, j+2
			continue
		}
		j++
	}
	return j, depth == 0
}

// DecodeUEscaped decodes PostgreSQL Unicode escapes and doubled quotes. Custom UESCAPE
// characters are not supported.
func DecodeUEscaped(s string, open int) (string, int) {
	quote := s[open]
	n := len(s)
	i := open + 1
	var b []byte
	for i < n {
		c := s[i]
		if c == quote {
			if i+1 < n && s[i+1] == quote {
				b = append(b, quote)
				i += 2
				continue
			}
			return string(b), i + 1
		}
		if c == '\\' && i+1 < n {
			if s[i+1] == '\\' {
				b = append(b, '\\')
				i += 2
				continue
			}
			if s[i+1] == '+' && i+8 <= n && AllHex(s[i+2:i+8]) { // \+XXXXXX
				if cp, err := strconv.ParseUint(s[i+2:i+8], 16, 32); err == nil {
					b = appendRune(b, rune(cp))
					i += 8
					continue
				}
			}
			if i+5 <= n && AllHex(s[i+1:i+5]) { // \XXXX
				if cp, err := strconv.ParseUint(s[i+1:i+5], 16, 32); err == nil {
					b = appendRune(b, rune(cp))
					i += 5
					continue
				}
			}
			b = append(b, '\\') // Preserve unknown escapes.
			i++
			continue
		}
		b = append(b, c)
		i++
	}
	return string(b), n
}

// AllHex reports whether every byte is a hexadecimal digit.
func AllHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func appendRune(b []byte, r rune) []byte {
	var buf [utf8.UTFMax]byte
	n := utf8.EncodeRune(buf[:], r)
	return append(b, buf[:n]...)
}
