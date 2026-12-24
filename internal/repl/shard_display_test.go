package repl

import (
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"

	"terox/internal/cluster"
)

func TestShardMenuDisplaysOnePosition(t *testing.T) {
	r, out := auditFourteen(t)
	r.shards = []cluster.Shard{
		{Position: 0, Label: "node001", DB: "master"},
		{Position: 1, Label: "0", DB: "db,1 · replica"},
	}
	labels := shardMenuLabels(r.shards)
	if labels[0] != "0 · node001/master" || labels[1] != "1 · 0/db,1 · replica" {
		t.Fatalf("menu: %q", labels)
	}
	r.runMenu = func(f *huh.Form) error {
		return f.WithAccessible(true).WithOutput(io.Discard).WithInput(strings.NewReader("3\n")).Run()
	}
	for _, choose := range []func() error{
		func() error { _, err := r.selectShardMenu(false); return err },
		func() error { return r.resolveTargets("") },
	} {
		if err := r.resolveTargets("0"); err != nil || len(r.targets) != 1 || r.targets[0].Position != 1 {
			t.Fatalf("numeric label: %v, %v", r.targets, err)
		}
		if err := choose(); err != nil || len(r.targets) != 1 || r.targets[0].Position != 0 {
			t.Fatalf("menu position: %v, %v", r.targets, err)
		}
	}

	if err := r.doShardSets([]string{"save", "one"}); err != nil {
		t.Fatal(err)
	}
	if err := r.doShardSets(nil); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); !strings.Contains(text, "saved @one = 0 for") || strings.Contains(text, "0..0") {
		t.Fatalf("set display: %q", text)
	}
	if sel, err := r.shardSetSelector("one"); err != nil || sel != "0..0" {
		t.Fatalf("saved selector: %q, %v", sel, err)
	}
}

func TestDisplaySelector(t *testing.T) {
	for sel, want := range map[string]string{
		"0..0": "0", "12..12": "12", "0..1": "0..1", "0,2..4": "0,2..4", "all": "all", "": "",
	} {
		if got := displaySelector(sel); got != want {
			t.Errorf("displaySelector(%q) = %q, want %q", sel, got, want)
		}
	}
}
