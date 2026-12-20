package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type purgeRunnerFake struct {
	*chattest.MemoryRepository
	mu               sync.Mutex
	project          api.Project
	calls            []api.Request
	failure          error
	notStartedReason string
	missing          bool
	accepted         string
	receipt          *api.ProjectPurgeResult
	beforePurge      func()
}

func (r *purgeRunnerFake) CallProject(_ context.Context, user string, q api.Request) (json.RawMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, q)
	switch q.Operation {
	case "project.get":
		if r.missing {
			return nil, workspaceagent.ErrNotFound
		}
		return json.Marshal(r.project)
	case "project.list":
		return json.Marshal([]api.Project{r.project})
	case "project.purge":
		return r.purge(user, q)
	default:
		return nil, workspaceagent.ErrInvalid
	}
}

func (r *purgeRunnerFake) purge(user string, q api.Request) (json.RawMessage, error) {
	if r.beforePurge != nil {
		r.beforePurge()
	}
	if r.failure != nil {
		return nil, r.failure
	}
	if r.receipt != nil {
		if r.accepted != workspaceagent.DispatchHashForTest(q) {
			return nil, workspaceagent.ErrIdempotencyConflict
		}
		return json.Marshal(r.receipt)
	}
	if r.project.UserID != user {
		return nil, workspaceagent.ErrForbidden
	}
	var input api.ProjectPurgeRequest
	if json.Unmarshal(q.Value, &input) != nil {
		return nil, workspaceagent.ErrInvalid
	}
	reason := r.notStartedReason
	if reason == "" {
		reason = r.purgeRefusal(q, input)
	}
	if reason != "" {
		return json.Marshal(api.ProjectPurgeResult{ProjectID: q.ProjectID, NotStarted: true, Reason: reason})
	}
	r.accepted, r.missing = workspaceagent.DispatchHashForTest(q), true
	r.receipt = &api.ProjectPurgeResult{ProjectID: q.ProjectID, Purged: true, ConversationIDs: []string{"main", "thread"}}
	return json.Marshal(r.receipt)
}

func (r *purgeRunnerFake) purgeRefusal(q api.Request, input api.ProjectPurgeRequest) string {
	if !r.project.Archived || r.project.Revision != q.ExpectedRevision || r.project.Name != input.ConfirmName {
		return "conflict"
	}
	return ""
}

type projectPurgeFixture struct {
	app    *workspaceagent.Application
	db     *workspaceagent.PostgresRepository
	runner *purgeRunnerFake
	p      iam.Principal
	q      api.Request
}

func newProjectPurgeFixture(t *testing.T, label string) projectPurgeFixture {
	t.Helper()
	db, _, ws, user := newPostgresFixture(t, label)
	runner := &purgeRunnerFake{MemoryRepository: chattest.NewMemoryRepository(), project: api.Project{ID: "p", UserID: user, WorkspaceID: ws, Name: "name", Archived: true, Revision: 7}}
	return projectPurgeFixture{
		app: workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: runner}), Dispatches: db}), db: db, runner: runner,
		p: iam.Principal{SubjectID: user, WorkspaceIDs: []string{ws}},
		q: api.Request{Operation: "project.purge", WorkspaceID: ws, ProjectID: "p", ExpectedRevision: 7, IdempotencyKey: "purge", Value: json.RawMessage(`{"confirmName":"name"}`)},
	}
}

func requireNoProjectPurgeTombstone(t *testing.T, f projectPurgeFixture) {
	t.Helper()
	var count int
	err := f.db.PoolForTest().QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_project_purges WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3`, f.p.SubjectID, f.q.WorkspaceID, f.q.ProjectID).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("Runner rejection/failure persisted central gate: count=%d err=%v", count, err)
	}
}

func TestProjectPurgeRunnerFailureDoesNotPersistCentralGate(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-runner-first")
	f.runner.failure = workspaceagent.ErrAgentServerUnavailable
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("Runner failure=%v", err)
	}
	requireNoProjectPurgeTombstone(t, f)
	f.runner.failure = nil
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatal(err)
	}
	calls := len(f.runner.calls)
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil || len(f.runner.calls) != calls {
		t.Fatalf("completed replay touched Runner: %v", err)
	}
	f.q.ExpectedRevision++
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed completed request=%v", err)
	}
}

func TestProjectPurgeRevisionChangeRejectsWithoutPoisoningNewRequest(t *testing.T) {
	f := newProjectPurgeFixture(t, "purge-revision-race")
	f.runner.beforePurge = func() {
		f.runner.project.Revision++
		f.runner.beforePurge = nil
	}
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("stale revision=%v", err)
	}
	requireNoProjectPurgeTombstone(t, f)
	f.q.ExpectedRevision++
	f.q.IdempotencyKey = "new-revision"
	if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
		t.Fatalf("fresh revision could not recover: %v", err)
	}
	for _, call := range f.runner.calls {
		if call.Operation != "project.purge" {
			t.Fatalf("purge relied on nonauthoritative preflight: %s", call.Operation)
		}
	}
}

func TestProjectPurgeNotStartedPreservesErrorAndAllowsNewRequest(t *testing.T) {
	for _, test := range []struct {
		reason string
		want   error
	}{{"active", workspaceagent.ErrConflict}, {"conflict", workspaceagent.ErrConflict}, {"preflight_failed", workspaceagent.ErrConflict}, {"invalid", workspaceagent.ErrInvalid}, {"unavailable", workspaceagent.ErrCapabilityUnavailable}, {"unknown", workspaceagent.ErrAgentServerUnavailable}} {
		t.Run(test.reason, func(t *testing.T) {
			f := newProjectPurgeFixture(t, "purge-not-started")
			f.runner.notStartedReason = test.reason
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); !errors.Is(err, test.want) {
				t.Fatalf("NotStarted %s=%v", test.reason, err)
			}
			requireNoProjectPurgeTombstone(t, f)
			f.runner.notStartedReason = ""
			f.q.IdempotencyKey = "retry-after-refusal"
			if _, err := f.app.ProjectOperation(t.Context(), f.p, f.q); err != nil {
				t.Fatalf("new request after refusal=%v", err)
			}
		})
	}
}
