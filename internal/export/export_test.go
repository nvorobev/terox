package export

import (
	"database/sql/driver"
	"encoding/json"
	"io"
	"math"
	"strings"
	"testing"
)

func TestWriteCSV(t *testing.T) {
	var b strings.Builder
	cols := []string{"shard", "id", "name"}
	rows := [][]any{
		{"shard_0", int64(1), "alpha"},
		{"shard_1", int64(2), nil},
	}
	if err := WriteCSV(&b, cols, rows); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"shard,id,name", "shard_0,1,alpha", "shard_1,2,"} {
		if !strings.Contains(out, want) {
			t.Errorf("CSV missing %q:\n%s", want, out)
		}
	}
}

// Match pgtype.Numeric's driver.Valuer representation.
type pgNumeric string

func (n pgNumeric) Value() (driver.Value, error) { return string(n), nil }

func TestCellTextNotTrimmed(t *testing.T) {
	// Only typed numerics may lose trailing zeros. Plain text must round-trip.
	if got := cell("1.0.0"); got != "1.0.0" {
		t.Errorf("text %q corrupted to %q", "1.0.0", got)
	}
	if got := cell("2.10"); got != "2.10" {
		t.Errorf("text %q corrupted to %q", "2.10", got)
	}
	if got := cell(pgNumeric("28.500000")); got != "28.5" {
		t.Errorf("numeric trim: got %q want 28.5", got)
	}
}

func TestCellFloat(t *testing.T) {
	if got := cell(float64(1234567)); got != "1234567" {
		t.Errorf("float8: got %q want 1234567", got)
	}
	if got := cell(float64(1000000)); got != "1000000" {
		t.Errorf("float8: got %q want 1000000", got)
	}
}

func TestJSONNumericUnquoted(t *testing.T) {
	var b strings.Builder
	if err := WriteJSON(&b, []string{"n"}, [][]any{{pgNumeric("28.500000")}}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, `"n": 28.5`) {
		t.Errorf("JSON numeric not unquoted/trimmed:\n%s", out)
	}
}

func TestJSONNonFiniteFloat(t *testing.T) {
	var b strings.Builder
	rows := [][]any{{math.NaN()}, {math.Inf(1)}, {math.Inf(-1)}, {float64(1.5)}}
	if err := WriteJSON(&b, []string{"v"}, rows); err != nil {
		t.Fatalf("export aborted by non-finite float: %v", err)
	}
	out := b.String()
	for _, want := range []string{`"v": "NaN"`, `"v": "Infinity"`, `"v": "-Infinity"`, `"v": 1.5`} {
		if !strings.Contains(out, want) {
			t.Errorf("JSON missing %q:\n%s", want, out)
		}
	}
}

func TestBytesValueHex(t *testing.T) {
	if got := cell([]byte{0xde, 0xad, 0xbe, 0xef}); got != `\xdeadbeef` {
		t.Errorf("binary bytea: got %q want \\xdeadbeef", got)
	}
	if got := cell([]byte("hello")); got != "hello" {
		t.Errorf("text bytes: got %q want hello", got)
	}
}

func TestUUIDExport(t *testing.T) {
	u := [16]byte{114, 158, 138, 62, 185, 202, 65, 130, 157, 158, 32, 210, 180, 48, 79, 180}
	const want = "729e8a3e-b9ca-4182-9d9e-20d2b4304fb4"

	if got := cell(u); got != want {
		t.Errorf("CSV cell uuid: got %q want %q", got, want)
	}
	if got := jsonValue(u); got != want {
		t.Errorf("JSON value uuid: got %v want %q", got, want)
	}
}

func TestWriteJSON(t *testing.T) {
	var b strings.Builder
	cols := []string{"id", "name"}
	rows := [][]any{{int64(1), "alpha"}}
	if err := WriteJSON(&b, cols, rows); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{`"id": 1`, `"name": "alpha"`} {
		if !strings.Contains(out, want) {
			t.Errorf("JSON missing %q:\n%s", want, out)
		}
	}
}

