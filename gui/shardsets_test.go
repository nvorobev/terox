package main

import "testing"

func TestImportShardSetConflict(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	app := &App{}
	if err := app.SaveShardSet("svc", "local", "canary", "0..0", ""); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		selector string
		want     bool
	}{{"all", false}, {"0", true}, {"0..0", true}} {
		if ok, err := app.ImportShardSet("svc", "local", "canary", tc.selector); err != nil || ok != tc.want {
			t.Fatalf("import %q: %v, %v", tc.selector, ok, err)
		}
	}
	if ok, err := app.ImportShardSet("svc", "local", "bad name", "all"); err == nil || ok {
		t.Fatal("invalid import treated as a name conflict")
	}
	if sets, err := app.ShardSets("svc", "local"); err != nil || len(sets) != 1 || sets[0].Selector != "0..0" {
		t.Fatalf("sets: %v, %v", sets, err)
	}
}
func TestReviewedShardSet(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	app := &App{}
	if err := app.SaveShardSet("svc", "db", "x", "0", ""); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveShardSet("svc", "db", "x", "1", "0..0"); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveShardSet("svc", "db", "x", "all", "0..0"); err == nil {
		t.Fatal("overwritten")
	}
	if err := app.DeleteShardSet("svc", "db", "x", "0..0"); err == nil {
		t.Fatal("deleted")
	}
	if err := app.DeleteShardSet("svc", "db", "x", "1..1"); err != nil {
		t.Fatal(err)
	}
}
