package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"terox/internal/cluster"
)

func TestEndpointWaitCancellation(t *testing.T) {
	m := NewManager()
	defer m.Close()
	s := cluster.Shard{Host: "localhost", Port: 1, DB: "unused", User: "test", SSLMode: "disable"}
	for range maxEndpointOperations {
		_, release, err := m.checkout(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	other := s
	other.Port++
	_, release, err := m.checkout(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}
	release()
	s.DB = "another"
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, _, err := m.WithReadTimeout("1s").checkout(ctx, s); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
