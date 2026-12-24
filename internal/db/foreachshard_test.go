package db

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"terox/internal/cluster"
)

func mkShards(n int) []cluster.Shard {
	shards := make([]cluster.Shard, n)
	for i := range shards {
		shards[i] = cluster.Shard{Position: i, Label: fmt.Sprintf("s%d", i)}
	}
	return shards
}

func TestForEachShardStopOnError(t *testing.T) {
	m := NewManager()
	defer m.Close()
	shards := mkShards(10)
	var ran int64
	results := m.ForEachShard(context.Background(), shards, 1, 0, true,
		func(ctx context.Context, s cluster.Shard) (int64, error) {
			atomic.AddInt64(&ran, 1)
			return 0, fmt.Errorf("boom on %s", s.Label)
		})
	if len(results) != len(shards) {
		t.Fatalf("want %d results, got %d", len(shards), len(results))
	}
	if got := atomic.LoadInt64(&ran); got != 1 {
		t.Errorf("stop-on-error with concurrency 1 should run exactly 1 shard, ran %d", got)
	}
	// A skipped shard is canceled, not successful.
	if results[0].Err == nil {
		t.Error("first shard should carry its boom error")
	}
	for _, r := range results[1:] {
		if r.Err == nil {
			t.Errorf("shard %s should have been short-circuited", r.Shard.Label)
		}
	}
}

func TestForEachShardContinueRunsAll(t *testing.T) {
	m := NewManager()
	defer m.Close()
	shards := mkShards(8)
	var ran int64
	m.ForEachShard(context.Background(), shards, 4, 0, false,
		func(ctx context.Context, s cluster.Shard) (int64, error) {
			atomic.AddInt64(&ran, 1)
			if s.Position == 0 {
				return 0, fmt.Errorf("boom")
			}
			return 0, nil
		})
	if got := atomic.LoadInt64(&ran); got != int64(len(shards)) {
		t.Errorf("continue mode should run all %d shards, ran %d", len(shards), got)
	}
}

func TestForEachShardNoSemaphoreLeak(t *testing.T) {
	m := NewManager()
	defer m.Close()
	shards := mkShards(20)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan []ExecResult, 1)
	go func() {
		done <- m.ForEachShard(ctx, shards, 4, 0, false,
			func(ctx context.Context, s cluster.Shard) (int64, error) { return 0, nil })
	}()
	select {
	case res := <-done:
		if len(res) != len(shards) {
			t.Fatalf("want %d results, got %d", len(shards), len(res))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ForEachShard deadlocked on a pre-cancelled context (semaphore leak)")
	}

	// A fresh call must still be able to acquire every slot.
	var ran int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		m.ForEachShard(context.Background(), mkShards(6), 4, 0, false,
			func(ctx context.Context, s cluster.Shard) (int64, error) {
				atomic.AddInt64(&ran, 1)
				return 0, nil
			})
	}()
	wg.Wait()
	if got := atomic.LoadInt64(&ran); got != 6 {
		t.Errorf("second call should run all 6 shards (no leaked slots), ran %d", got)
	}
}

func TestNinthExpiredShard(t *testing.T) {
	m := NewManager()
	defer m.Close()
	result := m.ForEachShard(context.Background(), mkShards(2), 1, time.Nanosecond, true, func(ctx context.Context, s cluster.Shard) (int64, error) {
		if ctx.Err() != nil {
			t.Errorf("started shard %d after deadline", s.Position)
		}
		return 1, nil
	})
	if result[0].Err != context.DeadlineExceeded || result[1].Err != context.Canceled {
		t.Fatal(result)
	}
}

func TestNinthCancelledFanout(t *testing.T) {
	m := NewManager()
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	shards := mkShards(32)
	for i := range shards {
		shards[i].DB = shards[i].Label
	}
	results := m.Fanout(ctx, shards, "select 1", true, 8, 0)
	for _, sr := range results {
		if sr.Err != context.Canceled {
			t.Fatal(sr)
		}
	}
	if len(m.pools) != 0 {
		t.Errorf("created %d pools after cancellation", len(m.pools))
	}
}
