package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func dependencyRecord(work string) workspaceagent.DispatchRecordForTest {
	r := dispatchTestRecord("dispatch-" + work)
	r.Operation.WorkItemID = work
	r.Operation.ThreadID = "thread-" + work
	r.Operation.RequestSHA256 = work
	r.InputSHA256 = work
	return r
}

func TestProjectDispatchDependencyNormalizationAndGraph(t *testing.T) {
	dep := api.WorkItemDependency{WorkItemID: "up", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}
	input := dependencyRecord("down").Operation.ProjectThreadDispatchRequest
	input.Dependencies = []api.WorkItemDependency{dep, dep}
	input.Priority = 100
	normalized, err := workspaceagent.NormalizeDispatch(input)
	if err != nil || len(normalized.Dependencies) != 1 {
		t.Fatalf("normalize=%+v err=%v", normalized.Dependencies, err)
	}
	input.Priority = 101
	if _, err = workspaceagent.NormalizeDispatch(input); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("priority accepted: %v", err)
	}
	input.Priority = 0
	input.Dependencies[1].Condition = "delivery_accepted"
	if _, err = workspaceagent.NormalizeDispatch(input); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("conflicting duplicate accepted: %v", err)
	}
	input.Dependencies = []api.WorkItemDependency{{WorkItemID: "down", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}}
	if _, err = workspaceagent.NormalizeDispatch(input); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("self dependency accepted: %v", err)
	}

	r := chattest.NewMemoryProjectDispatchRepository()
	a := dependencyRecord("up")
	if _, err = r.CreateDispatch(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	b := dependencyRecord("down")
	b.Operation.Dependencies = []api.WorkItemDependency{dep}
	if _, err = r.CreateDispatch(t.Context(), b); err != nil {
		t.Fatalf("valid edge rejected: %v", err)
	}
	cross := dependencyRecord("cross")
	cross.Operation.ParentConversationID = "other-parent"
	cross.Operation.Dependencies = []api.WorkItemDependency{dep}
	if _, err = r.CreateDispatch(t.Context(), cross); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("cross-parent accepted: %v", err)
	}
	wrong := dependencyRecord("wrong")
	wrong.Operation.Dependencies = []api.WorkItemDependency{{WorkItemID: "up", OperationRevision: 9, RequirementsRevision: 1, Condition: "execution_succeeded"}}
	if _, err = r.CreateDispatch(t.Context(), wrong); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("wrong operation version accepted: %v", err)
	}
	a.Operation.Phase = "settled"
	settled, err := r.SaveDispatch(t.Context(), a, a.Operation.Revision, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	a2 := dependencyRecord("up")
	a2.Operation.ID = "dispatch-up-2"
	a2.Operation.OperationRevision = 2
	a2.Operation.ExpectedRevision = settled.Operation.Revision
	a2.Operation.Dependencies = []api.WorkItemDependency{{WorkItemID: "down", OperationRevision: 1, RequirementsRevision: 1, Condition: "delivery_accepted"}}
	if _, err = r.CreateDispatch(t.Context(), a2); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("cycle accepted: %v", err)
	}
}

func TestProjectDispatchConcurrentOppositeEdgesCannotFormCycle(t *testing.T) {
	testProjectDispatchOppositeEdges(t, chattest.NewMemoryProjectDispatchRepository())
}

func TestProjectDispatchPostgresOppositeEdgesCannotFormCycle(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "dependency-cycle")
	testProjectDispatchOppositeEdges(t, r)
}

