package render

import (
	"errors"
	"io"
	"testing"
)

type shortOutput struct{ calls int }

func (w *shortOutput) Write([]byte) (int, error) {
	w.calls++
	return 1, nil
}

func TestStickyRendererFailure(t *testing.T) {
	var sink shortOutput
	w := Track(&sink)
	Table(w, []string{"a"}, [][]string{{"x"}}, "")
	Track(w).Println("must not retry")
	var err error
	w.Finish(&err)
	if !errors.Is(err, io.ErrShortWrite) || sink.calls != 1 {
		t.Fatal(err, sink)
	}
}
