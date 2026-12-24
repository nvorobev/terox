package repl

import (
	"os"
	"strings"
	"testing"
	"time"

	"terox/internal/cluster"
	"terox/internal/config"
	"terox/internal/db"
)

func TestLiveCompletion(t *testing.T) {
	if os.Getenv("TEROX_LIVE") != "1" {
		t.Skip("set TEROX_LIVE=1 to run against the local DB")
	}
	shards, err := cluster.Expand(&config.Storage{
		HostTemplate: "localhost", DBTemplate: "shard_{p}", Port: 6432,
		User: "ro_user", Password: "ropass", Count: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr := db.NewManager()
	defer mgr.Close()
	r := &REPL{mgr: mgr, cfg: &config.Config{}, shards: shards, targets: shards[:1]}
	c := newCompleter(r)

	// Catalog loading is asynchronous. Wait for publication before checking candidates.
	r.kickCatalog()
	deadline := time.Now().Add(15 * time.Second)
	for r.completeCatalog() == nil {
		if time.Now().After(deadline) {
			t.Fatal("catalog did not load within 15s")
		}
		time.Sleep(50 * time.Millisecond)
	}

	hasSuffix := func(head, want string) bool {
		subs, _ := c.suggestions(head, len(head))
		for _, s := range subs {
			if s == want {
				return true
			}
		}
		return false
	}
	if !hasSuffix("select * from ", "items") {
		t.Error("FROM: expected relation 'items'")
	}
	if !hasSuffix("select * from items i where i.", "item_id") {
		t.Error("alias.col: expected 'item_id'")
	}
	if !hasSuffix("update items set ", "price") {
		t.Error("UPDATE SET: expected column 'price'")
	}
	if !hasSuffix("SELECT * FROM IT", "ems") {
		t.Error("case-insensitive FROM IT -> items")
	}
	if !hasSuffix("select * from items where item", "_id") {
		t.Error("WHERE should complete the column item_id")
	}
	if !hasSuffix("with recent as (select 1) select * from re", "cent") {
		t.Error("FROM should offer the CTE 'recent'")
	}
	if !hasSuffix("select * from generate_serie", "s(") {
		t.Error("FROM should offer set-returning generate_series")
	}
	if nowSubs, _ := c.suggestions("select * from no", len("select * from no")); contains(nowSubs, "w()") {
		t.Error("FROM should not offer the scalar function now()")
	}
	if subs, _ := c.suggestions("select * from items where name = 'it", len("select * from items where name = 'it")); len(subs) > 0 {
		t.Errorf("no completion inside a string; got %v", subs)
	}
	subs, _ := c.suggestions("select * from ", len("select * from "))
	if len(subs) > 0 && strings.HasSuffix(subs[0], "()") {
		t.Errorf("FROM should lead with a relation, not a function: %q", subs[0])
	}

	if g, a := c.ghostHint("select * from items where pri"); g != "ce" || !strings.Contains(a, "numeric") && !strings.Contains(a, ":") {
		t.Logf("ghost(price) = %q  annot=%q", g, a)
	}
	if g, a := c.ghostHint("select generate_serie"); !strings.HasPrefix(g, "s") || a == "" {
		t.Errorf("ghost(generate_series) ghost=%q annot=%q (want signature annotation)", g, a)
	}
}
