package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 使用受控 Runner 响应模拟同一快照与实时准入；Turn 查询仍经过 Service 的仓储端口。
type dependencyEvidenceRepository struct {
	*threadToolRepository
	execution api.TurnExecution
	failure   error
	calls     int
}

func (r *dependencyEvidenceRepository) GetThreadTurnExecution(_ context.Context, user, workspace, conversation, turn string) (api.TurnExecution, error) {
	r.calls++
	if r.failure != nil {
		return api.TurnExecution{}, r.failure
	}
	if user != r.project.UserID || workspace != r.project.WorkspaceID || conversation != r.thread.ID || turn != r.execution.TurnID {
		return api.TurnExecution{}, workspaceagent.ErrForbidden
	}
	return r.execution, nil
}

type dependencyEvidenceFixture struct {
	*threadToolFixture
	dispatches *chattest.MemoryProjectDispatchRepository
	runner     *dependencyEvidenceRepository
	up, down   workspaceagent.DispatchRecordForTest
	dep        api.WorkItemDependency
}

func newDependencyEvidenceFixture(t *testing.T, condition string) *dependencyEvidenceFixture {
	t.Helper()
	f, dispatches, _ := newDispatchFixture(t)
	runner := &dependencyEvidenceRepository{threadToolRepository: f.repo}
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = runner
	up := dependencyRecord("upstream")
	down := dependencyRecord("downstream")
	for _, record := range []*workspaceagent.DispatchRecordForTest{&up, &down} {
		record.Operation.OrganizationID = workspaceagent.DispatchOrganization(f.principal, f.repo.project.WorkspaceID)
		record.Operation.UserID = f.principal.SubjectID
		record.Operation.WorkspaceID = f.repo.project.WorkspaceID
		record.Operation.ProjectID = f.repo.project.ID
		record.Operation.ParentConversationID = f.repo.project.MainConversationID
	}
	up.Operation.ThreadID, up.Operation.TurnID, up.Operation.Phase = f.repo.thread.ID, "turn-upstream", "settled"
	dep := api.WorkItemDependency{WorkItemID: up.Operation.WorkItemID, OperationRevision: 1, RequirementsRevision: 1, Condition: condition}
	down.Operation.ThreadID, down.Operation.TurnID = "", ""
	down.Operation.Dependencies = []api.WorkItemDependency{dep}
	for _, record := range []workspaceagent.DispatchRecordForTest{up, down} {
		if _, err := dispatches.CreateDispatch(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	f.repo.thread.WorkItemID, f.repo.thread.OperationRevision = up.Operation.WorkItemID, 1
	f.repo.thread.RequirementsRevision, f.repo.thread.ExecutionGeneration = 1, 1
	runner.execution = api.TurnExecution{TurnID: up.Operation.TurnID, WorkItemID: up.Operation.WorkItemID, RequirementsRevision: 1, ExecutionGeneration: 1, Status: string(workspaceagent.TurnSucceeded)}
	return &dependencyEvidenceFixture{threadToolFixture: f, dispatches: dispatches, runner: runner, up: up, down: down, dep: dep}
}

func (f *dependencyEvidenceFixture) items(t *testing.T) []api.ProjectWorkItem {
	t.Helper()
	snapshot := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID,
		ParentConversationID: f.repo.project.MainConversationID, ObservedAt: time.Now().UTC(), Threads: []api.Thread{f.repo.thread}}
	value, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.response["project.thread.snapshot"] = value
	items, err := f.app.ListProjectWorkItems(t.Context(), f.principal, snapshot.WorkspaceID, snapshot.ProjectID, snapshot.ParentConversationID)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func (f *dependencyEvidenceFixture) dependency(t *testing.T) api.WorkItemDependencyState {
	t.Helper()
	for _, item := range f.items(t) {
		if item.ID == f.down.Operation.WorkItemID && len(item.Dependencies) == 1 {
			return item.Dependencies[0]
		}
	}
	t.Fatal("downstream dependency missing from current Runner snapshot projection")
	return api.WorkItemDependencyState{}
}

func (f *dependencyEvidenceFixture) readiness(t *testing.T) (bool, workspaceagent.DispatchRecordForTest, error) {
	t.Helper()
	record := f.down
	ready, err := f.app.DispatchDependenciesReadyForTest(t.Context(), f.principal, &record)
	return ready, record, err
}

func (f *dependencyEvidenceFixture) assertNoDownstreamTurn(t *testing.T) {
	t.Helper()
	f.repo.Mu.Lock()
	defer f.repo.Mu.Unlock()
	for _, turn := range f.repo.Turns {
		if turn.ConversationID != f.repo.project.MainConversationID {
			t.Fatalf("dependency check created child Turn: %+v", turn)
		}
	}
	for _, request := range f.repo.requests {
		if request.Operation == "project.thread.create" {
			t.Fatalf("dependency check created child Thread: %+v", request)
		}
	}
}

func TestDispatchDependencyExecutionEvidenceControlsProjectionAndAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, status, projected, expected string
		ready                             bool
	}{
		{"succeeded", string(workspaceagent.TurnSucceeded), "satisfied", "", true},
		{"failed", string(workspaceagent.TurnFailed), "waiting", "dependency_waiting", false},
		{"canceled", string(workspaceagent.TurnCanceled), "waiting", "dependency_waiting", false},
		{"running", string(workspaceagent.TurnRunning), "waiting", "dependency_waiting", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDependencyEvidenceFixture(t, "execution_succeeded")
			f.runner.execution.Status = tc.status
			f.repo.thread.Overview = &api.ThreadOverview{ExecutionState: tc.status, ExecutionGeneration: 1}
			projection := f.dependency(t)
			ready, record, err := f.readiness(t)
			if err != nil || ready != tc.ready || projection.State != tc.projected || record.Operation.FailureCode != tc.expected || f.runner.calls != 1 {
				t.Fatalf("projection=%+v ready=%t record=%+v calls=%d err=%v", projection, ready, record.Operation, f.runner.calls, err)
			}
			f.assertNoDownstreamTurn(t)
		})
	}
	t.Run("snapshot-succeeded-but-live-failed", func(t *testing.T) {
		f := newDependencyEvidenceFixture(t, "execution_succeeded")
		f.repo.thread.Overview = &api.ThreadOverview{ExecutionState: "succeeded", ExecutionGeneration: 1}
		f.runner.execution.Status = string(workspaceagent.TurnFailed)
		if projection := f.dependency(t); projection.State != "satisfied" {
			t.Fatalf("snapshot projection=%+v", projection)
		}
		ready, record, err := f.readiness(t)
		if err != nil || ready || record.Operation.FailureCode != "dependency_waiting" {
			t.Fatalf("live failed execution admitted=%t record=%+v err=%v", ready, record.Operation, err)
		}
		f.assertNoDownstreamTurn(t)
	})
}

