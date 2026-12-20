package collaboration_test

import (
	"context"
	"errors"
	"testing"

	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestTemporaryMembersRequireExplicitCompatibleBindingAndKeepLocalMemory(t *testing.T) {
	s, principal, _ := newTestService(t)
	collaboration.SetValidateExecutionBinding(s, func(_ context.Context, _ identity.Principal, _ string, b collaboration.ExecutionBinding) error {
		if b.Model != "compatible" {
			return collaboration.ErrInvalid
		}
		return nil
	})
	collaboration.SetManagedCapabilities(s, &fakeManagedCapabilityValidator{})
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "done"}}
	collaboration.SetInvoker(s, invoker)
	request := collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Reason: "add", IdempotencyKey: "temp-member", TemporaryAgent: &collaboration.TemporaryAgent{DisplayName: "审查员", Instructions: "独立检查代码"}}
	recommendation, err := s.RecommendByUser(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if recommendation.Agent.AssetID != "" || recommendation.Agent.IdentitySource != "temporary" {
		t.Fatalf("temporary identity %#v", recommendation.Agent)
	}
	same, err := s.RecommendByUser(t.Context(), principal, request)
	if err != nil || same.ID != recommendation.ID {
		t.Fatal("non-idempotent recommendation")
	}
	changed := *request.TemporaryAgent
	changed.Instructions = "other"
	request.TemporaryAgent = &changed
	if _, err = s.RecommendByUser(t.Context(), principal, request); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatal("changed definition accepted")
	}
	decision := collaboration.DecisionRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, RecommendationID: recommendation.ID, ExpectedRevision: 1, Decision: collaboration.RecommendationConfirmed}
	if _, _, err = s.Decide(t.Context(), principal, decision); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatal("temporary member without CLI accepted")
	}
	binding := &collaboration.ExecutionBinding{RuntimeID: "claude", GatewayID: "platform", Model: "incompatible"}
	decision.ExecutionBinding = binding
	if _, _, err = s.Decide(t.Context(), principal, decision); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatal("incompatible model accepted")
	}
	binding.Model = "compatible"
	_, session, err := s.Decide(t.Context(), principal, decision)
	if err != nil {
		t.Fatal(err)
	}
	binding.RuntimeID = "codex"
	if session.ExecutionBinding.RuntimeID != "claude" {
		t.Fatal("caller mutated frozen runtime")
	}
	result, err := s.Delegate(t.Context(), principal, collaboration.InvocationRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, SessionID: session.ID, TurnID: "turn", InvocationID: "invocation", Instruction: "review"})
	if err != nil || result.Text != "done" || invoker.input.ExecutionBinding.RuntimeID != "claude" {
		t.Fatalf("execution %v %v", result, err)
	}
	foreign := identity.Principal{SubjectID: principal.SubjectID, WorkspaceIDs: []string{"other"}}
	if _, err = s.List(t.Context(), foreign, request.WorkspaceID, request.ConversationID); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatal("workspace authorization bypassed")
	}
	if _, err = s.RecommendByMainAgent(t.Context(), principal, request); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatal("agent created a temporary member")
	}
}

func TestHubMemberUsesModelBindingAndRejectsCLIOverride(t *testing.T) {
	s, p, assetID := newManagedExecutionTestService(t)
	rec, err := s.RecommendByUser(t.Context(), p, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "model-member"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Agent.ManagedRole.DefaultModel.Model != "model" {
		t.Fatalf("unexpected Hub configuration: %+v", rec.Agent)
	}
	request := collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: rec.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1, ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "claude", GatewayID: "gateway", Model: "model"}}
	if _, _, err = s.Decide(t.Context(), p, request); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("CLI override accepted: %v", err)
	}
	request.ExecutionBinding = nil
	_, member, err := s.Decide(t.Context(), p, request)
	if err != nil || member.ExecutionBinding == nil || member.ExecutionBinding.RuntimeID != "codex" {
		t.Fatalf("automatic member binding=%+v, %v", member, err)
	}
	rec.Agent.ManagedRole.DefaultModel.Model = "mutated"
	state, err := s.List(t.Context(), p, "workspace-a", "conversation-a")
	if err != nil || state.Sessions[0].Agent.ManagedRole.DefaultModel.Model != "model" {
		t.Fatalf("stored model shared caller memory: %+v, %v", state, err)
	}
}
