package cluster

import (
	"testing"

	"terox/internal/config"
)

func TestExpandHostTemplates(t *testing.T) {
	cases := []struct {
		name      string
		st        config.Storage
		wantFirst string
		wantLast  string
		firstDB   string
		lastDB    string
	}{
		{
			name: "sharded 128 master",
			st: config.Storage{
				HostTemplate: "db-shop-node{p1:03}",
				DBTemplate:   "master", Port: 5432, Count: 128,
			},
			wantFirst: "db-shop-node001",
			wantLast:  "db-shop-node128",
			firstDB:   "master", lastDB: "master",
		},
		{
			name: "numeric prefix and 32 shards",
			st: config.Storage{
				HostTemplate: "db-cart-42a-node{p1:03}",
				DBTemplate:   "master", Port: 5432, Count: 32,
			},
			wantFirst: "db-cart-42a-node001",
			wantLast:  "db-cart-42a-node032",
			firstDB:   "master", lastDB: "master",
		},
		{
			name: "legacy host 1-based, db 0-based",
			st: config.Storage{
				HostTemplate: "db-legacy-node{p1:02}",
				DBTemplate:   "shard_{p}", Port: 5432, Count: 32,
			},
			wantFirst: "db-legacy-node01",
			wantLast:  "db-legacy-node32",
			firstDB:   "shard_0", lastDB: "shard_31",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shards, err := Expand(&tc.st)
			if err != nil {
				t.Fatal(err)
			}
			if len(shards) != tc.st.Count {
				t.Fatalf("count = %d, want %d", len(shards), tc.st.Count)
			}
			if shards[0].Host != tc.wantFirst {
				t.Errorf("first host = %q, want %q", shards[0].Host, tc.wantFirst)
			}
			if shards[len(shards)-1].Host != tc.wantLast {
				t.Errorf("last host = %q, want %q", shards[len(shards)-1].Host, tc.wantLast)
			}
			if shards[0].DB != tc.firstDB {
				t.Errorf("first db = %q, want %q", shards[0].DB, tc.firstDB)
			}
			if shards[len(shards)-1].DB != tc.lastDB {
				t.Errorf("last db = %q, want %q", shards[len(shards)-1].DB, tc.lastDB)
			}
		})
	}
}

func TestDeriveHostTemplate(t *testing.T) {
	cases := []struct {
		first, last  string
		wantTemplate string
		wantCount    int
		wantWidth    int
	}{
		{
			first:        "db-shop-node001",
			last:         "db-shop-node128",
			wantTemplate: "db-shop-node{p1:03}",
			wantCount:    128, wantWidth: 3,
		},
		{
			first:        "db-legacy-node01",
			last:         "db-legacy-node32",
			wantTemplate: "db-legacy-node{p1:02}",
			wantCount:    32, wantWidth: 2,
		},
		{
			first:        "db-shop",
			last:         "db-shop",
			wantTemplate: "db-shop",
			wantCount:    1, wantWidth: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.first, func(t *testing.T) {
			d, err := DeriveHostTemplate(tc.first, tc.last)
			if err != nil {
				t.Fatal(err)
			}
			if d.HostTemplate != tc.wantTemplate {
				t.Errorf("template = %q, want %q", d.HostTemplate, tc.wantTemplate)
			}
			if d.Count != tc.wantCount {
				t.Errorf("count = %d, want %d", d.Count, tc.wantCount)
			}
			if d.Width != tc.wantWidth {
				t.Errorf("width = %d, want %d", d.Width, tc.wantWidth)
			}
		})
	}
}

func TestDeriveRoundTrip(t *testing.T) {
	first := "db-demo-node001"
	last := "db-demo-node128"
	d, err := DeriveHostTemplate(first, last)
	if err != nil {
		t.Fatal(err)
	}
	shards, err := Expand(&config.Storage{HostTemplate: d.HostTemplate, Count: d.Count, Port: 5432})
	if err != nil {
		t.Fatal(err)
	}
	if shards[0].Host != first {
		t.Errorf("first = %q, want %q", shards[0].Host, first)
	}
	if shards[len(shards)-1].Host != last {
		t.Errorf("last = %q, want %q", shards[len(shards)-1].Host, last)
	}
}