func TestDispatchDependencyDeliveryRequiresLatestAcceptedCurrentGeneration(t *testing.T) {
	for _, tc := range []struct {
		name, review             string
		generation, requirements uint64
		ready                    bool
	}{
		{"accepted-current", "accepted", 2, 1, true},
		{"pending-review", "pending", 2, 1, false},
		{"accepted-old-generation", "accepted", 1, 1, false},
		{"accepted-old-requirements", "accepted", 2, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDependencyEvidenceFixture(t, "delivery_accepted")
			f.repo.thread.ExecutionGeneration = 2
			f.repo.thread.ReviewStatus = api.ThreadReviewStatus(tc.review)
			f.repo.thread.Overview = &api.ThreadOverview{ReviewState: tc.review, LatestDelivery: &api.DeliveryRevision{
				ID: "latest", WorkItemID: f.up.Operation.WorkItemID, RequirementsRevision: tc.requirements, ExecutionGeneration: tc.generation}}
			projection := f.dependency(t)
			ready, record, err := f.readiness(t)
			if err != nil || ready != tc.ready || (projection.State == "satisfied") != tc.ready || f.runner.calls != 0 {
				t.Fatalf("projection=%+v ready=%t record=%+v calls=%d err=%v", projection, ready, record.Operation, f.runner.calls, err)
			}
			if tc.ready && projection.DeliveryID != "latest" || !tc.ready && record.Operation.FailureCode != "dependency_waiting" {
				t.Fatalf("delivery binding=%+v record=%+v", projection, record.Operation)
			}
			f.assertNoDownstreamTurn(t)
		})
	}
}

