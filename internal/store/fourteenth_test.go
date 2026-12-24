package store

import (
	"os"
	"testing"

	"terox/internal/cluster"
)

func TestFourteenthLedger(t *testing.T) {
	var a Applied
	const k = "svc/local"
	const name = "step.sql"
	if a.Shards(k, name) != nil {
		t.Fatal("unexpected shard")
	}
	release, err := a.Lock(k, name)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := a.StartStage(k, name, "v1", nil, []cluster.Shard{{Label: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.FinishStage(k, name, map[string]string{"a": "before"}); err != nil {
		t.Fatal(err)
	}
	if a.Shards(k, name)["a"] != "before" {
		t.Fatal(a.Shards(k, name))
	}
	if err := a.RecordChecksum(k, name, "v2"); err != nil || len(a.Shards(k, name)) != 0 {
		t.Fatal(err, a.Shards(k, name))
	}
	if err := a.Record(k, name, "a", "after"); err != nil || a.Shards(k, name)["a"] != "after" {
		t.Fatal(err, a.Shards(k, name))
	}
}

func TestFourteenthLedgerRecovery(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadApplied()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if release, err := a.Lock("k", "m"); err == nil {
		release()
		t.Fatal("locked invalid file")
	}
	if err := a.Record("k", "m", "a", "t"); err == nil {
		t.Fatal("rewrote invalid file")
	}
	if b, err := os.ReadFile(a.path); err != nil || string(b) != "{" {
		t.Fatal(string(b), err)
	}
	if err := os.Remove(a.path); err != nil {
		t.Fatal(err)
	}
	release, err := a.Lock("k", "m")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := os.Remove(a.path + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(a.path+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.Record("k", "m", "a", "t"); err == nil {
		t.Fatal("ignored missing lock")
	}
}
