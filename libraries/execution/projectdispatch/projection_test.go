package projectdispatch

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func dependencyFixture() (api.ProjectDispatchOperation, api.WorkItemDependency, map[string]api.ProjectDispatchRecord, map[string]api.Thread) {
	up := api.ProjectDispatchOperation{OrganizationID: "org", UserID: "user", ID: "up-operation", ThreadID: "up-thread", TurnID: "up-turn", Phase: "settled", ProjectDispatchRequest: api.ProjectDispatchRequest{WorkItemID: "up", OperationRevision: 1, Title: "upstream"}}
	down := up
	down.WorkItemID = "down"
	dep := api.WorkItemDependency{WorkItemID: "up", OperationRevision: 1, RequirementsRevision: 2, Condition: "execution_succeeded"}
	thread := api.Thread{ID: "up-thread", WorkItemID: "up", OperationRevision: 1, RequirementsRevision: 2, ExecutionGeneration: 3, Overview: &api.ThreadOverview{ExecutionState: "succeeded", ExecutionGeneration: 3}}
	return down, dep, map[string]api.ProjectDispatchRecord{"up": {Operation: up}}, map[string]api.Thread{"up-thread": thread}
}

func TestDependencyProjectionRequiresMatchingVersionsAndEvidence(t *testing.T) {
	down, dep, records, threads := dependencyFixture()
	if state := DependencyState(down, dep, records, threads); state.State != "satisfied" {
		t.Fatalf("current evidence: %+v", state)
	}
	for _, value := range []struct {
		name   string
		mutate func(map[string]api.ProjectDispatchRecord, map[string]api.Thread)
		state  string
	}{
		{"missing", func(r map[string]api.ProjectDispatchRecord, _ map[string]api.Thread) { delete(r, "up") }, "stale"},
		{"other-owner", func(r map[string]api.ProjectDispatchRecord, _ map[string]api.Thread) {
			v := r["up"]
			v.Operation.UserID = "other"
			r["up"] = v
		}, "stale"},
		{"superseded", func(r map[string]api.ProjectDispatchRecord, _ map[string]api.Thread) {
			v := r["up"]
			v.Operation.OperationRevision = 2
			r["up"] = v
		}, "stale"},
		{"not-started", func(_ map[string]api.ProjectDispatchRecord, th map[string]api.Thread) { delete(th, "up-thread") }, "waiting"},
		{"not-bound", func(_ map[string]api.ProjectDispatchRecord, th map[string]api.Thread) {
			v := th["up-thread"]
			v.OperationRevision = 0
			th[v.ID] = v
		}, "waiting"},
		{"new-requirements", func(_ map[string]api.ProjectDispatchRecord, th map[string]api.Thread) {
			v := th["up-thread"]
			v.RequirementsRevision = 4
			th[v.ID] = v
		}, "stale"},
		{"new-generation", func(_ map[string]api.ProjectDispatchRecord, th map[string]api.Thread) {
			v := th["up-thread"]
			v.ExecutionGeneration = 4
			th[v.ID] = v
		}, "waiting"},
	} {
		t.Run(value.name, func(t *testing.T) {
			down, dep, r, th := dependencyFixture()
			value.mutate(r, th)
			if state := DependencyState(down, dep, r, th); state.State != value.state {
				t.Fatalf("state=%+v", state)
			}
		})
	}
	dep.Condition = "delivery_accepted"
	if state := DependencyState(down, dep, records, threads); state.State == "satisfied" {
		t.Fatal("execution success became delivery acceptance")
	}
	thread := threads["up-thread"]
	thread.ReviewStatus = api.ThreadReviewAccepted
	thread.Overview.ReviewState = "accepted"
	thread.Overview.LatestDelivery = &api.DeliveryRevision{ID: "delivery", WorkItemID: "up", RequirementsRevision: 2, ExecutionGeneration: 3}
	threads[thread.ID] = thread
	if state := DependencyState(down, dep, records, threads); state.State != "satisfied" || state.DeliveryID != "delivery" {
		t.Fatalf("accepted evidence=%+v", state)
	}
}

func TestWorkItemsUseLatestOperationAndReturnStableOrdering(t *testing.T) {
	_, dep, current, threads := dependencyFixture()
	up := current["up"]
	down := up
	down.Operation.WorkItemID = "down"
	down.Operation.ID = "down-operation"
	down.Operation.Dependencies = []api.WorkItemDependency{dep}
	down.Operation.OperationRevision = 2
	older := down
	older.Operation.OperationRevision = 1
	older.Operation.Title = "old"
	items := WorkItems([]api.ProjectDispatchRecord{up, down, older}, threads)
	if len(items) != 2 || items[0].ID != "down" || items[0].OperationRevision != 2 || len(items[0].Dependencies) != 1 || items[0].Dependencies[0].State != "satisfied" || items[1].RequirementsRevision != 2 {
		t.Fatalf("items=%+v", items)
	}
	if !Terminal("settled") || Terminal("admission_unknown") || Runnable("awaiting_approval") || !Runnable("blocked") {
		t.Fatal("unknown side effect became terminal")
	}
}