func testProjectDispatchOppositeEdges(t *testing.T, r workspaceagent.ProjectDispatchRepository) {
	t.Helper()
	a, b := dependencyRecord("a"), dependencyRecord("b")
	for _, record := range []workspaceagent.DispatchRecordForTest{a, b} {
		if _, err := r.CreateDispatch(t.Context(), record); err != nil {
			t.Fatal(err)
		}
		value := record
		value.Operation.Phase = "settled"
		if _, err := r.SaveDispatch(t.Context(), value, value.Operation.Revision, 0, true); err != nil {
			t.Fatal(err)
		}
	}
	a.Operation.ID, a.Operation.OperationRevision, a.Operation.ExpectedRevision = "a2", 2, 2
	b.Operation.ID, b.Operation.OperationRevision, b.Operation.ExpectedRevision = "b2", 2, 2
	a.Operation.Dependencies = []api.WorkItemDependency{{WorkItemID: "b", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}}
	b.Operation.Dependencies = []api.WorkItemDependency{{WorkItemID: "a", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, record := range []workspaceagent.DispatchRecordForTest{a, b} {
		wg.Go(func() { _, err := r.CreateDispatch(t.Context(), record); results <- err })
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, workspaceagent.ErrConflict) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("two opposite edges success=%d", success)
	}
}

func TestProjectDispatchFairClaimUsesProjectTurnAndAge(t *testing.T) {
	testProjectDispatchFairClaim(t, chattest.NewMemoryProjectDispatchRepository())
}

func TestProjectDispatchPostgresFairClaimUsesProjectTurnAndAge(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "dispatch-fair")
	testProjectDispatchFairClaim(t, r)
}

