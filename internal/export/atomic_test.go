package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGridTypesAndFailedReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")
	empty, n, b := "", "9007199254740993", "true"
	if err := WriteGrid(path, "json", []string{"a", "b", "n", "flag"}, [][]*string{{nil, &empty, &n, &b}}, []string{"ssjj"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteGrid(path, "json", []string{"a"}, [][]*string{{&empty}}, []string{"j"}); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"a":null`, `"b":""`, `"n":9007199254740993`, `"flag":true`} {
		if !strings.Contains(strings.ReplaceAll(string(data), " ", ""), want) {
			t.Fatalf("missing %s: %s", want, data)
		}
	}
}

func TestStreamEmptyTextAndNull(t *testing.T) {
	var buf strings.Builder
	stream, err := NewCSVStream(&buf, []string{"v"})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{"", nil, "a,b", `a"b`, "two\nlines"} {
		if err = stream.WriteRow([]any{value}); err != nil {
			t.Fatal(err)
		}
	}
	if err = stream.Close(); err != nil || buf.String() != "v\n\"\"\n\n\"a,b\"\n\"a\"\"b\"\n\"two\nlines\"\n" {
		t.Fatal(err, buf.String())
	}
}
