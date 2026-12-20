package collaboration_test

import (
	"context"
	"errors"
	"testing"

	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

type lookupTarget struct{}

func (lookupTarget) ResolveExecutionTarget(context.Context, identity.Principal, string, string) (collaboration.ExecutionTarget, error) {
	return collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetCloud, OwnerID: "user-a", EnvironmentID: "environment", Generation: 7}, nil
}

func TestLookupLostReceiptOnlyQueriesOriginalDeterministicExecution(t *testing.T) {
	s, p, asset := newManagedExecutionTestService(t)
	collaboration.SetExecutionTargets(s, lookupTarget{})
	invoker := &fakeAsyncInvoker{startErr: collaboration.ErrExecutionUnavailable, pollValue: collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: managedrole.ExecutionID("invocation")}}
	collaboration.SetInvoker(s, invoker)
	recommendation, err := s.RecommendByUser(t.Context(), p, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: asset, Reason: "review", IdempotencyKey: "lookup"})
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := s.Decide(t.Context(), p, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	q := collaboration.InvocationRequest{InvocationID: "invocation", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn", Instruction: "review"}
	if _, err = s.Delegate(t.Context(), p, q); !errors.Is(err, collaboration.ErrExecutionUnavailable) {
		t.Fatalf("lost receipt=%v", err)
	}
	r, err := s.LookupInvocation(t.Context(), p, q)
	if err != nil || invoker.startCalls != 1 || invoker.pollCalls != 1 || r.ExecutionID != managedrole.ExecutionID(q.InvocationID) || invoker.input.ExecutionTarget == nil || invoker.input.ExecutionTarget.EnvironmentID != "environment" {
		t.Fatalf("result=%#v calls=%d/%d input=%#v err=%v", r, invoker.startCalls, invoker.pollCalls, invoker.input, err)
	}
}

func TestPrepareDirectMemberDoesNotInvokeAndCannotReplaceItsBinding(t *testing.T) {
	s, p, asset := newManagedExecutionTestService(t)
	invoker := &fakeAsyncInvoker{}
	collaboration.SetInvoker(s, invoker)
	collaboration.SetValidateExecutionBinding(s, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	q := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: asset, ReleaseVersion: "1.0.0", IdempotencyKey: "member"}
	b := &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}
	first, err := s.PrepareDirectMember(t.Context(), p, q, b)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.PrepareDirectMember(t.Context(), p, q, b)
	if err != nil || first.ID != second.ID || invoker.startCalls != 0 || first.LastInvocationID != "" {
		t.Fatalf("first=%#v second=%#v starts=%d err=%v", first, second, invoker.startCalls, err)
	}
	changed := *b
	changed.Model = "other"
	if _, err = s.PrepareDirectMember(t.Context(), p, q, &changed); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("binding replace=%v", err)
	}
}

func TestFreshWorkBindingsAreDistinctAndPreparationReplayUsesOriginalSession(t *testing.T) {
	s, p, asset := newManagedExecutionTestService(t)
	collaboration.SetValidateExecutionBinding(s, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	q := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: asset, ReleaseVersion: "1.0.0", IdempotencyKey: "work-a", FreshBinding: true}
	b := &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}
	first, err := s.PrepareDirectMember(t.Context(), p, q, b)
	if err != nil {
		t.Fatal(err)
	}
	q.IdempotencyKey = "work-b"
	second, err := s.PrepareDirectMember(t.Context(), p, q, b)
	if err != nil {
		t.Fatal(err)
	}
	q.IdempotencyKey = "work-a"
	again, err := s.PrepareDirectMember(t.Context(), p, q, b)
	if err != nil || first.ID == second.ID || again.ID != first.ID {
		t.Fatalf("Work bindings leaked or replay changed: %s %s %s %v", first.ID, second.ID, again.ID, err)
	}
}