func testProjectDispatchFairClaim(t *testing.T, r workspaceagent.ProjectDispatchRepository) {
	t.Helper()
	now := time.Now().UTC()
	for _, record := range []workspaceagent.DispatchRecordForTest{dependencyRecord("a"), dependencyRecord("b"), dependencyRecord("c")} {
		record.Operation.CreatedAt = now.Add(-time.Minute)
		record.AvailableAt = now.Add(-time.Minute)
		switch record.Operation.WorkItemID {
		case "a":
			record.Operation.ProjectID, record.Operation.Priority = "one", 100
		case "b":
			record.Operation.ProjectID, record.Operation.Priority = "one", 90
		case "c":
			record.Operation.ProjectID, record.Operation.Priority = "two", 0
		}
		if _, err := r.CreateDispatch(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.ClaimDispatch(t.Context(), now, time.Minute)
	if err != nil || first.Operation.WorkItemID != "a" {
		t.Fatalf("first=%s err=%v", first.Operation.WorkItemID, err)
	}
	second, err := r.ClaimDispatch(t.Context(), now.Add(time.Second), time.Minute)
	if err != nil || second.Operation.WorkItemID != "c" {
		t.Fatalf("cross-project turn=%s err=%v", second.Operation.WorkItemID, err)
	}
	third, err := r.ClaimDispatch(t.Context(), now.Add(2*time.Second), time.Minute)
	if err != nil || third.Operation.WorkItemID != "b" {
		t.Fatalf("remaining=%s err=%v", third.Operation.WorkItemID, err)
	}
}

func TestProjectDispatchOldLowPriorityDoesNotStarve(t *testing.T) {
	r := chattest.NewMemoryProjectDispatchRepository()
	now := time.Now().UTC()
	old := dependencyRecord("old")
	old.AvailableAt = now.Add(-101 * time.Second)
	newer := dependencyRecord("new")
	newer.Operation.Priority = 100
	newer.AvailableAt = now.Add(-time.Second)
	for _, record := range []workspaceagent.DispatchRecordForTest{old, newer} {
		if _, err := r.CreateDispatch(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	claimed, err := r.ClaimDispatch(t.Context(), now, time.Minute)
	if err != nil || claimed.Operation.WorkItemID != "old" {
		t.Fatalf("aged low priority=%s err=%v", claimed.Operation.WorkItemID, err)
	}
}

func TestProjectDispatchDependencySnapshotStaleAndAccepted(t *testing.T) {
	up := dependencyRecord("up")
	up.Operation.Phase, up.Operation.TurnID = "settled", "turn-up"
	down := dependencyRecord("down")
	dep := api.WorkItemDependency{WorkItemID: "up", OperationRevision: 1, RequirementsRevision: 1, Condition: "delivery_accepted"}
	thread := api.Thread{ID: up.Operation.ThreadID, WorkspaceID: "ws", ProjectID: "project", ParentConversationID: "main", WorkItemID: "up", OperationRevision: 1, RequirementsRevision: 1, ExecutionGeneration: 1, ReviewStatus: api.ThreadReviewAccepted, Overview: &api.ThreadOverview{ReviewState: "accepted", ExecutionGeneration: 1, LatestDelivery: &api.DeliveryRevision{ID: "delivery-up", WorkItemID: "up", RequirementsRevision: 1, ExecutionGeneration: 1}}}
	state := workspaceagent.ProjectWorkDependencyFromSnapshot(down.Operation, dep, map[string]workspaceagent.DispatchRecordForTest{"up": up}, map[string]api.Thread{thread.ID: thread})
	if state.State != "satisfied" || state.DeliveryID != "delivery-up" {
		t.Fatalf("accepted dependency=%+v", state)
	}
	thread.OperationRevision = 0
	state = workspaceagent.ProjectWorkDependencyFromSnapshot(down.Operation, dep, map[string]workspaceagent.DispatchRecordForTest{"up": up}, map[string]api.Thread{thread.ID: thread})
	if state.State != "waiting" {
		t.Fatalf("unbound operation=%+v", state)
	}
	thread.OperationRevision = 1
	thread.RequirementsRevision = 2
	state = workspaceagent.ProjectWorkDependencyFromSnapshot(down.Operation, dep, map[string]workspaceagent.DispatchRecordForTest{"up": up}, map[string]api.Thread{thread.ID: thread})
	if state.State != "stale" {
		t.Fatalf("changed requirements=%+v", state)
	}
	up.Operation.OperationRevision = 2
	state = workspaceagent.ProjectWorkDependencyFromSnapshot(down.Operation, dep, map[string]workspaceagent.DispatchRecordForTest{"up": up}, map[string]api.Thread{thread.ID: thread})
	if state.State != "stale" {
		t.Fatalf("changed operation=%+v", state)
	}
}

func TestProjectDispatchCapacityUsesRunnerSnapshot(t *testing.T) {
	f := newThreadToolFixture(t)
	o := workspaceagent.ProjectThreadDispatchOperation{ProjectThreadDispatchRequest: workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: f.repo.project.MainConversationID}}
	snapshot := api.ProjectThreadSnapshot{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ParentConversationID: o.ParentConversationID, Capacity: api.ProjectCapacity{Known: true, Limit: 1, Live: 1, Available: 0}}
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(snapshot)
	available, err := f.app.DispatchCapacityAvailableForTest(t.Context(), f.principal, o)
	if err != nil || available {
		t.Fatalf("full capacity available=%v err=%v", available, err)
	}
	snapshot.Capacity.Known = false
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(snapshot)
	available, err = f.app.DispatchCapacityAvailableForTest(t.Context(), f.principal, o)
	if err != nil || !available {
		t.Fatalf("unknown capacity treated as full=%v err=%v", available, err)
	}
	snapshot.ParentConversationID = "foreign-parent"
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(snapshot)
	if _, err = f.app.DispatchCapacityAvailableForTest(t.Context(), f.principal, o); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("foreign snapshot accepted=%v", err)
	}
}

func TestProjectWorkItemsFromSnapshotKeepsScopeAndCurrentVersion(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := api.ProjectThreadSnapshot{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, Threads: []api.Thread{f.repo.thread}}
	items, err := f.app.ListProjectWorkItemsFromSnapshot(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID, snapshot)
	if err != nil || len(items) != 1 || items[0].OperationID != first.ID || items[0].RequirementsRevision != 0 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	snapshot.ParentConversationID = "foreign"
	if _, err = f.app.ListProjectWorkItemsFromSnapshot(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID, snapshot); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign snapshot accepted: %v", err)
	}
	if _, err = f.app.ListProjectWorkItemsFromSnapshot(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, "foreign", snapshot); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign parent accepted: %v", err)
	}
}
