package projectdispatch

import (
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 新旧派发入口共用这些边界，拒绝在持久化后才发现交接正文超限。
func TestNormalizeRejectsUnboundedOrAmbiguousHandoff(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*api.ProjectDispatchRequest)
	}{
		{"missing workspace", func(q *api.ProjectDispatchRequest) { q.WorkspaceID = "" }},
		{"zero operation", func(q *api.ProjectDispatchRequest) { q.OperationRevision = 0 }},
		{"oversized objective", func(q *api.ProjectDispatchRequest) { q.Objective = strings.Repeat("a", 32001) }},
		{"oversized context", func(q *api.ProjectDispatchRequest) { q.Context = strings.Repeat("a", 64001) }},
		{"oversized title", func(q *api.ProjectDispatchRequest) { q.Title = strings.Repeat("文", 161) }},
		{"negative priority", func(q *api.ProjectDispatchRequest) { q.Priority = -1 }},
		{"missing model gateway", func(q *api.ProjectDispatchRequest) { q.ModelRef = &api.ThreadModelRef{Model: "model"} }},
		{"model control characters", func(q *api.ProjectDispatchRequest) {
			q.ModelRef = &api.ThreadModelRef{GatewayID: "gateway", Model: "model\ninjected"}
		}},
		{"too many repositories", func(q *api.ProjectDispatchRequest) { q.Repositories = make([]string, 65) }},
		{"repository escape", func(q *api.ProjectDispatchRequest) { q.Repositories = []string{"../private"} }},
		{"missing criteria", func(q *api.ProjectDispatchRequest) { q.AcceptanceCriteria = nil }},
		{"too many criteria", func(q *api.ProjectDispatchRequest) { q.AcceptanceCriteria = make([]string, 65) }},
		{"too many dependencies", func(q *api.ProjectDispatchRequest) { q.Dependencies = make([]api.WorkItemDependency, 65) }},
		{"combined text budget", func(q *api.ProjectDispatchRequest) {
			q.Context = strings.Repeat("a", 32000)
			q.Objective = strings.Repeat("b", 1000)
		}},
		{"contradictory upstream", func(q *api.ProjectDispatchRequest) {
			q.Dependencies = []api.WorkItemDependency{{WorkItemID: "upstream", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}, {WorkItemID: "upstream", OperationRevision: 2, RequirementsRevision: 1, Condition: "execution_succeeded"}}
		}},
		{"multiple inheritBaseline dependencies", func(q *api.ProjectDispatchRequest) {
			q.Dependencies = []api.WorkItemDependency{
				{WorkItemID: "up-1", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded", InheritBaseline: true},
				{WorkItemID: "up-2", OperationRevision: 1, RequirementsRevision: 1, Condition: "delivery_accepted", InheritBaseline: true},
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := dispatchRequestFixture()
			tc.change(&q)
			if _, err := Normalize(q); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid handoff accepted: %v", err)
			}
		})
	}
}

func TestNormalizeBuildsBoundedVersionedEvidenceHandoff(t *testing.T) {
	q := dispatchRequestFixture()
	q.Context, q.RuntimeID = "授权输入位于 fixtures/accepted.json", "codex"
	q.ModelRef = &api.ThreadModelRef{GatewayID: "gateway", Model: "model"}
	a := api.WorkItemDependency{WorkItemID: "a", OperationRevision: 2, RequirementsRevision: 3, Condition: "delivery_accepted"}
	b := api.WorkItemDependency{WorkItemID: "b", OperationRevision: 1, RequirementsRevision: 1, Condition: "execution_succeeded"}
	q.Dependencies = []api.WorkItemDependency{b, a, a}
	got, err := Normalize(q)
	if err != nil || len(got.Dependencies) != 2 || got.Dependencies[0] != a || got.Dependencies[1] != b {
		t.Fatalf("dependency identity not normalized: %+v %v", got, err)
	}
	text := Text(got)
	for _, expected := range []string{q.Context, "背景与范围", "operationRevision=2 requirementsRevision=3 condition=delivery_accepted", "不自动继承主工作树未提交改动"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("handoff omitted %q: %s", expected, text)
		}
	}
	q.Dependencies = []api.WorkItemDependency{{WorkItemID: "a", OperationRevision: 2, RequirementsRevision: 3, Condition: "delivery_accepted", InheritBaseline: true}}
	inherited, err := Normalize(q)
	if err != nil || !strings.Contains(Text(inherited), "inheritBaseline=true") || !strings.Contains(Text(inherited), "inputs/upstream-dependencies.json") {
		t.Fatalf("inheritBaseline handoff=%v %s", err, Text(inherited))
	}
}

func TestQueueBreaksEqualPriorityTiesDeterministically(t *testing.T) {
	now := time.Now().UTC()
	a := api.ProjectDispatchRecord{Operation: api.ProjectDispatchOperation{ID: "a", ProjectDispatchRequest: api.ProjectDispatchRequest{Priority: 0}}, AvailableAt: now.Add(-time.Second)}
	b := a
	b.Operation.ID, b.Operation.Priority, b.AvailableAt = "b", 1, now
	if !ClaimLess(a, b, nil, now) || ClaimLess(b, a, nil, now) {
		t.Fatal("equal aged priority did not prefer the earlier available work")
	}
	b.Operation.Priority, b.AvailableAt = 0, a.AvailableAt
	if !ClaimLess(a, b, nil, now) || ClaimLess(b, a, nil, now) {
		t.Fatal("identical queue positions did not use a stable operation order")
	}
}

func TestTerminalDoesNotDiscardUncertainExecution(t *testing.T) {
	for _, phase := range []string{"blocked", "submitting", "accepted", "awaiting_dependency"} {
		if Terminal(phase) || !Runnable(phase) {
			t.Fatalf("unfinished execution obligation discarded: %s", phase)
		}
	}
	for _, phase := range []string{"settled", "cancelled", "rejected", "planned", "awaiting_approval"} {
		if Runnable(phase) {
			t.Fatalf("nonexecuting phase entered queue: %s", phase)
		}
	}
}
