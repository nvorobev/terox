package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestCoverageEnvelopes(t *testing.T) {
	var buf bytes.Buffer
	for _, env := range []Envelope{{}, {Rows: RowValues([][]any{{nil, math.Inf(1), "ok"}})}} {
		buf.Reset()
		if err := WriteEnvelope(&buf, env); err != nil {
			t.Fatal(err)
		}
		var got Envelope
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil || got.Columns == nil || got.Errors == nil || got.Warnings == nil || got.Rows == nil || got.Schema == nil || got.ShardMeta == nil || got.RowCount != len(env.Rows) {
			t.Fatal(err, buf.String())
		}
		if len(got.Rows) > 0 && (got.Rows[0][0] != nil || got.Rows[0][2] != "ok") {
			t.Fatal(got)
		}
	}
	for _, env := range []PerShardEnvelope{{}, {Results: []ShardResultJSON{{Shard: "s", Error: &ShardError{Message: "offline"}}}}} {
		buf.Reset()
		if err := WritePerShardEnvelope(&buf, env); err != nil {
			t.Fatal(err)
		}
		var got PerShardEnvelope
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil || got.Results == nil {
			t.Fatal(err, buf.String())
		}
		for _, r := range got.Results {
			if r.Rows == nil || r.Columns == nil || r.Error.Message != "offline" {
				t.Fatal(r)
			}
		}
	}
}
func TestCoverageCreateStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "results")
	write := func(w io.Writer) error {
		stream, err := NewCSVStream(w, []string{"id"})
		if err != nil {
			return err
		}
		if err = stream.WriteRow([]any{1, 2}); err == nil || stream.Rows() != 0 {
			t.Fatal(err)
		}
		if err = stream.WriteRow([]any{5}); err != nil || stream.Rows() != 1 {
			t.Fatal(err)
		}
		return stream.Close()
	}
	if err := CreateFileAtomically(path, write); err != nil {
		t.Fatal(err)
	}
	if err := CreateFileAtomically(path, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }); err == nil {
		t.Fatal("overwritten")
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("5")) {
		t.Fatal(string(data), err)
	}
	fail := errors.New("cancelled")
	if err := CreateFileAtomically(path+".other", func(io.Writer) error { return fail }); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestCoverageJSONStream(t *testing.T) {
	var buf bytes.Buffer
	s, err := NewJSONStream(&buf, []string{"id", "name"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteRow([]any{1}); err == nil || s.Rows() != 0 {
		t.Fatal(err)
	}
	if err := s.WriteRow([]any{1, "valid"}); err == nil || s.Close() == nil || s.Rows() != 0 {
		t.Fatal("stream lost first error")
	}
	buf.Reset()
	s, err = NewJSONStream(&buf, []string{"id", "name"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if err := s.WriteRow([]any{i, nil}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil || s.Rows() != 2 || !json.Valid(buf.Bytes()) {
		t.Fatal(err, buf.String())
	}
}
