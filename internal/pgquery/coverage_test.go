package pgquery

import "testing"

func TestCoverageUnicodeLiteral(t *testing.T) {
	for _, tc := range []struct{ sql, want string }{
		{`U&"a""b\0410\+01F642"`, `a"bА🙂`},
		{`U&'\\\zzzz'`, `\\zzzz`},
		{`U&'abc`, "abc"},
	} {
		got, end := DecodeUEscaped(tc.sql, 2)
		if got != tc.want || end != len(tc.sql) {
			t.Error(got, end)
		}
	}
	if AllHex("") || AllHex("Fa1g") || !AllHex("Fa1c") {
		t.Fatal("hex classification")
	}
}
