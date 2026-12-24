package migration

import (
	"strings"
	"testing"
)

func TestSessionGuards(t *testing.T) {
	g, err := SessionGuards("_fa", "5s", "2s")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{
		"set local role _fa",
		"set local statement_timeout = '5s'",
		"set local lock_timeout = '2s'",
	}
	if len(g) != len(want) {
		t.Fatalf("got %d guards %v, want %d", len(g), g, len(want))
	}
	for i := range want {
		if g[i] != want[i] {
			t.Errorf("guard[%d] = %q, want %q", i, g[i], want[i])
		}
	}
}

func TestSessionGuardsEmptyValuesSkipped(t *testing.T) {
	g, err := SessionGuards("", "300ms", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(g) != 1 || g[0] != "set local statement_timeout = '300ms'" {
		t.Fatalf("got %v, want a single statement_timeout guard", g)
	}
	g, err = SessionGuards("", "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(g) != 0 {
		t.Fatalf("got %v, want no guards", g)
	}
}

func TestSessionGuardsQuotingAndValidation(t *testing.T) {
	g, err := SessionGuards(`we"ird`, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(g) != 1 || g[0] != `set local role "we""ird"` {
		t.Fatalf("got %v, want quoted role", g)
	}
	if _, err := SessionGuards("bad\x01role", "", ""); err == nil {
		t.Error("control char in role should be rejected")
	}
	if _, err := SessionGuards("", "5 furlongs", ""); err == nil {
		t.Error("invalid statement_timeout should be rejected")
	}
	if _, err := SessionGuards("", "", "abc"); err == nil {
		t.Error("invalid lock_timeout should be rejected")
	}
}

func TestSessionGuardsMatchBuildTransactional(t *testing.T) {
	// COPY must use the same guards as the transactional SQL wrapper.
	g, err := SessionGuards("_fa", "5s", "2s")
	if err != nil {
		t.Fatal(err)
	}
	built, err := BuildTransactional("update t set x=1;", "_fa", "5s", "2s")
	if err != nil {
		t.Fatal(err)
	}
	low := strings.ToLower(built)
	for _, stmt := range g {
		if !strings.Contains(low, stmt) {
			t.Errorf("BuildTransactional output missing guard %q\n%s", stmt, built)
		}
	}
}

func TestHasTxControlQuotedAndDOBlock(t *testing.T) {
	cases := []string{
		`SET LOCAL "statement_timeout" = '0';`,
		`SET LOCAL "lock_timeout" = '0';`,
		`SET LOCAL "role" = 'admin';`,
		`RESET "statement_timeout";`,
		`RESET "role";`,
		`DO $$ BEGIN SET LOCAL statement_timeout = '0'; END $$;`,
		`DO $$ BEGIN RESET ROLE; END $$;`,
	}
	for _, sqlText := range cases {
		if !HasTxControl(sqlText) {
			t.Errorf("HasTxControl(%q) = false, want true", sqlText)
		}
	}
}
