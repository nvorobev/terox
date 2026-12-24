package db

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"terox/internal/cluster"
	"terox/internal/migration"
)

func liveShard(db string) cluster.Shard {
	host := os.Getenv("TEROX_LIVE_HOST")
	if host == "" {
		host = "localhost"
	}
	return cluster.Shard{
		Host:     host,
		Port:     55432,
		DB:       db,
		User:     "postgres",
		Password: "secret",
		SSLMode:  "disable",
	}
}

func liveSkip(t *testing.T) {
	if os.Getenv("TEROX_LIVE") == "" {
		t.Skip("set TEROX_LIVE=1 to run live PostgreSQL integration tests")
	}
}

func TestLiveReadOnlyBlocksWrite(t *testing.T) {
	liveSkip(t)
	m := NewManager()
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := liveShard("shard_0")
	if _, err := m.Exec(ctx, s, "update items.users set status='x'", true); err == nil {
		t.Fatal("expected read-only transaction to reject the UPDATE")
	}
}

func TestLiveMigrationRoleDoesNotLeak(t *testing.T) {
	liveSkip(t)
	m := NewManager()
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s := liveShard("shard_0")

	payload, err := migration.BuildTransactional(
		"update items.users set status = status;", "_fa", "5s", "500ms")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ExecOnce(ctx, s, payload); err != nil {
		t.Fatalf("migration exec failed: %v", err)
	}

	// Exercise both pooled connections to detect a role leaking between requests.
	for i := 0; i < 4; i++ {
		res, err := m.Exec(ctx, s, "select current_user", true)
		if err != nil {
			t.Fatalf("current_user query failed: %v", err)
		}
		if got := res.Rows[0][0]; got != "postgres" {
			t.Fatalf("role leaked: current_user = %v (want postgres)", got)
		}
	}
}

func TestLiveFanoutRead(t *testing.T) {
	liveSkip(t)
	m := NewManager()
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	shards := []cluster.Shard{liveShard("shard_0"), liveShard("shard_1"), liveShard("shard_2")}
	for i := range shards {
		shards[i].Position = i
		shards[i].Label = shards[i].DB
	}
	results := m.Fanout(ctx, shards, "select count(*) from items.users", true, 4, 5*time.Second)
	if len(results) != 3 {
		t.Fatalf("expected 3 shard results, got %d", len(results))
	}
	for _, sr := range results {
		if sr.Err != nil {
			t.Errorf("%s: %v", sr.Shard.Label, sr.Err)
		}
	}
}

func TestLiveCopyToErrorReturnsZero(t *testing.T) {
	liveSkip(t)
	m := NewManager()
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := liveShard("shard_0")
	n, err := m.CopyTo(ctx, s, io.Discard, "COPY (SELECT * FROM no_such_table_xyz) TO STDOUT")
	if err == nil {
		t.Fatal("expected COPY of a missing table to fail")
	}
	if n != 0 {
		t.Errorf("CopyTo must return 0 rows on error, got %d", n)
	}
}

func TestLiveCopyToReadOnly(t *testing.T) {
	liveSkip(t)
	m := NewManager()
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := liveShard("shard_0")

	n, err := m.CopyTo(ctx, s, io.Discard, "COPY (SELECT 1) TO STDOUT")
	if err != nil {
		t.Fatalf("read-only COPY should succeed: %v", err)
	}
	if n != 1 {
		t.Errorf("expected 1 row copied, got %d", n)
	}

	// A COPY subquery can attempt a write despite the direction being TO.
	if _, err := m.CopyTo(ctx, s, io.Discard,
		"COPY (SELECT * FROM (CREATE TABLE _terox_ro_probe(x int) RETURNING 1) q) TO STDOUT"); err == nil {
		t.Error("expected READ ONLY transaction to reject a writing COPY")
	}
}

type lostCopyReply struct{ pgx.Tx }

func (tx lostCopyReply) Commit(ctx context.Context) error {
	if err := tx.Tx.Commit(ctx); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func TestLiveLostCopyCommitReply(t *testing.T) {
	liveSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := NewManager()
	defer mgr.Close()
	pool, err := mgr.pool(ctx, liveShard("shard_0"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, "create temp table copy_reply(v int)"); err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n, err := copyInTransaction(ctx, lostCopyReply{tx}, strings.NewReader("42\n"), "COPY copy_reply FROM STDIN", nil)
	if n != 0 || !errors.Is(err, ErrUnconfirmed) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(n, err)
	}
	var v int
	if err = conn.QueryRow(ctx, "select v from copy_reply").Scan(&v); err != nil || v != 42 {
		t.Fatal(v, err)
	}
}
