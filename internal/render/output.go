package render

import (
	"errors"
	"fmt"
	"io"
)

// Output keeps the first write error, including short writes by third-party
// table renderers. The command boundary calls Finish before reporting success.
type Output struct {
	dst io.Writer
	err error
}

// Track reuses the same error across nested commands and renderers.
func Track(dst io.Writer) *Output {
	if out, ok := dst.(*Output); ok {
		return out
	}
	return &Output{dst: dst}
}

func (w *Output) Destination() io.Writer { return w.dst }
func (w *Output) Err() error             { return w.err }

func (w *Output) Write(b []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.dst.Write(b)
	if n != len(b) && err == nil {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}

func (w *Output) Printf(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
func (w *Output) Println(args ...any)               { _, _ = fmt.Fprintln(w, args...) }
func (w *Output) Print(args ...any)                 { _, _ = fmt.Fprint(w, args...) }

func (w *Output) Finish(err *error) {
	if w.err == nil || errors.Is(*err, w.err) {
		return
	}
	if *err != nil {
		// A broken output stream takes precedence over a partial query (exit 2).
		*err = fmt.Errorf("output failed: %w (query: %v)", w.err, *err)
	} else {
		*err = w.err
	}
}
