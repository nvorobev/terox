package target

import (
	"testing"

	"terox/internal/config"
)

func TestCoverageInvalidTargets(t *testing.T) {
	cfg := &config.Config{Services: map[string]*config.Service{"svc": {Storages: map[string]*config.Storage{"empty": nil, "dup": {HostTemplate: "localhost", DBTemplate: "postgres", Count: 2}}}}}
	for _, target := range []string{"incomplete", "bad/db", "svc/empty", "svc/dup/all"} {
		if _, err := Resolve(cfg, target); err == nil {
			t.Error(target)
		}
	}
}
