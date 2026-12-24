package target

import (
	"testing"

	"terox/internal/config"
)

func TestResolveSharedTargetSyntax(t *testing.T) {
	cfg := &config.Config{Services: map[string]*config.Service{"item": {Storages: map[string]*config.Storage{
		"prod": {HostTemplate: "db-{p1:02}", DBTemplate: "shard_{p}", Port: 5432, User: "u", Count: 5},
	}}}}
	shards, err := Resolve(cfg, "item/prod/0,2..3")
	if err != nil {
		t.Fatal(err)
	}
	if len(shards) != 3 || shards[0].Position != 0 || shards[1].Position != 2 || shards[2].Position != 3 {
		t.Fatalf("unexpected shards: %+v", shards)
	}
}
