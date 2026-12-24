package cluster

import (
	"fmt"
	"math"
	"testing"

	"terox/internal/config"
)

func TestCoverageHostRanges(t *testing.T) {
	for _, pair := range [][2]string{
		{"host", "other"}, {"host1", "host2-s3"}, {"db1-s1", "db2-s2"}, {"db1-old", "db1-new"}, {"db1-old", "db2-new"},
		{"host5", "host4"}, {"db1", "db03"}, {"db999999999999999999999999", "db2"}, {"db2", "db999999999999999999999999"}, {"db0", fmt.Sprintf("db%d", math.MaxInt)},
	} {
		if value, err := DeriveHostTemplate(pair[0], pair[1]); err == nil {
			t.Error(pair, value)
		}
	}
	got, err := DeriveHostTemplate("dc5-db1-zone2", "dc5-db13-zone2")
	if err != nil || got.HostTemplate != "dc5-db{p1}-zone2" || got.Count != 13 || got.Width != 0 {
		t.Fatal(got, err)
	}
	if _, err := Expand(&config.Storage{}); err == nil {
		t.Error("empty host")
	}
	if shards, err := Expand(&config.Storage{HostTemplate: "localhost"}); err != nil || len(shards) != 1 || shards[0].DB != "master" {
		t.Fatal(shards, err)
	}
	if hostLabel("db-node01.", 0) != "node01" {
		t.Error("trailing dot included in shard label")
	}
	if hostLabel(".", 3) != "p3" {
		t.Error("no fallback label")
	}
}
