// Package target resolves a service/storage[/selector] expression into concrete
// shards. Both the terminal client and the GUI use this package so selectors
// cannot drift between frontends.
package target

import (
	"fmt"
	"strings"

	"terox/internal/cluster"
	"terox/internal/config"
)

// Resolve expands service/storage[/selector]. An omitted selector means all.
func Resolve(cfg *config.Config, value string) ([]cluster.Shard, error) {
	parts := strings.SplitN(strings.TrimSpace(value), "/", 3)
	if len(parts) < 2 {
		return nil, fmt.Errorf("target must be service/storage[/selector], got %q", value)
	}
	svc, ok := cfg.Services[parts[0]]
	if !ok || svc == nil {
		return nil, fmt.Errorf("unknown service %q", parts[0])
	}
	st, ok := svc.Storages[parts[1]]
	if !ok || st == nil {
		return nil, fmt.Errorf("unknown or empty storage %q in service %q", parts[1], parts[0])
	}
	shards, err := cluster.Expand(st)
	if err != nil {
		return nil, err
	}
	selector := "all"
	if len(parts) == 3 && strings.TrimSpace(parts[2]) != "" {
		selector = strings.TrimSpace(parts[2])
	}
	targets, _, err := cluster.ParseSelector(shards, selector)
	return targets, err
}
