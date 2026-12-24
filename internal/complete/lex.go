// Package complete generates context-sensitive SQL
// completions from a PostgreSQL catalog snapshot.
package complete

import "terox/internal/pgquery"

type (
	Kind  = pgquery.Kind
	Token = pgquery.Token
)

const (
	TWhitespace = pgquery.Whitespace
	TWord       = pgquery.Word
	TQIdent     = pgquery.QuotedIdent
	TNumber     = pgquery.Number
	TString     = pgquery.String
	TDollar     = pgquery.DollarString
	TParam      = pgquery.Param
	TPunct      = pgquery.Punct
	TOp         = pgquery.Operator
	TComment    = pgquery.Comment
	TBackslash  = pgquery.Backslash
	TIncomplete = pgquery.Incomplete
)

// Lex tokenizes SQL using the shared PostgreSQL lexer.
func Lex(s string) []Token { return pgquery.Lex(s) }

// TrailingState describes the lexical context at the end of the input.
type TrailingState = pgquery.TrailingState

const (
	StateCode    = pgquery.StateCode
	StateString  = pgquery.StateString
	StateComment = pgquery.StateComment
	StateQIdent  = pgquery.StateQIdent
)

// TrailingStateOf identifies unfinished strings, identifiers and comments.
func TrailingStateOf(s string) TrailingState { return pgquery.TrailingStateOf(s) }
