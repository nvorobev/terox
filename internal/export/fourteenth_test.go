package export

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

type cyclicValue14 struct{}

func (cyclicValue14) Value() (driver.Value, error) { return cyclicValue14{}, nil }
func TestFourteenthExportValues(t *testing.T) {
	var output strings.Builder
	if err := WriteCSV(&output, []string{"a", "b"}, [][]any{{sql.NullString{}, sql.NullString{Valid: true}}}); err != nil || output.String() != "a,b\n,\"\"\n" {
		t.Fatal(output.String(), err)
	}
	date := time.Date(2026, 1, 1, 0, 0, 0, 1, time.UTC)
	for _, tc := range []struct {
		v       any
		csv, js string
	}{
		{date, date.Format(time.RFC3339Nano), date.Format(time.RFC3339Nano)},
		{float32(1.25), "1.25", "1.25"}, {float64(1e-8), "1e-08", "1e-08"},
		{json.RawMessage(`{"k":true}`), `{"k":true}`, `{"k":true}`},
		{[]byte("abc"), "abc", "abc"},
		{sql.NullString{}, "", "null"}, {sql.NullInt64{Int64: 14, Valid: true}, "14", "14"},
		{pgNumeric("NaN"), "NaN", "NaN"}, {pgNumeric("123.000"), "123", "123"},
		{cyclicValue14{}, "{}", "{}"},
	} {
		got := jsonValue(tc.v)
		data, err := json.Marshal(got)
		if err != nil || strings.Trim(string(data), "\"") != tc.js || cell(tc.v) != tc.csv {
			t.Error(tc, cell(tc.v), string(data), err)
		}
	}
	if cell(nil) != "" || cell(math.Inf(1)) != "+Inf" {
		t.Error("special values")
	}
	for _, s := range []string{"", "1.2.3", "1e-7", "oops"} {
		if isDecimalStr(s) || trimNumeric(s) != s {
			t.Error(s)
		}
	}
}

type fault14 int

func (n *fault14) Write(p []byte) (int, error) {
	*n--
	if *n <= 0 {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}
func TestFourteenthStreamFailures(t *testing.T) {
	cols := []string{"v"}
	for fail := 1; fail <= 4; fail++ {
		w := fault14(fail)
		stream, err := NewJSONStream(&w, cols)
		if err == nil {
			err = stream.WriteRow([]any{1})
		}
		if err == nil {
			err = stream.Close()
		}
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Error(fail, err)
		}
	}
	stream, err := NewJSONStream(io.Discard, cols)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.WriteRow([]any{json.RawMessage("{")}); err == nil || stream.Close() == nil {
		t.Error("accepted broken JSON")
	}
	w := fault14(1)
	if err := WriteCSV(&w, []string{strings.Repeat("x", 10000)}, nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Error(err)
	}
	w = fault14(2)
	csv, err := NewCSVStream(&w, cols)
	if err != nil {
		t.Fatal(err)
	}
	if err := csv.WriteRow([]any{strings.Repeat("x", 10000)}); !errors.Is(err, io.ErrClosedPipe) || !errors.Is(csv.Close(), io.ErrClosedPipe) || csv.Rows() != 0 {
		t.Error("lost write failure", err)
	}
}
