package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRunnerDispatchScopeOwnershipCannotBeRewrittenThroughReadSnapshots(t *testing.T) {
	repo := chattest.NewMemoryProjectDispatchRepository()
	scope := native.ProjectDispatchAuthority{OrganizationID: "org", UserID: "user", WorkspaceID: "workspace", ProjectID: "project", ParentConversationID: "main"}
	first, err := repo.ClaimRunnerDispatchAuthority(t.Context(), scope)
	if err != nil || first == nil {
		t.Fatalf("claim: %+v %v", first, err)
	}
	want := *first
	first.UserID = "foreign"
	repeated, err := repo.ClaimRunnerDispatchAuthority(t.Context(), scope)
	if err != nil || repeated == nil || *repeated != want {
		t.Fatalf("claim caller changed persistent owner: %+v %v", repeated, err)
	}
	repeated.ProjectID = "foreign"
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Dispatches: repo})
	all, err := app.RunnerDispatchAuthorities(t.Context())
	if err != nil || len(all) != 1 || all[0] != want {
		t.Fatalf("authority snapshot: %+v %v", all, err)
	}
	all[0].Epoch++
	stored, err := repo.RunnerDispatchAuthority(t.Context(), scope)
	if err != nil || stored == nil || *stored != want {
		t.Fatalf("list caller changed persistent authority: %+v %v", stored, err)
	}
	legacy := scope
	legacy.ParentConversationID = "old-main"
	op := workspaceagent.RunnerAuthorityOperation(legacy)
	op.WorkItemID, op.ID = "old-work", "old-operation"
	repo.Records[op.ID] = workspaceagent.DispatchRecordForTest{Operation: op}
	for range 2 {
		if owner, err := repo.ClaimRunnerDispatchAuthority(t.Context(), legacy); err != nil || owner != nil {
			t.Fatalf("repeated claim migrated legacy history: %+v %v", owner, err)
		}
	}
	all, err = app.RunnerDispatchAuthorities(t.Context())
	if err != nil || len(all) != 1 || all[0] != want {
		t.Fatalf("legacy scope leaked into Runner scheduling: %+v %v", all, err)
	}
}

func TestRunnerDispatchDecisionIdentityCannotBeReusedAcrossWork(t *testing.T) {
	f, repo, record := newDispatchRouteFixture(t)
	o := record.Operation
	q := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ParentConversationID: o.ParentConversationID, WorkItemID: o.WorkItemID, OperationRevision: o.OperationRevision, ExpectedRevision: o.Revision, RequestSHA256: o.RequestSHA256, Decision: "approve", RequestID: "same-user-command"}
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = dispatchRouteRepository{threadToolRepository: f.repo, call: func(request api.Request) (json.RawMessage, error) {
		if request.Operation == api.DispatchGet {
			return workspaceagent.DispatchPayloadForTest(record), nil
		}
		return nil, workspaceagent.ErrAgentServerUnavailable
	}}
	if _, err := f.app.DecideProjectThreadDispatch(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("expected unknown response: %v", err)
	}
	q.WorkItemID = "different-work"
	if _, err := f.app.DecideProjectThreadDispatch(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("command identity reused for another work: %v", err)
	}
	if allowed, err := repo.RunnerDispatchApproved(t.Context(), record.Authority, o); err != nil || allowed {
		t.Fatalf("reused command granted execution: %v %v", allowed, err)
	}
}
