package db

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"terox/internal/cluster"
)

// A single server can host many databases. Per-pool limits alone cannot bound the total
// connections to that endpoint.
const (
	maxEndpointOperations = 32
	maxEndpointIdle       = 16
)

type endpoint struct {
	host string
	port int
}
type endpointBudget struct {
	slots chan struct{}
	mu    sync.Mutex
	idle  map[*pgx.Conn]struct{}
}

func (m *Manager) budget(s cluster.Shard) *endpointBudget {
	key := endpoint{s.Host, s.Port}
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.budgets[key]
	if b == nil {
		b = &endpointBudget{slots: make(chan struct{}, maxEndpointOperations), idle: make(map[*pgx.Conn]struct{})}
		m.budgets[key] = b
	}
	return b
}

// Stop counting idle connections on checkout or expiry.
// pgx closes released connections that exceed the cap.
func (b *endpointBudget) configure(cfg *pgxpool.Config) {
	forget := func(c *pgx.Conn) {
		b.mu.Lock()
		delete(b.idle, c)
		b.mu.Unlock()
	}
	cfg.BeforeClose = forget
	cfg.PrepareConn = func(_ context.Context, c *pgx.Conn) (bool, error) { forget(c); return true, nil }
	cfg.AfterRelease = func(c *pgx.Conn) bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.idle) >= maxEndpointIdle {
			return false
		}
		b.idle[c] = struct{}{}
		return true
	}
}

// Reserve capacity before Acquire can open a connection.
// Queue time counts against the shard deadline.
func (m *Manager) checkout(ctx context.Context, s cluster.Shard) (*pgxpool.Pool, func(), error) {
	p, err := m.pool(ctx, s)
	if err != nil {
		return nil, nil, err
	}
	slots := m.budget(s).slots
	select {
	case slots <- struct{}{}:
		return p, func() { <-slots }, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}
