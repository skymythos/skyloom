package assettools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type staticActionModeResolver struct{ mode workspaceagent.ActionMode }

func (resolver staticActionModeResolver) SettingsForTurn(context.Context, string, string, string, string) (workspaceagent.ActionModeSettings, error) {
	return workspaceagent.ActionModeSettings{RequestedMode: resolver.mode, EffectiveMode: resolver.mode, PolicyRevision: workspaceagent.ActionPolicyRevision}, nil
}

func TestFlowApplyToolSchemaMatchesCanonicalInlineWorkNodeContract(t *testing.T) {
	executions := 0
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{flowApplyDefinition()}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, _ agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		executions++
		return json.RawMessage(`{"status":"rejected","assetKind":"flow","assetName":"delivery","reason":"test","requestedActionMode":"smart_approval","effectiveActionMode":"smart_approval","actionPolicyRevision":"agent-action-policy.v1","limitedByWorkspace":false}`), nil
	}))
	if err != nil || len(tools) != 1 {
		t.Fatalf("NewRuntimeTools() = %#v, %v", tools, err)
	}

	valid := json.RawMessage(`{"operations":[{"op":"worknode.addInline","worknode":{"id":"python-implement","title":"Python implementation","kind":"generated","prompt":"Implement the requested Python change.","model":"task-default","outputs":["change"]}}]}`)
	if _, err = tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-valid", WorkspaceID: "workspace-a", Name: "apply_flow_design_changes__v1", Arguments: valid}); err != nil {
		t.Fatalf("canonical inline WorkNode rejected: %v", err)
	}
	if executions != 1 {
		t.Fatalf("canonical executions = %d, want 1", executions)
	}

	invalid := json.RawMessage(`{"operations":[{"op":"worknode.addInline","nodeId":"python-implement","title":"Python implementation","description":"Implement Python requirements.","worknode":{"kind":"task","prompt":"Implement the requested Python change."}}]}`)
	if _, err = tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "turn-invalid", WorkspaceID: "workspace-a", Name: "apply_flow_design_changes__v1", Arguments: invalid}); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("historical invalid shape error = %v, want ErrRuntimeToolInvocation", err)
	}
	if executions != 1 {
		t.Fatalf("invalid shape reached executor; executions = %d", executions)
	}
}

func TestRuntimeAdapterAppliesLowRiskFlowChangeAndDefersTopologyChange(t *testing.T) {
	flows := flowregistry.NewMemory()
	worknodes := stageregistry.NewMemory()
	seed, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "delivery", Spec: flowregistry.Spec{Title: "Delivery", WorkNodes: []flowspec.WorkNode{{ID: "plan", Title: "Plan", Kind: flowspec.WorkNodeGenerated, Prompt: "Plan", Model: "task-default", Outputs: []string{"plan"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	adapter, _ := NewRuntimeAdapter(flowdesign.New(flows, worknodes), flows, worknodes)
	principal := identity.Principal{SubjectID: "user-a", Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}}
	session, err := adapter.AuthorizeDesignSession(t.Context(), principal, "workspace-a", workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: seed.Draft.Revision})
	if err != nil || session.ID == "" {
		t.Fatalf("AuthorizeDesignSession() = %#v, %v", session, err)
	}
	runtime, err := adapter.ResolveDesignSession(t.Context(), principal, "workspace-a", "conversation-a", "chat-turn-a", session)
	if err != nil || runtime.SkillName != flowSkillName || len(runtime.Tools) != 1 {
		t.Fatalf("ResolveDesignSession() = %#v, %v", runtime, err)
	}
	output, err := runtime.Tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "chat-turn-a", WorkspaceID: "workspace-a", Name: "apply_flow_design_changes__v1", Arguments: json.RawMessage(`{"operations":[{"op":"flow.setMetadata","title":"Agent Delivery"}]}`)})
	if err != nil || !containsStatus(output, "applied") {
		t.Fatalf("low-risk output = %s, %v", output, err)
	}
	current, _ := flows.Get(t.Context(), "workspace-a", "delivery")
	if current.Draft.Spec.Title != "Agent Delivery" {
		t.Fatalf("Flow title = %q", current.Draft.Spec.Title)
	}

	fresh, _ := adapter.AuthorizeDesignSession(t.Context(), principal, "workspace-a", workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: current.Draft.Revision})
	runtime, _ = adapter.ResolveDesignSession(t.Context(), principal, "workspace-a", "conversation-a", "chat-turn-b", fresh)
	output, err = runtime.Tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "chat-turn-b", WorkspaceID: "workspace-a", Name: "apply_flow_design_changes__v1", Arguments: json.RawMessage(`{"operations":[{"op":"worknode.remove","nodeId":"plan"}]}`)})
	if err != nil || !containsStatus(output, "confirmation_required") {
		t.Fatalf("high-risk output = %s, %v", output, err)
	}
	current, _ = flows.Get(t.Context(), "workspace-a", "delivery")
	if len(current.Draft.Spec.WorkNodes) != 1 {
		t.Fatal("high-risk AgentBot change mutated Flow before human confirmation")
	}
}

