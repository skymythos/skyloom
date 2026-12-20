package collaboration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	collaborationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/collaborationtest"
)

type reconcilerPrincipalResolver struct {
	principal identity.Principal
	calls     int
	err       error
}

func (r *reconcilerPrincipalResolver) ResolveActivePrincipal(_ context.Context, userID string) (identity.Principal, error) {
	r.calls++
	if r.err != nil || userID != r.principal.SubjectID {
		if r.err != nil {
			return identity.Principal{}, r.err
		}
		return identity.Principal{}, collaboration.ErrForbidden
	}
	return r.principal, nil
}

func TestManagedSessionReconcilerCompletesWorkingExecutionWithoutAnotherToolCall(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	invoker := &fakeAsyncInvoker{start: collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: "execution-a"}, pollValue: collaboration.InvokeOutput{Status: collaboration.SessionReady, ExecutionID: "execution-a", Text: "completed by reconciler"}}
	collaboration.SetInvoker(service, invoker)
	recommendation, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "reconcile"})
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	request := collaboration.InvocationRequest{InvocationID: "invocation-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "original-turn", Instruction: "review"}
	if started, err := service.Delegate(t.Context(), principal, request); err != nil || started.Status != collaboration.SessionWorking {
		t.Fatalf("Delegate() = %#v, %v", started, err)
	}
	reconciler, err := collaboration.NewManagedSessionReconciler(collaboration.ManagedSessionReconcilerConfig{Service: service, Repository: collaboration.GetRepository(service).(collaboration.WorkingManagedSessionRepository), Principals: &reconcilerPrincipalResolver{principal: principal}, BatchSize: 8, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err = reconciler.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].Status != collaboration.SessionReady || state.Sessions[0].LastOutput != "completed by reconciler" {
		t.Fatalf("reconciled state = %#v, %v", state, err)
	}
	if invoker.startCalls != 1 || invoker.pollCalls != 1 || invoker.input.TurnID != "original-turn" {
		t.Fatalf("calls=%d/%d input=%#v", invoker.startCalls, invoker.pollCalls, invoker.input)
	}
	if got := state.Events[len(state.Events)-1].TurnID; got != "original-turn" {
		t.Fatalf("terminal event turn = %q", got)
	}
}

func TestManagedSessionReconcilerRequiresCurrentPrincipal(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	invoker := &fakeAsyncInvoker{start: collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: "execution-a"}}
	collaboration.SetInvoker(service, invoker)
	recommendation, _ := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "reconcile-principal"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	if _, err := service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invocation-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "original-turn", Instruction: "review"}); err != nil {
		t.Fatal(err)
	}
	resolver := &reconcilerPrincipalResolver{principal: principal, err: errors.New("user disabled")}
	reconciler, err := collaboration.NewManagedSessionReconciler(collaboration.ManagedSessionReconcilerConfig{Service: service, Repository: collaboration.GetRepository(service).(collaboration.WorkingManagedSessionRepository), Principals: resolver})
	if err != nil {
		t.Fatal(err)
	}
	if err = reconciler.Reconcile(t.Context()); err == nil || resolver.calls != 1 {
		t.Fatalf("reconcile authorization error=%v calls=%d", err, resolver.calls)
	}
	state, _ := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if state.Sessions[0].Status != collaboration.SessionWorking || invoker.pollCalls != 0 {
		t.Fatalf("unauthorized reconciliation changed session: %#v calls=%d", state.Sessions[0], invoker.pollCalls)
	}
}

func TestManagedSessionReconcilerAdvancesPastUnauthorizedBatch(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	invoker := &fakeAsyncInvoker{start: collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: "execution-a"}, pollValue: collaboration.InvokeOutput{Status: collaboration.SessionReady, ExecutionID: "execution-a", Text: "completed after cursor"}}
	collaboration.SetInvoker(service, invoker)
	recommendation, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "reconcile-cursor"})
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invocation-seed", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-seed", Instruction: "review"}); err != nil {
		t.Fatal(err)
	}

	repository := collaboration.GetRepository(service).(*collaborationtest.MemoryRepository)
	repository.MutateSessionsForTest(func(sessions map[string]collaboration.Session) {
		template := collaboration.CloneSession(sessions[session.ID])
		delete(sessions, session.ID)
		for index := range 33 {
			candidate := collaboration.CloneSession(template)
			candidate.ID = fmt.Sprintf("session-%03d", index)
			candidate.LastInvocationID = fmt.Sprintf("invocation-%03d", index)
			candidate.LastInvocationTurnID = fmt.Sprintf("turn-%03d", index)
			candidate.ExecutionID = fmt.Sprintf("execution-%03d", index)
			candidate.Revision = 1
			candidate.UpdatedAt = time.Unix(int64(index), 0).UTC()
			if index < 32 {
				candidate.UserID = fmt.Sprintf("disabled-%03d", index)
			}
			sessions[candidate.ID] = candidate
		}
	})
	// 最后一项仍是有效执行，须为它建立对应的真实冻结回执，不能复用 seed 的调用身份。
	candidate, err := repository.GetSession(t.Context(), "session-032")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = collaboration.GetRoleMemory(service).Freeze(collaboration.WithSessionHint(t.Context(), candidate.ID), principal, candidate.LastInvocationID, candidate.MemoryIntent.Frame); err != nil {
		t.Fatal(err)
	}

	resolver := &reconcilerPrincipalResolver{principal: principal}
	reconciler, err := collaboration.NewManagedSessionReconciler(collaboration.ManagedSessionReconcilerConfig{Service: service, Repository: repository, Principals: resolver, BatchSize: 32, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err = reconciler.Reconcile(t.Context()); err == nil {
		t.Fatal("first batch with disabled users must report authorization failures")
	}
	if resolver.calls != 32 || invoker.pollCalls != 0 {
		t.Fatalf("first batch calls=%d pollCalls=%d", resolver.calls, invoker.pollCalls)
	}
	if err = reconciler.Reconcile(t.Context()); err != nil {
		t.Fatalf("second batch must reach the candidate after failed first batch: %v", err)
	}
	advanced, err := repository.GetSession(t.Context(), "session-032")
	if err != nil || advanced.Status != collaboration.SessionReady || advanced.LastOutput != "completed after cursor" {
		t.Fatalf("candidate after failed batch = %#v, %v", advanced, err)
	}
	if resolver.calls != 33 || invoker.pollCalls != 1 {
		t.Fatalf("calls=%d pollCalls=%d", resolver.calls, invoker.pollCalls)
	}
}