func TestDispatchDependencyStaleUnboundAndCrossScopeEvidence(t *testing.T) {
	t.Run("no-upstream-turn", func(t *testing.T) {
		f := newDependencyEvidenceFixture(t, "execution_succeeded")
		f.dispatches.Mu.Lock()
		upstream := f.dispatches.Records[f.up.Operation.ID]
		upstream.Operation.TurnID = ""
		f.dispatches.Records[f.up.Operation.ID] = upstream
		f.dispatches.Mu.Unlock()
		if state := f.dependency(t); state.State != "waiting" {
			t.Fatalf("unaccepted upstream projection=%+v", state)
		}
		ready, record, err := f.readiness(t)
		if err != nil || ready || record.Operation.FailureCode != "dependency_waiting" || f.runner.calls != 0 {
			t.Fatalf("unaccepted upstream readiness=%t record=%+v err=%v", ready, record.Operation, err)
		}
		f.assertNoDownstreamTurn(t)
	})
	t.Run("unbound", func(t *testing.T) {
		f := newDependencyEvidenceFixture(t, "execution_succeeded")
		f.repo.thread.OperationRevision, f.repo.thread.RequirementsRevision = 0, 0
		if state := f.dependency(t); state.State != "waiting" {
			t.Fatalf("unbound projection=%+v", state)
		}
		ready, record, err := f.readiness(t)
		if err != nil || ready || record.Operation.FailureCode != "dependency_waiting" || f.runner.calls != 0 {
			t.Fatalf("unbound readiness=%t record=%+v err=%v", ready, record.Operation, err)
		}
		f.assertNoDownstreamTurn(t)
	})
	t.Run("changed-requirements", func(t *testing.T) {
		f := newDependencyEvidenceFixture(t, "execution_succeeded")
		f.repo.thread.RequirementsRevision = 2
		if state := f.dependency(t); state.State != "stale" {
			t.Fatalf("stale projection=%+v", state)
		}
		ready, record, err := f.readiness(t)
		if err != nil || ready || record.Operation.FailureCode != "dependency_stale" || f.runner.calls != 0 {
			t.Fatalf("stale readiness=%t record=%+v err=%v", ready, record.Operation, err)
		}
		f.assertNoDownstreamTurn(t)
	})
	t.Run("changed-operation", func(t *testing.T) {
		f := newDependencyEvidenceFixture(t, "execution_succeeded")
		latest := f.up
		latest.Operation.ID, latest.Operation.OperationRevision, latest.Operation.ExpectedRevision = "dispatch-upstream-2", 2, f.up.Operation.Revision
		if _, err := f.dispatches.CreateDispatch(t.Context(), latest); err != nil {
			t.Fatal(err)
		}
		if state := f.dependency(t); state.State != "stale" {
			t.Fatalf("old operation projection=%+v", state)
		}
		ready, record, err := f.readiness(t)
		if err != nil || ready || record.Operation.FailureCode != "dependency_stale" {
			t.Fatalf("old operation readiness=%t record=%+v err=%v", ready, record.Operation, err)
		}
		f.assertNoDownstreamTurn(t)
	})
	t.Run("foreign-runner-thread", func(t *testing.T) {
		f := newDependencyEvidenceFixture(t, "execution_succeeded")
		foreign := f.repo.thread
		foreign.ParentConversationID = "another-main"
		snapshot := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID,
			ParentConversationID: f.repo.project.MainConversationID, Threads: []api.Thread{foreign}}
		if _, err := f.app.ListProjectWorkItemsFromSnapshot(t.Context(), f.principal, snapshot.WorkspaceID, snapshot.ProjectID, snapshot.ParentConversationID, snapshot); !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatalf("foreign Runner Thread accepted: %v", err)
		}
		f.repo.thread = foreign
		ready, _, err := f.readiness(t)
		if ready || !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatalf("foreign live Runner Thread admitted=%t err=%v", ready, err)
		}
		f.assertNoDownstreamTurn(t)
	})
}

func TestDispatchDependencyMalformedAndUnavailableRunnerEvidenceNeverAdmits(t *testing.T) {
	f := newDependencyEvidenceFixture(t, "execution_succeeded")
	f.repo.thread.Overview = &api.ThreadOverview{ExecutionState: "succeeded", ExecutionGeneration: 1}
	f.repo.response["project.thread.snapshot"] = json.RawMessage(`{`)
	if _, err := f.app.ListProjectWorkItems(t.Context(), f.principal, f.repo.project.WorkspaceID, f.repo.project.ID, f.repo.project.MainConversationID); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("malformed Runner snapshot accepted: %v", err)
	}
	f.repo.failure = workspaceagent.ErrAgentServerUnavailable
	if _, err := f.app.ListProjectWorkItems(t.Context(), f.principal, f.repo.project.WorkspaceID, f.repo.project.ID, f.repo.project.MainConversationID); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("unavailable Runner snapshot accepted: %v", err)
	}
	f.repo.failure = nil
	f.repo.response["project.thread.get"] = json.RawMessage(`{`)
	ready, _, err := f.readiness(t)
	if ready || !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("malformed Runner Thread admitted=%t err=%v", ready, err)
	}
	delete(f.repo.response, "project.thread.get")
	f.runner.failure = workspaceagent.ErrAgentServerUnavailable
	ready, _, err = f.readiness(t)
	if ready || !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("unavailable execution proof admitted=%t err=%v", ready, err)
	}
	f.assertNoDownstreamTurn(t)
}
