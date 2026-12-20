package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProjectPurgeDeletesOnlyProvenSourceBindingsAndBlocksRebind(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-bindings")
	store := &environment.PostgresStore{Pool: f.db.PoolForTest()}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	user, ws := f.p.SubjectID, f.q.WorkspaceID
	b := environment.Binding{WorkspaceID: ws}
	for _, v := range []struct{ owner, kind, id string }{{user, "project", "p"}, {user, "conversation", "main"}, {user, "conversation", "thread"}, {user, "conversation", "keep"}, {"other", "conversation", "main"}} {
		if err := store.Bind(t.Context(), v.owner, v.kind, v.id, b); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatal(err)
	}
	if err := store.Bind(t.Context(), user, "project", "p", b); !errors.Is(err, environment.ErrConflict) {
		t.Fatalf("source binding recreated=%v", err)
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatalf("completed receipt retry=%v", err)
	}
	if err := store.Bind(t.Context(), user, "conversation", "main", b); !errors.Is(err, environment.ErrConflict) {
		t.Fatalf("purged conversation rebound=%v", err)
	}
	for _, id := range []string{"main", "thread"} {
		if _, exists, err := store.Get(t.Context(), user, "conversation", id); err != nil || exists {
			t.Fatalf("deleted binding %s exists=%v err=%v", id, exists, err)
		}
	}
	for _, v := range []struct{ owner, id string }{{user, "keep"}, {"other", "main"}} {
		if _, exists, err := store.Get(t.Context(), v.owner, "conversation", v.id); err != nil || !exists {
			t.Fatalf("other binding removed %+v %v", v, err)
		}
	}
}

func TestProjectPurgeRunnerCallDoesNotConsumeBusinessPool(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-small-pool")
	config := f.db.PoolForTest().Config().Copy()
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	r, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	(*f.app.DispatchesPtrForTest()) = r
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = &projectRuntimeRepository{MemoryRepository: chattest.NewMemoryRepository(), call: func(ctx context.Context, q api.Request) (json.RawMessage, error) {
		var one int
		if err := pool.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil {
			return nil, err
		}
		return json.Marshal(api.ProjectPurgeResult{ProjectID: q.ProjectID, Purged: true})
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := f.app.ProjectOperation(ctx, f.p, f.q); err != nil {
		t.Fatalf("Runner purge starved business pool=%v", err)
	}
}
