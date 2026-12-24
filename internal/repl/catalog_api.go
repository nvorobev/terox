package repl

import (
	"terox/internal/cluster"
	"terox/internal/complete"
	"terox/internal/db"
)

// BuildCompletionCatalog exposes the same catalog loader used by the REPL to
// other trusted frontends. Keeping this as a thin wrapper prevents the GUI from
// growing a second, subtly different catalog implementation.
func BuildCompletionCatalog(mgr *db.Manager, targets []cluster.Shard, concurrency int) (*complete.Catalog, error) {
	cat, err := buildCatalog(mgr, targets, concurrency)
	if cat != nil {
		cat.Index()
	}
	return cat, err
}

// FetchCompletionColumns loads lazy column metadata using the same coverage
// rules as terminal completion.
func FetchCompletionColumns(mgr *db.Manager, targets []cluster.Shard, concurrency int, schema, relation string) ([]complete.Column, map[string]int) {
	return fetchColumns(mgr, targets, concurrency, schema, relation)
}
