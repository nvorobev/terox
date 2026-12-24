package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"terox/internal/cluster"
)

func TestCoverageSavedState(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	sets, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	const k = "svc/local"
	if err := sets.Import(k, "picked", "2"); err != nil {
		t.Fatal(err)
	}
	if err := sets.Import(k, "picked", "2..2"); err != nil {
		t.Fatal(err)
	}
	if err := sets.Import(k, "picked", "3"); !errors.Is(err, ErrShardSetConflict) {
		t.Fatal(err)
	}
	again, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if set, ok := again.Get(k, "picked"); !ok || set.Selector != "2" {
		t.Fatal(set)
	}
	q, err := LoadQueries()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"z", "a"} {
		if err := q.Set(name, "select 1"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(q.Names(), []string{"a", "z"}) {
		t.Fatal(q.Names())
	}
	ledger, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.RecordChecksum(k, "a.sql", "first"); err != nil {
		t.Fatal(err)
	}
	for _, resume := range []bool{false, true} {
		for _, force := range []bool{false, true} {
			if err := ledger.CheckRevision(k, "a.sql", "first", resume, force); err != nil {
				t.Fatal(err)
			}
			if err := ledger.CheckRevision(k, "a.sql", "new", resume, force); (err == nil) != (force && !resume) {
				t.Error(resume, force, err)
			}
		}
	}
}

func TestCoverageLedgerRecovery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	d, err := dir()
	if err != nil || d != filepath.Join(home, ".config", "terox") {
		t.Fatal(d, err)
	}
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{`{`, `null`, `{"version":"4"}`, `{"version":2}`, `{"version":4,"M":{},"C":{},"Pending":{},"Revision":{},"Identity":{},"Active":{}}`, `{"legacy":42}`} {
		write("applied.json", bad)
		if _, err := LoadApplied(); err == nil {
			t.Error("accepted", bad)
		}
	}
	write("applied.json", "{}")
	for _, bad := range []string{"null", "{"} {
		write("checksums.json", bad)
		if _, err := LoadApplied(); err == nil {
			t.Error("accepted checksums", bad)
		}
	}
	write("queries.yaml", "queries: null\n")
	q, err := LoadQueries()
	if err != nil || q.M == nil {
		t.Fatal(err)
	}
	other, err := LoadQueries()
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Set("one", "select 1"); err != nil {
		t.Fatal(err)
	}
	if err := other.Set("one", "select 2"); err == nil {
		t.Error("overwrote another client")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := q.Delete("one"); err == nil {
		t.Fatal("removed query in another home")
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(d, "queries.yaml"))
	if _, err := LoadQueries(); err == nil {
		t.Error("loaded through a file")
	}
	if _, err := LoadApplied(); err == nil {
		t.Error("loaded through a file")
	}
}

func TestCoverageStageRebinding(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const key, name = "svc/local", "rename.sql"
	shards := []cluster.Shard{{Label: "a", Host: "db1", DB: "one"}, {Label: "b", Host: "db2", DB: "two"}}
	swapped := []cluster.Shard{shards[1], shards[0]}
	swapped[0].Label, swapped[1].Label = "a", "b"
	load := func() *Applied {
		t.Helper()
		a, err := LoadApplied()
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := load()
	if err := a.StartStage(key, name, "v1", nil, shards); err != nil {
		t.Fatal(err)
	}
	if err := a.FinishStage(key, name, map[string]string{"a": "first", "b": "second"}); err != nil {
		t.Fatal(err)
	}
	if err := a.StartStage(key, name, "v2", nil, shards[:1]); err != nil {
		t.Fatal(err)
	}
	if err := a.FinishStage(key, name, nil, "a"); err != nil {
		t.Fatal(err)
	}
	if err := a.StartStage(key, name, "v2", nil, swapped[:1]); err != nil {
		t.Fatal(err)
	}
	if err := a.FinishStage(key, name, map[string]string{"a": "new"}); err != nil {
		t.Fatal(err)
	}
	a = load()
	if err := a.CheckTargets(key, name, swapped[:1]); err != nil {
		t.Fatal(err)
	}
	if err := a.CheckTargets(key, name, swapped[1:]); err == nil {
		t.Fatal("lost unknown outcome after rename")
	}
	if previous := a.TargetShardsForVersion(key, name, swapped, "v1"); previous["b"] != "first" || len(previous) != 1 {
		t.Fatal(previous)
	}
	if latest := a.TargetShardsForVersion(key, name, swapped, "v2"); latest["a"] != "new" || len(latest) != 1 {
		t.Fatal(latest)
	}
	if err := a.StartStage(key, name, "v2", nil, swapped); err != nil {
		t.Fatal(err)
	}
	if err := a.FinishStage(key, name, map[string]string{"a": "again", "b": "verified"}); err != nil {
		t.Fatal(err)
	}
	if err := load().CheckStage(key, name); err != nil {
		t.Fatal(err)
	}
}
