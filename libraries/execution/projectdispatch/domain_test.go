package projectdispatch

import (
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func dispatchRequestFixture() api.ProjectDispatchRequest {
	return api.ProjectDispatchRequest{WorkspaceID: "workspace", ProjectID: "project", ParentConversationID: "main", WorkItemID: "issue/123", OperationRevision: 1, Objective: "核验变更", AcceptanceCriteria: []string{"有证据"}}
}

func TestNormalizeKeepsBusinessIdentityAndRejectsInvalidInput(t *testing.T) {
	q := dispatchRequestFixture()
	q.Objective = "  " + strings.Repeat("文", 180) + "  "
	q.Repositories = []string{"repositories/b", "a"}
	q.AcceptanceCriteria = []string{" 核验 "}
	result, err := Normalize(q)
	if err != nil || len([]rune(result.Title)) != 160 || result.Objective != strings.Repeat("文", 180) || result.Repositories[0] != "a" || result.AcceptanceCriteria[0] != "核验" || !ValidWorkItemID(result.WorkItemID) {
		t.Fatalf("normalization: %+v %v", result, err)
	}
	for _, change := range []func(*api.ProjectDispatchRequest){
		func(v *api.ProjectDispatchRequest) { v.WorkItemID = " leading" },
		func(v *api.ProjectDispatchRequest) { v.Priority = 101 },
		func(v *api.ProjectDispatchRequest) { v.Repositories = []string{"repo", "repo/nested"} },
		func(v *api.ProjectDispatchRequest) { v.AcceptanceCriteria = []string{" "} },
		func(v *api.ProjectDispatchRequest) {
			v.Dependencies = []api.WorkItemDependency{{WorkItemID: v.WorkItemID, OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}}
		},
		func(v *api.ProjectDispatchRequest) { v.RuntimeID = "unknown" },
		func(v *api.ProjectDispatchRequest) { v.ModelRef = &api.ThreadModelRef{GatewayID: "gw", Model: ""} },
		func(v *api.ProjectDispatchRequest) { v.ModelRef = &api.ThreadModelRef{GatewayID: "", Model: "m"} },
	} {
		bad := dispatchRequestFixture()
		change(&bad)
		if _, err = Normalize(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid request=%+v err=%v", bad, err)
		}
	}
}

func TestNormalizeClearsEmptyModelRefToMatchOmitted(t *testing.T) {
	omitted, err := Normalize(dispatchRequestFixture())
	if err != nil {
		t.Fatal(err)
	}
	empty := dispatchRequestFixture()
	empty.ModelRef = &api.ThreadModelRef{GatewayID: " ", Model: ""}
	normalized, err := Normalize(empty)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.ModelRef != nil || InputDigest(normalized) != InputDigest(omitted) {
		t.Fatalf("empty modelRef altered dispatch normalization: %+v vs %+v", normalized, omitted)
	}
}

func TestDispatchIdentityAndInputDigestPreserveRetries(t *testing.T) {
	q := dispatchRequestFixture()
	scope := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "user", WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, Epoch: 1}
	id, thread, digest := ID(scope, q), ThreadID(scope, q.WorkItemID), InputDigest(q)
	q.RequestID, q.SourceTurnID, q.ExpectedRevision = "retry", "another-turn", 99
	if ID(scope, q) != id || InputDigest(q) != digest || ThreadID(scope, q.WorkItemID) != thread {
		t.Fatal("transport retry changed business identity")
	}
	q.Repositories = []string{}
	if InputDigest(q) == digest {
		t.Fatal("explicit empty repositories lost against inheritance")
	}
	q.OperationRevision++
	if ID(scope, q) == id || ThreadID(scope, q.WorkItemID) != thread {
		t.Fatal("revision must change operation, not Thread")
	}
	scope.ParentConversationID = "other-main"
	if ThreadID(scope, q.WorkItemID) == thread {
		t.Fatal("different main shared a Thread")
	}
}

func TestDispatchGraphRejectsCyclesAndStaleVersions(t *testing.T) {
	a := api.ProjectDispatchOperation{ProjectDispatchRequest: dispatchRequestFixture(), ThreadID: "thread", Revision: 3, Phase: "accepted"}
	a.WorkItemID = "a"
	b := a
	b.WorkItemID = "b"
	b.Dependencies = []api.WorkItemDependency{{WorkItemID: "a", OperationRevision: 1, RequirementsRevision: 1, Condition: "delivery_accepted"}}
	current := map[string]api.ProjectDispatchRecord{"a": {Operation: a}, "b": {Operation: b}}
	if err := ValidateDependencies(b, current); err != nil {
		t.Fatal(err)
	}
	a.Dependencies = []api.WorkItemDependency{{WorkItemID: "b", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}}
	if !errors.Is(ValidateDependencies(a, current), ErrConflict) {
		t.Fatal("dependency cycle accepted")
	}
	b.Dependencies[0].OperationRevision = 2
	if !errors.Is(ValidateDependencies(b, current), ErrConflict) {
		t.Fatal("stale upstream revision accepted")
	}
	next := current["a"].Operation
	next.OperationRevision = 2
	next.ExpectedRevision = 3
	if !errors.Is(ValidNext(current["a"].Operation, next), ErrConflict) {
		t.Fatal("unbound next revision bypassed active predecessor")
	}
	next.ExistingThreadID = "thread"
	if err := ValidNext(current["a"].Operation, next); err != nil {
		t.Fatal(err)
	}
}

func TestQueueAgesAndRotatesProjects(t *testing.T) {
	now := time.Now()
	a := api.ProjectDispatchRecord{Operation: api.ProjectDispatchOperation{ID: "old", ProjectDispatchRequest: api.ProjectDispatchRequest{ProjectID: "project", Priority: 0}}, AvailableAt: now.Add(-101 * time.Second)}
	b := a
	b.Operation.ID = "fresh"
	b.Operation.Priority = 100
	b.AvailableAt = now
	if !ClaimLess(a, b, nil, now) {
		t.Fatal("old low priority work starved")
	}
	b.Operation.ProjectID = "other"
	served := map[string]time.Time{projectKey(a.Operation): now}
	if ClaimLess(a, b, served, now) {
		t.Fatal("one project monopolized queue")
	}
}
