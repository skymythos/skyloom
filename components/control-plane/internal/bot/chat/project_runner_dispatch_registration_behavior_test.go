package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type registrationProjectRepository struct{ *threadToolRepository }

func (r registrationProjectRepository) CallProject(ctx context.Context, owner string, request api.Request) (json.RawMessage, error) {
	if request.Operation == api.DispatchList {
		return json.RawMessage(`[]`), nil
	}
	return r.threadToolRepository.CallProject(ctx, owner, request)
}

func TestRunnerDispatchRegistrationMemoryReplayAndPlan(t *testing.T) {
	f, repo, q := newDispatchFixture(t)
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = registrationProjectRepository{f.repo}
	scope := workspaceagent.RunnerScope(f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	authority, err := repo.ClaimRunnerDispatchAuthority(t.Context(), scope)
	if err != nil || authority == nil {
		t.Fatalf("authority: %+v %v", authority, err)
	}
	input, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.app.PrepareRunnerDispatchRegistration(t.Context(), f.principal, *authority, f.turn.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	first.Operation.AcceptanceCriteria[0] = "tampered"
	replay, err := f.app.PrepareRunnerDispatchRegistration(t.Context(), f.principal, *authority, f.turn.ID, input)
	if err != nil || replay.Operation.AcceptanceCriteria[0] != q.AcceptanceCriteria[0] {
		t.Fatalf("snapshot mutated: %+v %v", replay, err)
	}
	valid, err := f.app.RunnerDispatchRegistrationValid(t.Context(), f.principal, replay)
	if err != nil || !valid {
		t.Fatalf("valid receipt: %v", err)
	}
	replay.SourceMessageID = "foreign"
	valid, err = f.app.RunnerDispatchRegistrationValid(t.Context(), f.principal, replay)
	if err != nil || valid {
		t.Fatalf("foreign source accepted: %v", err)
	}
	q.Objective = "changed"
	changed, _ := json.Marshal(q)
	if _, err = f.app.PrepareRunnerDispatchRegistration(t.Context(), f.principal, *authority, f.turn.ID, changed); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed input accepted: %v", err)
	}
	assertRunnerPlanDoesNotCreateRegistration(t, f, repo, *authority, q)
}

func assertRunnerPlanDoesNotCreateRegistration(t *testing.T, f *threadToolFixture, repo *chattest.MemoryProjectDispatchRepository, authority api.ProjectDispatchAuthority, q workspaceagent.ProjectThreadDispatchRequest) {
	t.Helper()
	f.repo.Mu.Lock()
	turn := f.repo.Turns[f.turn.ID]
	turn.WorkMode = workspaceagent.WorkModePlan
	f.repo.Turns[f.turn.ID] = turn
	f.repo.Mu.Unlock()
	q.WorkItemID = "planned-work"
	input, _ := json.Marshal(q)
	plan, err := f.app.PrepareRunnerDispatchRegistration(t.Context(), f.principal, authority, f.turn.ID, input)
	if err != nil || plan.Operation.Phase != "planned" {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	if _, err = repo.RunnerDispatchRegistration(t.Context(), authority, plan.Operation.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("plan persisted: %v", err)
	}
}
