package store

import "testing"

func TestShardSetsRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	sets, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if err := sets.Set("item/prod", "canary", "0"); err != nil {
		t.Fatal(err)
	}
	if err := sets.Set("item/prod", "first4", "0..3"); err != nil {
		t.Fatal(err)
	}
	if err := sets.Set("item/prod", "canary", "1"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"a/b", "@x"}, {"../x", "0"}, {"", "0"}} {
		if err := sets.Set("item/prod", bad[0], bad[1]); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	again, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	list := again.List("item/prod")
	if len(list) != 2 || list[0].Name != "canary" || list[0].Selector != "1" || list[1].Selector != "0..3" {
		t.Fatalf("list: %+v", list)
	}
	if err := again.Delete("item/prod", "canary"); err != nil {
		t.Fatal(err)
	}
	if err := again.Delete("item/prod", "first4"); err != nil {
		t.Fatal(err)
	}
	if final, _ := LoadShardSets(); len(final.M) != 0 {
		t.Fatalf("empty storage key left behind: %+v", final.M)
	}
}

func TestShardSetsMergeStaleWritesAndDeletes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Set("s", "one", "0..0"); err != nil {
		t.Fatal(err)
	}
	if err = b.Set("s", "three", "2..2"); err != nil {
		t.Fatal(err)
	}
	if len(b.List("s")) != 2 {
		t.Fatal(b.M)
	}
	if err = a.Delete("s", "one"); err != nil {
		t.Fatal(err)
	}
	fresh, err := LoadShardSets()
	if err != nil {
		t.Fatal(err)
	}
	if sets := fresh.List("s"); len(sets) != 1 || sets[0].Name != "three" {
		t.Fatal(sets)
	}
}
