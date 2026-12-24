package sqlsplit

import (
	"strings"
	"testing"

	"terox/internal/pgquery"
)

// FuzzConsumersAgree checks that the editor and statement
// splitter agree on the lexical state at the cursor.
func FuzzConsumersAgree(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		inLit := InStringOrComment(s)
		state := pgquery.TrailingStateOf(s)
		if inLit != (state != pgquery.StateCode) {
			t.Fatalf("disagreement on %q: InStringOrComment=%v TrailingState=%d", s, inLit, state)
		}
	})
}

var fuzzSeeds = []string{
	"",
	"select 1",
	"select 1; select 2;",
	"select ';' as x; delete from t",
	"select $$a;b$$; select 2",
	"select $tag$ ; $tag$ from t",
	"-- a;b\nselect 1",
	"/* a /* nested */ still */ select 1",
	"select E'a\\';b' ; select 2",
	`select "id;col" from t`,
	"select U&'\\0061' from t",
	`update "weird ;name" set x=1`,
	"insert into t values ('a''b;c'); select 2",
	"$$unterminated",
	"'unterminated",
	"/* unterminated",
	"select 'тест; key' as кир",
	"select $тег$ a;b $тег$ ; select 2",
	"select $café$ x;y $café$",
	"A$$",
	"func$$body$$ ; select 2",
	"a$b$c; select 2",
	"\x00\x01\xff;\xfe",
}

// FuzzMaskPreservesLength checks the byte-offset contract used for source highlighting.
func FuzzMaskPreservesLength(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Mask(s)
		if len(got) != len(s) {
			t.Fatalf("Mask changed length: in=%d out=%d for %q", len(s), len(got), s)
		}
	})
}

// FuzzSplitStable checks that each returned statement
// remains a single statement when split again.
func FuzzSplitStable(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		stmts := Split(s)
		for _, st := range stmts {
			if strings.TrimSpace(st) == "" {
				t.Fatalf("Split returned an empty statement from %q", s)
			}
			if n := len(Split(st)); n != 1 {
				t.Fatalf("re-splitting a single statement %q gave %d pieces", st, n)
			}
		}
	})
}

// FuzzInStringOrComment exercises incomplete and invalid UTF-8 editor input.
func FuzzInStringOrComment(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_ = InStringOrComment(s)
		_ = MaskKeepQuoted(s)
	})
}
