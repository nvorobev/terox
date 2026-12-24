package repl

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"time"

	"terox/internal/cluster"
	"terox/internal/db"
	"terox/internal/ui"
)

func (r *REPL) fanout(shards []cluster.Shard, sql string, readOnly bool, perShardTimeout time.Duration) []db.ShardResult {
	return r.fanoutLimit(context.Background(), shards, sql, readOnly, perShardTimeout, 0)
}

func (r *REPL) fanoutLimit(parent context.Context, shards []cluster.Shard, sql string, readOnly bool, perShardTimeout time.Duration, limit int) []db.ShardResult {
	ctx, cancel := signal.NotifyContext(parent, os.Interrupt)
	defer cancel()

	total := len(shards)
	showProgress := ui.Enabled && total > 3
	var onDone func(done, total int, sr db.ShardResult)
	if showProgress {
		var pmu sync.Mutex
		fails, last := 0, 0
		onDone = func(done, total int, sr db.ShardResult) {
			pmu.Lock()
			defer pmu.Unlock()
			if sr.Err != nil {
				fails++
			}
			if done > last {
				last = done
			}
			r.output().Printf("\r\x1b[K  running… %d/%d shards (%d failed) — Ctrl-C to cancel", last, total, fails)
		}
	}

	results := r.mgr.FanoutProgress(ctx, shards, sql, readOnly, r.cfg.Concurrency(len(shards)), perShardTimeout, limit, onDone)

	if showProgress {
		r.output().Print("\r\x1b[K")
	}
	if ctx.Err() != nil {
		ok := 0
		for _, sr := range results {
			if sr.Err == nil {
				ok++
			}
		}
		r.output().Printf("%s cancelled — %d/%d shards completed before Ctrl-C\n", ui.Danger.Render("⚠"), ok, total)
	}
	return results
}

// Cancel the active operation on interrupt without ending the REPL.
func interruptible() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}
