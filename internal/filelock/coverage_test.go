package filelock

import (
	"path/filepath"
	"testing"
)

func TestCoverageLockContention(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "lock")
	if unlock, err := Acquire(dir, false); err == nil {
		unlock()
		t.Fatal("locked directory")
	}
	first, err := Acquire(p, true)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Acquire(p, false); err == nil {
		second()
		first()
		t.Fatal("two owners")
	}
	first()
	again, err := Acquire(p, false)
	if err != nil {
		t.Fatal(err)
	}
	again()
}
