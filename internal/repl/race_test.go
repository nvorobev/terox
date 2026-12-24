package repl

import (
	"fmt"
	"io"
	"sync"
	"testing"

	"terox/internal/complete"
)

func TestCatalogStatusNoRace(t *testing.T) {
	cat := &complete.Catalog{Shards: 2, SearchPath: []string{"public"}, Coverage: map[string]int{}}
	r := &REPL{out: io.Discard, catalog: cat}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			// Simulate lazy column loads racing with catalog status reads.
			r.catalogMu.Lock()
			cat.SetColumnsWithCoverage("public", fmt.Sprintf("t%d", i), []complete.Column{
				{Schema: "public", Relation: fmt.Sprintf("t%d", i), Name: "c"}}, map[string]int{complete.ColumnCoverageKey("public", fmt.Sprintf("t%d", i), "c"): 1})
			r.catalogMu.Unlock()
		}
	}()

	for i := 0; i < 2000; i++ {
		_ = r.catalogStatus()
		if err := r.doCompletion(nil); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	wg.Wait()
}