func TestDisambiguateColumns(t *testing.T) {
	got := disambiguateColumns([]string{"id", "id", "id"})
	want := []string{"id", "id_2", "id_3"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("dup %d: got %q want %q (%v)", i, got[i], want[i], got)
		}
	}
	// Reserve real column names before generating suffixes for duplicates.
	keys := disambiguateColumns([]string{"id", "id", "id_2"})
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Errorf("duplicate key %q in %v — a column would be dropped", k, keys)
		}
		seen[k] = true
	}
	if len(seen) != 3 {
		t.Errorf("expected 3 unique keys, got %v", keys)
	}
}

func TestWriteJSONDuplicateColumnsPreserved(t *testing.T) {
	var b strings.Builder
	cols := []string{"id", "id", "id_2"}
	rows := [][]any{{int64(1), int64(2), int64(3)}}
	if err := WriteJSON(&b, cols, rows); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{": 1", ": 2", ": 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("a duplicate-named column value was dropped (missing %q):\n%s", want, out)
		}
	}
}

func TestCSVFormulaInjection(t *testing.T) {
	var b strings.Builder
	cols := []string{"v"}
	rows := [][]any{
		{"=cmd|' /C calc'!A1"},
		{"+1+2"},
		{"@SUM(A1)"},
		{"-5"},
		{"3.14"},
		{"normal"},
	}
	if err := WriteCSV(&b, cols, rows); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"'=cmd", "'+1+2", "'@SUM(A1)"} {
		if !strings.Contains(out, want) {
			t.Errorf("formula not neutralized, missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "'-5") {
		t.Errorf("negative number should not be escaped:\n%s", out)
	}
}

func TestCSVFormulaInjectionLeadingSpace(t *testing.T) {
	// Leading whitespace can hide a spreadsheet formula.
	var b strings.Builder
	cols := []string{"v"}
	rows := [][]any{
		{" =cmd()"},
		{"\t=cmd()"},
		{"   @SUM(A1)"},
		{"  -5"},
		{"  hi"},
	}
	if err := WriteCSV(&b, cols, rows); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"' =cmd()", "'\t=cmd()", "'   @SUM(A1)"} {
		if !strings.Contains(out, want) {
			t.Errorf("leading-space formula not neutralized, missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "'  -5") {
		t.Errorf("padded negative number should not be escaped:\n%s", out)
	}
	if strings.Contains(out, "'  hi") {
		t.Errorf("indented plain text should not be escaped:\n%s", out)
	}
}

func TestCSVSafeLeadingSpaceUnit(t *testing.T) {
	cases := []struct{ in, want string }{
		{" =cmd()", "' =cmd()"},
		{"\t=cmd()", "'\t=cmd()"},
		{"\r=x", "'\r=x"},
		{"  @x", "'  @x"},
		{"  -5", "  -5"},
		{"  3.14", "  3.14"},
		{"   ", "   "},
		{" plain", " plain"},
	}
	for _, c := range cases {
		if got := csvSafe(c.in); got != c.want {
			t.Errorf("csvSafe(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestWriteCSVRowWidthMismatch(t *testing.T) {
	cols := []string{"a", "b", "c"}
	var b strings.Builder
	if err := WriteCSV(&b, cols, [][]any{{1, 2}}); err == nil {
		t.Errorf("WriteCSV: expected error on short row, got nil (output=%q)", b.String())
	}
	b.Reset()
	if err := WriteCSV(&b, cols, [][]any{{1, 2, 3, 4}}); err == nil {
		t.Errorf("WriteCSV: expected error on long row, got nil (output=%q)", b.String())
	}
}

func TestWriteJSONRowWidthMismatch(t *testing.T) {
	cols := []string{"a", "b", "c"}
	var b strings.Builder
	if err := WriteJSON(&b, cols, [][]any{{1, 2}}); err == nil {
		t.Errorf("WriteJSON: expected error on short row, got nil (output=%q)", b.String())
	}
	b.Reset()
	if err := WriteJSON(&b, cols, [][]any{{1, 2, 3, 4}}); err == nil {
		t.Errorf("WriteJSON: expected error on long row, got nil (output=%q)", b.String())
	}
}

func TestCSVStreamRowWidthMismatch(t *testing.T) {
	var b strings.Builder
	sw, err := NewCSVStream(&b, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := sw.WriteRow([]any{1}); err == nil {
		t.Error("csvStream.WriteRow: expected error on short row, got nil")
	}
	if err := sw.WriteRow([]any{1, 2, 3}); err == nil {
		t.Error("csvStream.WriteRow: expected error on long row, got nil")
	}
}

func TestJSONStreamRowWidthMismatch(t *testing.T) {
	var b strings.Builder
	sw, err := NewJSONStream(&b, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := sw.WriteRow([]any{1}); err == nil {
		t.Error("jsonStream.WriteRow: expected error on short row, got nil")
	}
	// A stream cannot recover from an earlier write failure.
	if err := sw.WriteRow([]any{1, 2}); err == nil {
		t.Error("jsonStream.WriteRow: expected sticky error after mismatch, got nil")
	}
	if err := sw.Close(); err == nil {
		t.Error("jsonStream.Close: expected sticky error after mismatch, got nil")
	}
}

func TestJSONDuplicateColumns(t *testing.T) {
	var b strings.Builder
	cols := []string{"id", "id", "id"}
	rows := [][]any{{int64(1), int64(2), int64(3)}}
	if err := WriteJSON(&b, cols, rows); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{`"id":`, `"id_2":`, `"id_3":`} {
		if !strings.Contains(out, want) {
			t.Errorf("duplicate column not preserved, missing %q:\n%s", want, out)
		}
	}
}

func TestCSVStreamMatchesBatch(t *testing.T) {
	cols := []string{"shard", "id", "name"}
	rows := [][]any{
		{"shard_0", int64(1), "alpha"},
		{"shard_1", int64(2), nil},
		{"shard_1", int64(3), "=danger"},
	}
	var batch strings.Builder
	if err := WriteCSV(&batch, cols, rows); err != nil {
		t.Fatal(err)
	}
	var stream strings.Builder
	sw, err := NewCSVStream(&stream, cols)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if err := sw.WriteRow(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := sw.Close(); err != nil {
		t.Fatal(err)
	}
	if batch.String() != stream.String() {
		t.Errorf("streamed CSV != batch CSV\nbatch:\n%s\nstream:\n%s", batch.String(), stream.String())
	}
	if sw.Rows() != len(rows) {
		t.Errorf("Rows() = %d, want %d", sw.Rows(), len(rows))
	}
}

func TestJSONStreamValidAndComplete(t *testing.T) {
	cols := []string{"id", "name"}
	rows := [][]any{{int64(1), "a"}, {int64(2), "b"}, {int64(3), nil}}
	var buf strings.Builder
	sw, err := NewJSONStream(&buf, cols)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if err := sw.WriteRow(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := sw.Close(); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
		t.Fatalf("streamed JSON is invalid: %v\n%s", err, buf.String())
	}
	if len(got) != 3 {
		t.Errorf("expected 3 objects, got %d: %s", len(got), buf.String())
	}
	if got[0]["name"] != "a" || got[2]["name"] != nil {
		t.Errorf("unexpected JSON content: %v", got)
	}
}

type failedCSVWriter struct{ headerWritten bool }

func (w *failedCSVWriter) Write(b []byte) (int, error) {
	if !w.headerWritten {
		w.headerWritten = true
		return len(b), nil
	}
	return 0, io.ErrClosedPipe
}

func TestCSVStreamReportsWriterFailure(t *testing.T) {
	for _, prefix := range []string{"", "\""} {
		stream, err := NewCSVStream(&failedCSVWriter{}, []string{"x"})
		if err != nil {
			t.Fatal(err)
		}
		err = stream.WriteRow([]any{prefix + strings.Repeat("x", 8192)})
		if err != io.ErrClosedPipe || stream.Rows() != 0 {
			t.Fatal(err, stream.Rows())
		}
		if err = stream.Close(); err != io.ErrClosedPipe {
			t.Fatal(err)
		}
	}
}
