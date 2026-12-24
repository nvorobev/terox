package store

import (
	"encoding/json"
	"os"
	"testing"
)

func TestRejectAmbiguousSnapshots(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	q, err := LoadQueries()
	if err != nil {
		t.Fatal(err)
	}
	s, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path, data string
		update     func() error
	}{
		{q.path, "queries: {}\n---\nqueries: {keep: 'select 1'}", func() error { return q.Set("x", "select 2") }},
		{q.path, "query: {keep: 'select 1'}", func() error { return q.Delete("x") }},
		{s.path, "shard_sets: {}\n---\nshard_sets: {svc: []}", func() error { return s.Set("db", "x", "0") }},
		{s.path, "shard_sets: {svc: [{name: x}]}", func() error { return s.Delete("svc", "x") }},
		{s.path, "shard_sets: {svc: [{name: x, selector: '1'}, {name: x, selector: all}]}", func() error { return s.Delete("svc", "x") }},
	} {
		if err := os.WriteFile(test.path, []byte(test.data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := test.update(); err == nil {
			t.Errorf("accepted %s", test.data)
		}
		if data, err := os.ReadFile(test.path); err != nil || string(data) != test.data {
			t.Errorf("changed %q: %v", test.data, err)
		}
	}
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var ledger map[string]any
	if err := json.Unmarshal(body, &ledger); err != nil {
		t.Fatal(err)
	}
	ledger["version"] = nil
	body, err = json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(a.path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadApplied(); err == nil {
		t.Error("null version silently became v4")
	}
}

func TestShardSetConflictAcrossClients(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Set("db", "one", "all"); err != nil {
		t.Fatal(err)
	}
	b, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Set("db", "one", "1..1"); err != nil {
		t.Fatal(err)
	}
	if err = b.Set("db", "one", "0..0"); err == nil {
		t.Error("stale overwrite")
	}
	if err = b.Delete("db", "one"); err == nil {
		t.Error("stale delete")
	}
	fresh, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if set, ok := fresh.Get("db", "one"); !ok || set.Selector != "1..1" {
		t.Fatal(set)
	}
}