func TestExpandRejectsDuplicateTargets(t *testing.T) {
	// Repeated connection settings would route every write to the same database.
	_, err := Expand(&config.Storage{
		HostTemplate: "db", DBTemplate: "master", Port: 6432,
		User: "u", Count: 4,
	})
	if err == nil {
		t.Fatal("expected an error for count=4 with no placeholder (duplicate targets)")
	}

	if _, err := Expand(&config.Storage{
		HostTemplate: "db{p1}", DBTemplate: "master", Port: 6432,
		User: "u", Count: 4,
	}); err != nil {
		t.Fatalf("placeholdered host should expand cleanly: %v", err)
	}
	if _, err := Expand(&config.Storage{
		HostTemplate: "db", DBTemplate: "shard_{p}", Port: 6432,
		User: "u", Count: 4,
	}); err != nil {
		t.Fatalf("placeholdered db should expand cleanly: %v", err)
	}
	if _, err := Expand(&config.Storage{
		HostTemplate: "db", DBTemplate: "master", Port: 6432,
		User: "u", Count: 1,
	}); err != nil {
		t.Fatalf("single database should expand cleanly: %v", err)
	}
}

func TestExpandDisambiguatesCollidingLabels(t *testing.T) {
	shards, err := Expand(&config.Storage{
		HostTemplate: "pg-{p}-node", DBTemplate: "master", Port: 6432, Count: 3,
	})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(shards) != 3 {
		t.Fatalf("count = %d, want 3", len(shards))
	}

	seen := map[string]int{}
	for _, s := range shards {
		seen[s.Label]++
	}
	for label, n := range seen {
		if n != 1 {
			t.Errorf("label %q appears %d times, want unique", label, n)
		}
	}
	for _, want := range []string{"node#0", "node#1", "node#2"} {
		if seen[want] != 1 {
			t.Errorf("missing disambiguated label %q (got %v)", want, seen)
		}
	}

	// A label must round-trip through the selector to exactly one shard.
	for _, s := range shards {
		got, label, err := ParseSelector(shards, s.Label)
		if err != nil {
			t.Fatalf("ParseSelector(%q): %v", s.Label, err)
		}
		if len(got) != 1 {
			t.Fatalf("ParseSelector(%q) selected %d shards, want 1", s.Label, len(got))
		}
		if got[0].Position != s.Position || got[0].Host != s.Host {
			t.Errorf("ParseSelector(%q) -> pos %d host %q, want pos %d host %q",
				s.Label, got[0].Position, got[0].Host, s.Position, s.Host)
		}
		if label != s.Label {
			t.Errorf("ParseSelector(%q) label = %q, want %q", s.Label, label, s.Label)
		}
	}
}

func TestExpandKeepsUniqueLabels(t *testing.T) {
	shards, err := Expand(&config.Storage{
		HostTemplate: "pg-node{p1:03}", DBTemplate: "master", Port: 6432, Count: 4,
	})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	want := []string{"node001", "node002", "node003", "node004"}
	for i, w := range want {
		if shards[i].Label != w {
			t.Errorf("label[%d] = %q, want %q (unique labels must stay unchanged)", i, shards[i].Label, w)
		}
	}
}

func TestShardLabelDB(t *testing.T) {
	cases := []struct {
		label, db, want string
	}{
		{"node002", "shard_1", "node002/shard_1"},
		{"shard_0", "shard_0", "shard_0"},
		{"node002", "", "node002"},
		{"node002", "NODE002", "node002"},
	}
	for _, c := range cases {
		if got := (Shard{Label: c.label, DB: c.db}).LabelDB(); got != c.want {
			t.Errorf("LabelDB(label=%q db=%q) = %q, want %q", c.label, c.db, got, c.want)
		}
	}
}
