package db

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"terox/internal/cluster"
)

func TestFourteenthIndexRename(t *testing.T) {
	ck := indexCheck{table: "public.t", index: "ix", original: "ix"}
	for _, sql := range []string{"alter index if missing ix rename to bogus", "alter index if exists only ix", "alter index ix set tablespace somewhere", "alter index other.ix rename to bogus", "alter table another rename to bogus", "alter table public.t add column x int", "alter table public.t add constraint bogus check (x>0)", "alter table public.t add constraint bogus primary key using index other"} {
		ck.followRename(indexTokens(sql))
		if ck.index != "ix" || ck.table != "public.t" {
			t.Fatal(sql, ck)
		}
	}
	ck.followRename(indexTokens("alter index if exists public.ix rename to ix_new"))
	if ck.index != "ix_new" {
		t.Fatal(ck)
	}
	ck.followRename(indexTokens("alter table t rename to new_table"))
	if ck.table != "public.new_table" || ck.ambiguousTable != "public.t" {
		t.Fatal(ck)
	}
	if len(indexTokens(strings.Repeat("a ", 30))) != 18 {
		t.Fatal("unbounded token scan")
	}
	if _, table, _, _ := indexCreation("create index if not exists ix bad t (col)"); table != "" {
		t.Error(table)
	}
}

type checkRow14 struct{ err error }

func (r checkRow14) Scan(dest ...any) error {
	if r.err == nil {
		*dest[0].(*bool) = true
	}
	return r.err
}

type checkReader14 struct {
	n, fail int
	last    string
}

func (q *checkReader14) QueryRow(_ context.Context, _ string, values ...any) pgx.Row {
	q.n++
	if q.n == q.fail {
		return checkRow14{errors.New("offline")}
	}
	if len(values) == 3 {
		q.last = values[1].(string)
	}
	return checkRow14{}
}
func TestFourteenthIndexPostconditions(t *testing.T) {
	ck := indexCheck{table: "public.t2", ambiguousTable: "public.t", index: "new_ix", original: "ix"}
	for i, prefix := range []string{"", "resolve table", "resolve index", "verify index"} {
		q := &checkReader14{fail: i}
		err := ck.verify(t.Context(), q)
		if i == 0 {
			if err != nil || q.last != "ix" {
				t.Error(q, err)
			}
		} else if err == nil || !strings.HasPrefix(err.Error(), prefix) {
			t.Error(prefix, err)
		}
	}
}

func TestFourteenthPoolErrors(t *testing.T) {
	mgr := NewManager()
	defer mgr.Close()
	bad := cluster.Shard{Host: "localhost", Port: 5432, User: "user", DB: "local", Password: "private@value", SSLMode: "invalid"}
	if _, err := mgr.pool(t.Context(), bad); err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "invalid") {
		t.Fatal(err)
	}
	if RedactDSN("not a url") != "not a url" {
		t.Fatal("not a DSN")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	shards := make([]cluster.Shard, 42)
	for i := range shards {
		shards[i].Position = len(shards) - i
	}
	var mu sync.Mutex
	seen := map[int]bool{}
	rows := mgr.FanoutProgress(ctx, shards, "select 1", true, 0, 0, 0, func(done, total int, sr ShardResult) {
		mu.Lock()
		defer mu.Unlock()
		if seen[done] || done <= 0 || done > total || total != len(shards) || !errors.Is(sr.Err, context.Canceled) {
			t.Error(done, total, sr.Err)
		}
		seen[done] = true
	})
	if len(seen) != len(shards) || len(rows) != len(shards) {
		t.Fatal(len(seen), len(rows))
	}
	for i, sr := range rows {
		if sr.Shard.Position != i+1 || !errors.Is(sr.Err, context.Canceled) {
			t.Fatal(sr)
		}
	}
}
