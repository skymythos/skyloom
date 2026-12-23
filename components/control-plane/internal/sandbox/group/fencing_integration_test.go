package group

import (
	"context"
	"errors"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPostgresLifecycleContextExpiresAndVersionIncreases(t *testing.T) {
	repo, _ := postgresRepository(t)
	var stale context.Context
	var first uint64
	err := repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		stale = session.LifecycleContext(t.Context())
		first = sandbox.LifecycleOperationVersion(stale)
		return sandbox.CheckLifecycleOperation(stale)
	})
	if err != nil || first == 0 {
		t.Fatalf("first version=%d err=%v", first, err)
	}
	if err = sandbox.CheckLifecycleOperation(stale); !errors.Is(err, sandbox.ErrLifecycleSuperseded) {
		t.Fatalf("released session remained live: %v", err)
	}
	err = repo.WithGroup(t.Context(), "group-a", func(session Session) error {
		next := session.LifecycleContext(t.Context())
		if sandbox.LifecycleOperationVersion(next) <= first {
			t.Error("lifecycle version did not increase")
		}
		return sandbox.CheckLifecycleOperation(next)
	})
	if err != nil {
		t.Fatal(err)
	}
}