func TestRuntimeAdapterAppliesWorkNodeInstructions(t *testing.T) {
	flows := flowregistry.NewMemory()
	worknodes := stageregistry.NewMemory()
	seed, err := worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "review", Spec: stageregistry.Spec{Title: "Review", Model: "task-default", UnitGate: "contract-check", Timeout: "PT30M", Prompt: "Review changes"}})
	if err != nil {
		t.Fatal(err)
	}
	adapter, _ := NewRuntimeAdapter(flowdesign.New(flows, worknodes), flows, worknodes)
	principal := identity.Principal{SubjectID: "user-a", Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}}
	session, err := adapter.AuthorizeDesignSession(t.Context(), principal, "workspace-a", workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetWorkNode, AssetName: "review", BaseRevision: seed.Draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	runtime, _ := adapter.ResolveDesignSession(t.Context(), principal, "workspace-a", "conversation-a", "chat-turn-c", session)
	output, err := runtime.Tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "chat-turn-c", WorkspaceID: "workspace-a", Name: "apply_worknode_design_changes__v1", Arguments: json.RawMessage(`{"operations":[{"op":"worknode.setInstructions","prompt":"Review and cite evidence"}]}`)})
	if err != nil || !containsStatus(output, "applied") {
		t.Fatalf("output = %s, %v", output, err)
	}
	definitions, _ := worknodes.List(t.Context(), "workspace-a")
	var prompt string
	for _, definition := range definitions {
		if definition.Name == "review" && definition.Draft != nil {
			prompt = definition.Draft.Spec.Prompt
		}
	}
	if prompt != "Review and cite evidence" {
		t.Fatalf("WorkNode prompt = %q", prompt)
	}
}

func TestConfirmEachDefersLowRiskFlowChange(t *testing.T) {
	flows := flowregistry.NewMemory()
	worknodes := stageregistry.NewMemory()
	seed, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "delivery", Spec: flowregistry.Spec{Title: "Delivery"}})
	if err != nil {
		t.Fatal(err)
	}
	adapter, _ := NewRuntimeAdapter(flowdesign.New(flows, worknodes), flows, worknodes)
	if err = adapter.SetActionModeResolver(staticActionModeResolver{mode: workspaceagent.ActionModeConfirmEach}); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}}
	session, _ := adapter.AuthorizeDesignSession(t.Context(), principal, "workspace-a", workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: seed.Draft.Revision})
	runtime, _ := adapter.ResolveDesignSession(t.Context(), principal, "workspace-a", "conversation-a", "chat-turn-confirm", session)
	output, err := runtime.Tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: "chat-turn-confirm", WorkspaceID: "workspace-a", Name: "apply_flow_design_changes__v1", Arguments: json.RawMessage(`{"operations":[{"op":"flow.setMetadata","title":"Deferred"}]}`)})
	if err != nil || !containsStatus(output, "confirmation_required") {
		t.Fatalf("output = %s, %v", output, err)
	}
	current, _ := flows.Get(t.Context(), "workspace-a", "delivery")
	if current.Draft.Spec.Title != "Delivery" {
		t.Fatalf("confirm_each mutated Flow title = %q", current.Draft.Spec.Title)
	}
}

func TestDesignSessionWritesRejectReadOnlyAndForeignMembership(t *testing.T) {
	flows, worknodes := flowregistry.NewMemory(), stageregistry.NewMemory()
	adapter, err := NewRuntimeAdapter(flowdesign.New(flows, worknodes), flows, worknodes)
	if err != nil {
		t.Fatal(err)
	}
	for _, actor := range []identity.Principal{
		{SubjectID: "viewer", Roles: []identity.Role{identity.RoleSystemAdmin}, Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceViewer}}},
		{SubjectID: "foreign", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"workspace-a"}, Memberships: []identity.Membership{{WorkspaceID: "workspace-b", Role: identity.WorkspaceAdmin}}},
		{},
	} {
		for _, kind := range []workspaceagent.DesignAssetKind{workspaceagent.DesignAssetFlow, workspaceagent.DesignAssetWorkNode} {
			session := workspaceagent.DesignSession{AssetKind: kind, AssetName: "shared", BaseRevision: 1}
			if _, err := adapter.AuthorizeDesignSession(t.Context(), actor, "workspace-a", session); !errors.Is(err, workspaceagent.ErrForbidden) {
				t.Fatalf("AuthorizeDesignSession(%s, %s) = %v", actor.SubjectID, kind, err)
			}
			if _, err := adapter.ResolveDesignSession(t.Context(), actor, "workspace-a", "conversation", "turn", session); !errors.Is(err, workspaceagent.ErrForbidden) {
				t.Fatalf("ResolveDesignSession(%s, %s) = %v", actor.SubjectID, kind, err)
			}
		}
	}
}

func containsStatus(output json.RawMessage, status string) bool {
	var value struct {
		Status string `json:"status"`
	}
	return json.Unmarshal(output, &value) == nil && value.Status == status
}
