package repl

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteFileSuccess(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.csv")
	n, err := atomicWriteFile(dst, false, func(w io.Writer) (int64, error) {
		_, err := io.WriteString(w, "a,b\n1,2\n")
		return 1, err
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 1 {
		t.Errorf("n = %d, want 1", n)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(got) != "a,b\n1,2\n" {
		t.Errorf("dst content = %q", string(got))
	}
	assertNoTempLeftovers(t, dir, "out.csv")
}

func TestAtomicWriteFileErrorLeavesDestinationUntouched(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.csv")
	const original = "OLD-RESULT\n"
	if err := os.WriteFile(dst, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := atomicWriteFile(dst, true, func(w io.Writer) (int64, error) {
		// Simulate an encoder failing after it has already written part of the output.
		_, _ = io.WriteString(w, "partial garbage that must not survive")
		return 0, fmt.Errorf("server rejected COPY")
	})
	if err == nil {
		t.Fatal("expected error from run")
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(got) != original {
		t.Errorf("destination was modified on failure: got %q, want %q", string(got), original)
	}
	assertNoTempLeftovers(t, dir, "out.csv")
}

func TestAtomicWriteFileNewFileError(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "fresh.csv")
	_, err := atomicWriteFile(dst, false, func(w io.Writer) (int64, error) {
		return 0, fmt.Errorf("boom")
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if _, statErr := os.Stat(dst); !os.IsNotExist(statErr) {
		t.Errorf("destination should not exist after failed write, stat err = %v", statErr)
	}
	assertNoTempLeftovers(t, dir, "fresh.csv")
}

func assertNoTempLeftovers(t *testing.T, dir, dstName string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != dstName {
			t.Errorf("unexpected leftover file in dir: %q", e.Name())
		}
	}
}

func TestCopyPublishConflict(t *testing.T) {
	// The writer starts before another client creates the destination.
	dir := t.TempDir()
	dst := filepath.Join(dir, "race.csv")
	_, err := atomicWriteFile(dst, false, func(w io.Writer) (int64, error) {
		if err := os.WriteFile(dst, []byte("newer"), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := io.WriteString(w, "older")
		return 1, err
	})
	if !os.IsExist(err) {
		t.Errorf("expected conflict, got %v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "newer" {
		t.Errorf("lost %q: %v", got, err)
	}
	assertNoTempLeftovers(t, dir, "race.csv")
}
