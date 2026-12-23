package flowdesign

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestAgentBotToolsAreATrustedWriteEntrySeparateFromQueryTools(t *testing.T) {
	flows := flowregistry.NewMemory()
	seed, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "delivery", Spec: flowregistry.Spec{Title: "Delivery", WorkNodes: []flowspec.WorkNode{{ID: "plan", Title: "Plan", Kind: flowspec.WorkNodeGenerated, Prompt: "Plan", Model: "task-default", Outputs: []string{"plan"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	tools := NewAgentBotTools(New(flows, stageregistry.NewMemory()))
	title := "Agent-designed delivery"
	result, err := tools.ApplyChanges(t.Context(), "platform-agent-bot", ApplyChangesRequest{WorkspaceID: "workspace-a", Name: "delivery", BaseRevision: seed.Draft.Revision, IdempotencyKey: "agent-change-1", Operations: []Operation{{Op: "flow.setMetadata", Title: &title}}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Source != ActorAgentBot || result.ActorID != "platform-agent-bot" || result.Definition.Draft == nil || result.Definition.Draft.Spec.Title != title {
		t.Fatalf("trusted AgentBot result = %#v", result)
	}
}

func TestApplyChangesIsAtomicWhenOneOperationMakesTheDraftInvalid(t *testing.T) {
	flows := flowregistry.NewMemory()
	seed, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "delivery", Spec: flowregistry.Spec{Title: "Delivery", WorkNodes: []flowspec.WorkNode{{ID: "plan", Title: "Plan", Kind: flowspec.WorkNodeGenerated, Prompt: "Plan", Model: "task-default", Outputs: []string{"plan"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	service := New(flows, stageregistry.NewMemory())
	description := "This must not persist"
	_, err = service.ApplyChanges(t.Context(), Actor{ID: "user-a", Kind: ActorHuman}, ApplyChangesRequest{
		WorkspaceID: "workspace-a", Name: "delivery", BaseRevision: seed.Draft.Revision, IdempotencyKey: "atomic-invalid",
		Operations: []Operation{
			{Op: "flow.setMetadata", Description: &description},
			{Op: "worknode.addInline", WorkNode: &flowspec.WorkNode{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement", Model: "task-default", DependsOn: []string{"does-not-exist"}, Outputs: []string{"change"}}},
		},
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("ApplyChanges() error = %v, want ErrInvalid", err)
	}
	current, err := flows.Get(t.Context(), "workspace-a", "delivery")
	if err != nil || current.Draft == nil || current.Draft.Revision != seed.Draft.Revision || current.Draft.Spec.Description != "" || len(current.Draft.Spec.WorkNodes) != 1 {
		t.Fatalf("Flow mutated after rejected atomic change set: %#v, %v", current, err)
	}
}

func TestAgentBotMutationToolsStayOutsideTheQueryOnlyRuntimePorts(t *testing.T) {
	tools := NewAgentBotTools(New(flowregistry.NewMemory(), stageregistry.NewMemory()))
	if _, isQueryExecutor := any(tools).(workspaceagent.QueryToolExecutor); isQueryExecutor {
		t.Fatal("AgentBot mutation tools must not implement the query runtime executor")
	}
	if _, isRuntimeExecutor := any(tools).(agentruntime.RuntimeToolExecutor); isRuntimeExecutor {
		t.Fatal("AgentBot mutation tools must not implement the runtime tool executor")
	}
}

func TestServiceRejectsReusingIdempotencyKeyForDifferentChangeSet(t *testing.T) {
	flows := flowregistry.NewMemory()
	seed, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "delivery", Spec: flowregistry.Spec{Title: "Delivery", WorkNodes: []flowspec.WorkNode{{ID: "plan", Title: "Plan", Kind: flowspec.WorkNodeGenerated, Prompt: "Plan", Model: "task-default", Outputs: []string{"plan"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	service := New(flows, stageregistry.NewMemory())
	actor := Actor{ID: "user-a", Kind: ActorHuman}
	description := "First"
	request := ApplyChangesRequest{WorkspaceID: "workspace-a", Name: "delivery", BaseRevision: seed.Draft.Revision, IdempotencyKey: "same-key", Operations: []Operation{{Op: "flow.setMetadata", Description: &description}}}
	if _, err = service.ApplyChanges(t.Context(), actor, request); err != nil {
		t.Fatal(err)
	}
	other := "Different"
	request.Operations[0].Description = &other
	if _, err = service.ApplyChanges(t.Context(), actor, request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("reused key error = %v, want ErrIdempotencyConflict", err)
	}
}
