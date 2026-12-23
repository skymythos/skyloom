package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type pausedProjectPurgeRunner struct {
	*chattest.MemoryRepository
	entered chan struct{}
	release chan struct{}
	key     string
}

func (r *pausedProjectPurgeRunner) CallProject(ctx context.Context, _ string, q api.Request) (json.RawMessage, error) {
	if q.IdempotencyKey != r.key {
		return json.Marshal(api.ProjectPurgeResult{ProjectID: q.ProjectID, NotStarted: true, Reason: "conflict"})
	}
	close(r.entered)
	select {
	case <-r.release:
		return json.Marshal(api.ProjectPurgeResult{ProjectID: q.ProjectID, Purged: true, ConversationIDs: []string{"main", "thread"}})
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func startPausedProjectPurge(t *testing.T, f projectPurgeFixture, runner *pausedProjectPurgeRunner) func() error {
	t.Helper()
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = runner
	done := make(chan error, 1)
	go func() { _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); done <- err }()
	select {
	case <-runner.entered:
	case err := <-done:
		t.Fatalf("purge did not reach Runner: %v", err)
	}
	finish := sync.OnceValue(func() error {
		close(runner.release)
		return <-done
	})
	t.Cleanup(func() {
		if err := finish(); err != nil {
			t.Error(err)
		}
	})
	return finish
}

func TestProjectPurgeConcurrentRejectedRequestDoesNotPolluteCentralState(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-concurrent-requests")
	runner := &pausedProjectPurgeRunner{MemoryRepository: chattest.NewMemoryRepository(), key: f.q.IdempotencyKey, entered: make(chan struct{}), release: make(chan struct{})}
	finish := startPausedProjectPurge(t, f, runner)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	changed := f.q
	changed.IdempotencyKey = "different"
	if _, err := f.app.ProjectOperation(ctx, f.p, changed); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("concurrent local refusal=%v", err)
	}
	requireNoProjectPurgeTombstone(t, f)
	if err := projectMetadataAdmission(ctx, f.db, workspaceagent.ProjectScope(f.p.SubjectID, f.q.WorkspaceID, "p")); err != nil {
		t.Fatalf("in-flight Runner purge retained central lock: %v", err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := f.db.PoolForTest().QueryRow(ctx, `SELECT conversation_ids FROM workspace_agent_project_purges WHERE state='completed'`).Scan(&ids); err != nil || len(ids) != 2 {
		t.Fatalf("accepted request receipt lost: %v %v", ids, err)
	}
}

func TestProjectPurgeFinalTransactionCleansMetadataWrittenDuringRPC(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-late-metadata")
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = &projectRuntimeRepository{MemoryRepository: chattest.NewMemoryRepository(), call: func(ctx context.Context, q api.Request) (json.RawMessage, error) {
		v := dispatchTestRecord("late-during-rpc")
		v.Operation.UserID, v.Operation.WorkspaceID, v.Operation.ProjectID = f.p.SubjectID, q.WorkspaceID, q.ProjectID
		if _, err := f.db.CreateDispatch(ctx, v); err != nil {
			return nil, err
		}
		return json.Marshal(api.ProjectPurgeResult{ProjectID: q.ProjectID, Purged: true})
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := f.app.ProjectOperation(ctx, f.p, f.q); err != nil {
		t.Fatalf("RPC held a central gate before local acceptance: %v", err)
	}
	var count int
	if err := f.db.PoolForTest().QueryRow(ctx, `SELECT count(*) FROM workspace_agent_project_dispatches`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("late metadata survived final cleanup: %d %v", count, err)
	}
}

func TestProjectPurgeMalformedRunnerReceiptCannotCreateTombstone(t *testing.T) {
	for _, raw := range []string{`{`, `{"projectId":"other","purged":true}`, `{"projectId":"p"}`, `{"projectId":"p","purged":true,"notStarted":true}`} {
		t.Run(raw, func(t *testing.T) {
			f := newProjectPurgeFixture(t, "purge-malformed-receipt")
			(*f.app.TurnsForTest().RepositoryPtrForTest()) = &projectRuntimeRepository{MemoryRepository: chattest.NewMemoryRepository(), call: func(context.Context, api.Request) (json.RawMessage, error) {
				return json.RawMessage(raw), nil
			}}
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
				t.Fatalf("malformed receipt=%v", err)
			}
			requireNoProjectPurgeTombstone(t, f)
		})
	}
}
