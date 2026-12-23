package autopilot_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSessionAdmissionRetry(t *testing.T) {
	svc := &autopilot.Service{Store: autopilot.NewMemoryStore(), Orch: newFakeOrch(), DefaultClusterID: "test"}
	verifySessionRetry(t, svc)
}

func verifySessionRetry(t *testing.T, svc *autopilot.Service) {
	t.Helper()
	ctx := t.Context()
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	agent, err := svc.SaveAgent(ctx, owner, validAgent("ws"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.PublishAgent(ctx, owner, "ws", agent.ID); err != nil {
		t.Fatal(err)
	}
	input := autopilot.CreateSessionInput{InitialMessage: "first", IdempotencyKey: "create-1"}
	var wg sync.WaitGroup
	var results [10]autopilot.Session
	for i := range results {
		wg.Go(func() {
			receipt, createErr := svc.CreateSession(ctx, "ws", agent.ID, "owner", input)
			if createErr != nil {
				t.Errorf("concurrent creation: %v", createErr)
			}
			results[i] = receipt
		})
	}
	wg.Wait()
	first := results[0]
	for _, r := range results {
		if r.ID == "" || r.ID != first.ID || r.ManagedRunID != first.ManagedRunID || r.AgentVersion != 1 {
			t.Fatalf("different creation receipt: %+v", r)
		}
	}
	if events, err := svc.Store.ListEvents(ctx, "ws", first.ID); err != nil || len(events) != 1 || events[0].Kind != "user.message" {
		t.Fatalf("first event: %+v %v", events, err)
	}
	if _, err := svc.PublishAgent(ctx, owner, "ws", agent.ID); err != nil {
		t.Fatal(err)
	}
	svc.ResolveCluster = func(context.Context, string) (string, error) {
		return "", errors.New("must not prepare a second launch")
	}
	replay, err := svc.CreateSession(ctx, "ws", agent.Slug, "owner", input)
	if err != nil || replay.AgentVersion != 1 || replay.ID != first.ID {
		t.Fatalf("replay after republish: %+v %v", replay, err)
	}
	input.InitialMessage = "other"
	if _, err := svc.CreateSession(ctx, "ws", agent.ID, "owner", input); !errors.Is(err, autopilot.ErrConflict) {
		t.Fatalf("different intent: %v", err)
	}
	if _, err := svc.CreateSession(ctx, "ws", agent.ID, "another", input); !errors.Is(err, autopilot.ErrUnavailable) {
		t.Fatalf("cross-actor receipt: %v", err)
	}
	input.IdempotencyKey = strings.Repeat("k", 201)
	if _, err := svc.CreateSession(ctx, "ws", agent.ID, "owner", input); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("oversize key: %v", err)
	}
	svc.ResolveCluster = nil
}

func TestSessionAdmissionTransaction(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx := t.Context()
	store := autopilot.NewPostgresStore(pool)
	runs := managed.NewPostgresStore(pool)
	for _, migrate := range []func(context.Context) error{store.Migrate, runs.Migrate, store.Migrate} {
		if err := migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	orch, err := managed.NewOrchestrator(managed.Config{Pool: &e2bpool.Pool{}, Store: runs, Blobs: transcriptstore.NewMemoryBlobSink()})
	if err != nil {
		t.Fatal(err)
	}
	svc := &autopilot.Service{Store: store, Orch: orch, DefaultClusterID: "test"}
	verifySessionRetry(t, svc)
	checkCounts := func(n int) {
		t.Helper()
		for _, table := range []string{"managed_runs", "autopilot_sessions", "autopilot_session_events"} {
			var count int
			if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()).Scan(&count); err != nil || count != n {
				t.Fatalf("%s count %d want %d, err=%v", table, count, n, err)
			}
		}
	}
	checkCounts(1)
	svc.ResolveSessionModel = func(context.Context, string, string) (string, managed.ModelSpec, error) {
		return "", managed.ModelSpec{APIKey: "not-persistable"}, nil
	}
	input := autopilot.CreateSessionInput{IdempotencyKey: "recover", InitialMessage: "retry"}
	if _, err = svc.CreateSession(ctx, "ws", "triage-bot", "owner", input); err == nil {
		t.Fatal("admitted a run without durable material")
	}
	checkCounts(1)
	svc.ResolveSessionModel = nil
	if _, err = svc.CreateSession(ctx, "ws", "triage-bot", "owner", input); err != nil {
		t.Fatal(err)
	}
	checkCounts(2)
}
