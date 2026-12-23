package agentsservice

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestHubAssignmentIsAtomicConcurrentAndIdempotent(t *testing.T) {
	q := eventQueueFixture(t)
	actor := principal(iam.WorkspaceMember)
	ref := fixtureEmployeeReference()
	request := Assignment{WorkspaceID: "w", DefinitionID: "first", NodeID: "agent", AgentRef: ref, ExpectedRevision: 1}
	receipts := make(chan automation.Definition, 8)
	failures := make(chan error, 8)
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			def, err := q.Service.AssignHubAgent(t.Context(), actor, "assign", request)
			receipts <- def
			failures <- err
		})
	}
	group.Wait()
	close(receipts)
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	digest := ""
	for receipt := range receipts {
		if receipt.Revision != 2 {
			t.Fatal(receipt)
		}
		if digest != "" && digest != hashValue(receipt) {
			t.Fatal("receipt changed")
		}
		digest = hashValue(receipt)
	}
	current, err := q.Store.GetDefinition(t.Context(), "w", "first")
	if err != nil || current.Revision != 2 || current.Graph.WorkNodes[0].Prompt != "" {
		t.Fatal(current, err)
	}
	// 发布版本保持不可变，草稿分配不能改变已经冻结的角色。
	published, err := q.Store.GetRevision(t.Context(), "w", "first", 1)
	if err != nil || published.Definition.Graph.WorkNodes[0].RolePrompt == "" {
		t.Fatal(published, err)
	}
	request.DefinitionID = "second"
	if _, err = q.Service.AssignHubAgent(t.Context(), actor, "assign", request); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	second, err := q.Store.GetDefinition(t.Context(), "w", "second")
	if err != nil || second.Revision != 1 {
		t.Fatal(second, err)
	}
	request.DefinitionID = "first"
	if _, err = q.Service.AssignHubAgent(t.Context(), actor, "other-key", request); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err = q.Service.AssignHubAgent(t.Context(), principal(iam.WorkspaceViewer), "assign", request); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	request.NodeID = "missing"
	if _, err = q.Service.AssignHubAgent(t.Context(), actor, "new", request); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestAssignedDefinitionPreservesAuthorConfiguration(t *testing.T) {
	def := definition()
	ref := *def.Graph.WorkNodes[0].AgentRef
	def.Description = "保存原有配置"
	def.Policy = &automation.Policy{TimeoutMinutes: 20, BudgetUSD: 3, WhenBusy: "queue"}
	def.Trigger = &automation.Trigger{Kind: automation.TriggerSchedule, Cron: "0 9 * * *", Timezone: "Asia/Shanghai"}
	def.Graph.WorkNodes[0].Task = "检查 {{{input.value}}}"
	def.Graph.WorkNodes[0].Timeout, def.Graph.WorkNodes[0].Retries = "7m", "2"
	next := def.Graph.WorkNodes[0]
	next.ID, next.Task, next.AgentRef = "later", "汇总结果", nil
	next.Inputs = []automation.Field{{Name: "previous", Type: "string", Source: "worknode:agent:value"}}
	def.Graph.WorkNodes = append(def.Graph.WorkNodes, next)
	def.Graph.Edges = []automation.Edge{{Source: "agent", Target: "later"}}
	got, err := assignedDefinition(principal(iam.WorkspaceMember), def, Assignment{NodeID: "agent", AgentRef: ref, ExpectedRevision: def.Revision})
	if err != nil {
		t.Fatal(err)
	}
	want := clearAgentExecution(def)
	want.Graph.WorkNodes[0].AgentRef = &ref
	want.RunAs, want.UpdatedBy, want.UpdatedAt, want.Revision = got.RunAs, got.UpdatedBy, got.UpdatedAt, got.Revision
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("assignment changed author configuration:\ngot: %#v\nwant: %#v", got, want)
	}
}
