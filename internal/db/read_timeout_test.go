package db

import "testing"

func TestScopedReadTimeoutRestoresPreviousValue(t *testing.T) {
	// A borrowed manager (GUI) keeps its statement_timeout after a scoped user
	// returns; a CLI manager, which starts empty, goes back to empty.
	m := NewManager()
	m.SetReadTimeout("5s")
	restore := m.ScopedReadTimeout("30s")
	if got := m.readTimeout(); got != "30s" {
		t.Fatalf("scoped value: %q", got)
	}
	restore()
	if got := m.readTimeout(); got != "5s" {
		t.Fatalf("owner timeout lost: %q", got)
	}

	cli := NewManager()
	cli.ScopedReadTimeout("5s")()
	if got := cli.readTimeout(); got != "" {
		t.Fatalf("cli manager must return to empty: %q", got)
	}
}
