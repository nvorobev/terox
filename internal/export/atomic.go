package export

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// WriteFileAtomically publishes a temporary file only after the entire write succeeds,
// preserving the previous destination on failure.
func WriteFileAtomically(path string, write func(io.Writer) error) error {
	return writeAtomic(path, write, true)
}

// CreateFileAtomically publishes only if the destination is still absent.
// A check followed by Rename would replace another client's concurrent export.
func CreateFileAtomically(path string, write func(io.Writer) error) error {
	return writeAtomic(path, write, false)
}

func writeAtomic(path string, write func(io.Writer) error, replace bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	closed := false
	renamed := false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	if err := write(tmp); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	closed = true
	if !replace {
		return os.Link(tmpName, path)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	renamed = true
	return nil
}

// WriteGrid preserves SQL NULL and raw JSON values without passing large
// integers through JavaScript Number. Kinds correspond to the displayed rows.
func WriteGrid(path, format string, columns []string, rows [][]*string, kinds []string) error {
	return WriteFileAtomically(path, func(w io.Writer) error {
		values := make([][]any, len(rows))
		for i, row := range rows {
			if len(row) != len(columns) {
				return fmt.Errorf("invalid row width at row %d", i+1)
			}
			values[i] = make([]any, len(row))
			for j, cell := range row {
				if cell == nil {
					continue
				}
				values[i][j] = *cell
				if format == "json" && i < len(kinds) && j < len(kinds[i]) && kinds[i][j] == 'j' {
					if !json.Valid([]byte(*cell)) {
						return fmt.Errorf("invalid JSON value at row %d, column %d", i+1, j+1)
					}
					values[i][j] = json.RawMessage(*cell)
				}
			}
		}
		if format == "csv" {
			return WriteCSV(w, columns, values)
		}
		return WriteJSON(w, columns, values)
	})
}
