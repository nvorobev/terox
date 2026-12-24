package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"terox/internal/cluster"
)

func TestRevisionLockAndAtomicStages(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	load := func() *Applied {
		t.Helper()
		a, err := LoadApplied()
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a, b := load(), load()
	const key = "svc/db"
	const name = "001.sql"
	if err := a.Record(key, name, "a", "10"); err != nil {
		t.Fatal(err)
	}
	if err := b.Record(key, name, "b", "11"); err != nil {
		t.Fatal(err)
	}
	if len(load().Shards(key, name)) != 2 {
		t.Fatal("lost shard from stale snapshot")
	}
	unlock, err := a.Lock(key, name)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if release, err := b.Lock(key, name); err == nil {
		release()
		t.Fatal("two writers on the same migration")
	}
	if err = a.StartStage(key, name, "v2", nil, []cluster.Shard{{Label: "a"}}); err != nil {
		t.Fatal(err)
	}
	if load().CheckStage(key, name) == nil {
		t.Fatal("unconfirmed stage allowed resume")
	}
	if err = b.Record(key, "other", "b", "12"); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage(key, name, map[string]string{"a": "13"}); err != nil {
		t.Fatal(err)
	}
	fresh := load()
	// Only "a" was explicitly reconciled. The imported "b" still needs review.
	if fresh.CheckTargets(key, name, []cluster.Shard{{Label: "b"}}) == nil {
		t.Fatal("unverified b became resumable")
	}
	if fresh.CheckTargets(key, name, []cluster.Shard{{Label: "a"}}) != nil || fresh.C[key][name] != "v2" || len(fresh.Shards(key, name)) != 1 || fresh.Shards(key, "other")["b"] != "12" {
		t.Fatalf("bad snapshot: %+v", fresh)
	}
}
func TestLegacyLedgerImport(t *testing.T) {
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", d)
	root := filepath.Join(d, "terox")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	for f, data := range map[string]string{"applied.json": `{"s/d":{"x":{"a":"10"}}}`, "checksums.json": `{"s/d":{"x":"v1"}}`} {
		if err := os.WriteFile(filepath.Join(root, f), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if a.Shards("s/d", "x")["a"] != "10" || a.C["s/d"]["x"] != "v1" {
		t.Fatal("lost legacy history")
	}
}

func TestRepeatSameSQLAndLostCommit(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{"a", "b", "c"}
	shards := []cluster.Shard{{Label: "a"}, {Label: "b"}, {Label: "c"}}
	if err = a.StartStage("s", "x", "sum", labels, shards); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"a": "1", "b": "1", "c": "1"}); err != nil {
		t.Fatal(err)
	}
	if err = a.StartStage("s", "x", "sum", labels, shards[:1]); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"a": "2"}); err != nil {
		t.Fatal(err)
	}
	if len(a.Shards("s", "x")) != 1 {
		t.Fatal("old successes counted in a new rollout")
	}
	if err = a.StartStage("s", "x", "sum", nil, shards[1:]); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"b": "2"}, "c"); err != nil {
		t.Fatal(err)
	}
	fresh, err := LoadApplied()
	if err != nil || fresh.CheckStage("s", "x") == nil || len(fresh.Shards("s", "x")) != 2 {
		t.Fatal(fresh, err)
	}
}

func TestPendingSurvivesForceOnAnotherShardAndRevision(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	shards := []cluster.Shard{{Label: "a", Host: "localhost", DB: "a"}, {Label: "b", Host: "localhost", DB: "b"}}
	if err = a.StartStage("s", "x", "v1", nil, shards[1:]); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", nil, "b"); err != nil {
		t.Fatal(err)
	}
	if err = a.StartStage("s", "x", "v2", []string{"a", "b"}, shards[:1]); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"a": "ts"}); err != nil {
		t.Fatal(err)
	}
	fresh, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if fresh.CheckTargets("s", "x", shards) == nil || fresh.CheckTargets("s", "x", shards[:1]) != nil {
		t.Fatal("wrong unresolved targets")
	}
	// Even a deterministic failure on the retry cannot prove the previous outcome.
	if err = fresh.StartStage("s", "x", "v2", nil, shards[1:]); err != nil {
		t.Fatal(err)
	}
	if err = fresh.FinishStage("s", "x", nil); err != nil {
		t.Fatal(err)
	}
	if fresh.CheckStage("s", "x") == nil {
		t.Fatal("lost unresolved b")
	}
	if err = fresh.StartStage("s", "x", "v2", nil, shards[1:]); err != nil {
		t.Fatal(err)
	}
	if err = fresh.FinishStage("s", "x", map[string]string{"b": "ts2"}); err != nil {
		t.Fatal(err)
	}
	if err = fresh.CheckTargets("s", "x", shards); err != nil {
		t.Fatal(err)
	}
}

func TestVersionTwoCannotProveDatabaseIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	old := `{"version":2,"M":{"s":{"x":{"a":"ts"}}},"C":{"s":{"x":"sum"}},"Pending":{},"Revision":{}}`
	if err = os.WriteFile(a.path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	a, err = LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if a.CheckTargets("s", "x", []cluster.Shard{{Label: "a"}}) == nil {
		t.Fatal("v2 success treated as verified")
	}
	renamed := []cluster.Shard{{Label: "renamed", Host: "localhost", Port: 5432, DB: "test"}}
	if a.CheckTargets("s", "x", renamed) == nil {
		t.Fatal("unknown legacy endpoint silently retried after rename")
	}
	if err = a.StartStage("s", "x", "sum", nil, renamed); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"renamed": "ok"}); err != nil {
		t.Fatal(err)
	}
	if err = a.CheckTargets("s", "x", renamed); err != nil {
		t.Fatal(err)
	}
	if a.CheckTargets("s", "x", []cluster.Shard{{Label: "other", DB: "other"}}) == nil {
		t.Fatal("explicit reapply authorized unrelated unknown endpoints")
	}
}

func TestResetCannotRebindUnvisitedShard(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ledger, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	targets := []cluster.Shard{{Host: "localhost", DB: "one", Port: 5432, Label: "a"}, {Host: "localhost", DB: "two", Port: 5432, Label: "b"}}
	if err = ledger.StartStage("s", "x", "sum", nil, targets); err != nil {
		t.Fatal(err)
	}
	if err = ledger.FinishStage("s", "x", map[string]string{"a": "1", "b": "1"}); err != nil {
		t.Fatal(err)
	}
	if err = ledger.StartStage("s", "x", "sum", []string{"a", "b"}, targets[:1]); err != nil {
		t.Fatal(err)
	}
	if err = ledger.FinishStage("s", "x", map[string]string{"a": "2"}); err != nil {
		t.Fatal(err)
	}
	if err = ledger.CheckTargets("s", "x", targets); err != nil {
		t.Fatal(err)
	}
	targets[1].DB = "three"
	if err = ledger.CheckTargets("s", "x", targets); err == nil {
		t.Fatal("resume crossed database after canary reset")
	}
}

func TestV3ResumeAfterRelabelAndPartialReapply(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	targets := []cluster.Shard{{Host: "localhost", DB: "a", Label: "a"}, {Host: "localhost", DB: "b", Label: "b"}}
	if err = a.StartStage("s", "x", "sum", nil, targets); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"a": "1", "b": "1"}); err != nil {
		t.Fatal(err)
	}
	// Write the original v3 layout, with no Sums section.
	a.Version = 3
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw, "Sums")
	data, err = json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(a.path, data, 0600); err != nil {
		t.Fatal(err)
	}
	a, err = LoadApplied()
	if err != nil || a.Version != 4 {
		t.Fatal(a, err)
	}
	targets[0].Label = "first"
	targets[1].Label = "second"
	if err = a.CheckTargets("s", "x", targets); err != nil || len(a.TargetShards("s", "x", targets)) != 2 {
		t.Fatal(err, a)
	}
	if err = a.StartStage("s", "x", "sum", a.ResetLabels("s", "x", targets), targets[:1]); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"first": "2"}); err != nil {
		t.Fatal(err)
	}
	a, err = LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if done := a.TargetShards("s", "x", targets); len(done) != 1 || done["first"] != "2" {
		t.Fatal(done)
	}
	if err = a.StartStage("s", "x", "sum", nil, targets[1:]); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", nil, "second"); err != nil {
		t.Fatal(err)
	}
	targets[1].Label = "new"
	if err = a.CheckTargets("s", "x", targets); err == nil {
		t.Fatal("relabel permitted unconfirmed retry")
	}
	if err = a.StartStage("s", "x", "sum", nil, targets[1:]); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishStage("s", "x", map[string]string{"new": "3"}); err != nil {
		t.Fatal(err)
	}
	if err = a.CheckTargets("s", "x", targets); err != nil {
		t.Fatal(err)
	}
	targets[0].DB = "b"
	if err = a.StartStage("s", "x", "sum", nil, targets); err == nil {
		t.Fatal("duplicate endpoint accepted")
	}
}

func TestFailedRevisionRetainsLastConfirmedEndpoint(t *testing.T) {
	// A failed canary may itself already have the previous version, under an old label.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	targets := []cluster.Shard{{Host: "localhost", DB: "one", Label: "a"}, {Host: "localhost", DB: "two", Label: "b"}}
	step := func(sum string, stage []cluster.Shard, success map[string]string) {
		t.Helper()
		if err := a.StartStage("s", "x", sum, a.ResetLabels("s", "x", stage), stage); err != nil {
			t.Fatal(err)
		}
		if err := a.FinishStage("s", "x", success); err != nil {
			t.Fatal(err)
		}
	}
	step("A", targets[:1], map[string]string{"a": "first"})
	targets[0].Label = "alias"
	step("B", targets[:1], nil)
	step("A", targets[1:], map[string]string{"b": "last"})
	fresh, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if got := fresh.TargetShards("s", "x", targets); got["alias"] != "first" || got["b"] != "last" {
		t.Fatal(got)
	}
}
