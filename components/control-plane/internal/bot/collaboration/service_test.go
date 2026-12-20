package collaboration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	collaborationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/collaborationtest"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type directRepositoryStub struct {
	collaboration.Repository
	values      map[string]agentconversationv1.DirectDispatchReceipt
	digests     map[string]string
	dispatches  []agentconversationv1.DirectDispatch
	failures    int
	failureCode string
}

func (r *directRepositoryStub) DirectDispatch(_ context.Context, _ string, _ string, _ string, key string, d agentconversationv1.DirectDispatch) (agentconversationv1.DirectDispatchReceipt, error) {
	if old, ok := r.values[key]; ok {
		if r.digests[key] != d.RequestSHA256 {
			return agentconversationv1.DirectDispatchReceipt{}, collaboration.ErrConflict
		}
		return old, nil
	}
	if d.ReadOnly {
		return agentconversationv1.DirectDispatchReceipt{}, collaboration.ErrNotFound
	}
	value := agentconversationv1.DirectDispatchReceipt{Acceptance: agentconversationv1.DirectDispatchAcceptance{Message: agentconversationv1.Message{ID: d.MessageID}, Turn: agentconversationv1.Turn{ID: d.TurnID}}, Fresh: true}
	stored := value
	stored.Fresh = false
	r.values[key], r.digests[key] = stored, d.RequestSHA256
	r.dispatches = append(r.dispatches, d)
	return value, nil
}

func (r *directRepositoryStub) FailDirectDispatch(_ context.Context, _, _, _, _, code string) error {
	r.failures++
	r.failureCode = code
	return nil
}

func TestDirectDispatchCompletedReplayDoesNotDuplicateMemberMessageOrInvocation(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	repository := &directRepositoryStub{Repository: collaboration.GetRepository(service), values: map[string]agentconversationv1.DirectDispatchReceipt{}, digests: map[string]string{}}
	collaboration.SetRepository(service, repository)
	collaboration.SetValidateExecutionBinding(service, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "完成"}}
	collaboration.SetInvoker(service, invoker)
	recommendation, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, ReleaseVersion: "1.0.0", Reason: "prepare", IdempotencyKey: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	_, prepared, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1, ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}})
	if err != nil {
		t.Fatal(err)
	}
	request := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: assetID, ReleaseVersion: "1.0.0", SessionID: prepared.ID, Instruction: "检查合同", IdempotencyKey: "same-key"}
	first, err := service.DispatchDirect(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.DispatchDirect(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if first.Session.ID != second.Session.ID || first.Acceptance.Message.ID != second.Acceptance.Message.ID || invoker.calls != 1 || len(repository.dispatches) != 1 {
		t.Fatalf("first=%+v second=%+v invokes=%d dispatches=%d", first, second, invoker.calls, len(repository.dispatches))
	}
	a := repository.values["same-key"]
	a.Status, a.Text = string(collaboration.SessionReady), "完成"
	repository.values["same-key"] = a
	request.IdempotencyKey, request.Instruction = "second-key", "第二项工作"
	if _, err = service.DispatchDirect(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}
	request.IdempotencyKey, request.Instruction = "same-key", "检查合同"
	third, err := service.DispatchDirect(t.Context(), principal, request)
	if err != nil || third.Invocation.Text != "完成" || invoker.calls != 2 || len(repository.dispatches) != 2 {
		t.Fatalf("A/B/A replay=%+v invokes=%d dispatches=%d err=%v", third, invoker.calls, len(repository.dispatches), err)
	}
	request.Instruction = strings.Repeat("x", 16001)
	request.IdempotencyKey = "too-long"
	if _, err = service.DispatchDirect(t.Context(), principal, request); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("16001 instruction=%v", err)
	}
	collaboration.SetRoleMemory(service, nil)
	request.Instruction, request.IdempotencyKey = "内存失败", "memory-failure"
	if _, err = service.DispatchDirect(t.Context(), principal, request); !errors.Is(err, collaboration.ErrMemoryUnavailable) || repository.failures != 1 || repository.failureCode != "role_agent_memory_unavailable" {
		t.Fatalf("compensation failures=%d code=%s err=%v", repository.failures, repository.failureCode, err)
	}
}

type directWorkSpy struct{ calls int }

func (s *directWorkSpy) PrepareWorkDirect(context.Context, identity.Principal, collaboration.DirectDispatchRequest, collaboration.Session) (string, error) {
	s.calls++
	return "root", nil
}

func (s *directWorkSpy) DispatchWorkDirect(context.Context, identity.Principal, string, collaboration.DirectDispatchRequest, collaboration.Session, string, string) (collaboration.InvocationResult, error) {
	s.calls++
	return collaboration.InvocationResult{}, nil
}

func TestDirectDispatchMarketAssignmentPreservesWorkRoute(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	collaboration.SetRepository(service, &directRepositoryStub{Repository: collaboration.GetRepository(service), values: map[string]agentconversationv1.DirectDispatchReceipt{}, digests: map[string]string{}})
	collaboration.SetValidateExecutionBinding(service, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	work := &directWorkSpy{}
	collaboration.SetDirectWork(service, work)
	request := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: assetID, ReleaseVersion: "1.0.0", Instruction: "执行既有工作", IdempotencyKey: "market-work", WorkIntent: "assignment"}
	result, err := service.DispatchDirect(t.Context(), principal, request)
	if err != nil || work.calls != 2 || result.Session.Agent.IdentitySource == "employee" {
		t.Fatalf("market Work route changed: calls=%d result=%+v err=%v", work.calls, result, err)
	}
}

func TestResolveDirectIdentityRejectsIncompleteMarketIdentity(t *testing.T) {
	for _, request := range []collaboration.DirectDispatchRequest{
		{},
		{AgentAssetID: "asset"},
		{ReleaseVersion: "1.0.0"},
	} {
		service := &collaboration.Service{}
		if err := collaboration.ResolveDirectIdentity(t.Context(), service, identity.Principal{}, &request); !errors.Is(err, collaboration.ErrInvalid) {
			t.Fatalf("incomplete identity accepted: %+v, err=%v", request, err)
		}
	}
}

func TestDirectDispatchPropagatesEmployeeLookupFailure(t *testing.T) {
	service, principal, _ := newManagedExecutionTestService(t)
	repository := &directRepositoryStub{Repository: collaboration.GetRepository(service), values: map[string]agentconversationv1.DirectDispatchReceipt{}, digests: map[string]string{}}
	collaboration.SetRepository(service, repository)
	lookupErr := errors.New("employee configuration unavailable")
	collaboration.SetEmployees(service, func(context.Context, identity.Principal, string, string) (collaboration.AgentLock, error) {
		return collaboration.AgentLock{}, lookupErr
	})
	request := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", EmployeeID: "employee-a", Instruction: "检查合同", IdempotencyKey: "lookup-failure"}
	if _, err := service.DispatchDirect(t.Context(), principal, request); !errors.Is(err, lookupErr) {
		t.Fatalf("employee lookup failure hidden: %v", err)
	}
	if len(repository.dispatches) != 0 {
		t.Fatal("failed employee lookup created a dispatch")
	}
}

func TestDirectDispatchRejectsUnknownWorkIntent(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	collaboration.SetRepository(service, &directRepositoryStub{Repository: collaboration.GetRepository(service), values: map[string]agentconversationv1.DirectDispatchReceipt{}, digests: map[string]string{}})
	request := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: assetID, ReleaseVersion: "1.0.0", Instruction: "检查合同", IdempotencyKey: "invalid-intent", WorkIntent: "unknown"}
	if _, err := service.DispatchDirect(t.Context(), principal, request); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("unknown work intent accepted: %v", err)
	}
}

func TestDirectDispatchEmployeeIdentityAndReplay(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	repository := &directRepositoryStub{Repository: collaboration.GetRepository(service), values: map[string]agentconversationv1.DirectDispatchReceipt{}, digests: map[string]string{}}
	collaboration.SetRepository(service, repository)
	collaboration.SetValidateExecutionBinding(service, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	base, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, ReleaseVersion: "1.0.0", Reason: "fixture", IdempotencyKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	lock := base.Agent
	lock.IdentitySource, lock.AssetID, lock.DisplayName = "employee", "employee-a", "员工甲"
	collaboration.SetEmployees(service, func(_ context.Context, _ identity.Principal, _ string, id string) (collaboration.AgentLock, error) {
		if id != lock.AssetID {
			return collaboration.AgentLock{}, collaboration.ErrNotFound
		}
		return lock, nil
	})
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "完成"}}
	collaboration.SetInvoker(service, invoker)
	work := &directWorkSpy{}
	collaboration.SetDirectWork(service, work)
	q := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", EmployeeID: "employee-a", Instruction: "检查合同", IdempotencyKey: "employee-direct", WorkIntent: "assignment"}
	first, err := service.DispatchDirect(t.Context(), principal, q)
	if err != nil {
		t.Fatal(err)
	}
	q.SessionID = first.Session.ID
	second, err := service.DispatchDirect(t.Context(), principal, q)
	if err != nil || second.Session.ID != first.Session.ID || invoker.calls != 1 || len(repository.dispatches) != 1 {
		t.Fatalf("employee replay: %#v calls=%d dispatches=%d err=%v", second, invoker.calls, len(repository.dispatches), err)
	}
	if first.Session.Agent.IdentitySource != "employee" || repository.dispatches[0].DisplayName != "员工甲" || repository.dispatches[0].AgentAssetID != "employee-a" || work.calls != 0 {
		t.Fatalf("employee identity lost: %#v %#v", first.Session.Agent, repository.dispatches[0])
	}
	q.AgentAssetID = assetID
	if _, err := service.DispatchDirect(t.Context(), principal, q); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("mixed identity: %v", err)
	}
	q.AgentAssetID, q.EmployeeID = "", "missing"
	if _, err := service.DispatchDirect(t.Context(), principal, q); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("missing employee: %v", err)
	}
}

type conversationAuthorizerFunc func(context.Context, identity.Principal, string, string) error

type passthroughCipher struct{}

func (passthroughCipher) Version() string { return "test-v1" }
func (passthroughCipher) Wrap(_ context.Context, plaintext, _ []byte) (string, error) {
	return string(plaintext), nil
}
func (passthroughCipher) Unwrap(_ context.Context, _ string, ciphertext string, _ []byte) ([]byte, error) {
	return []byte(ciphertext), nil
}

func (authorize conversationAuthorizerFunc) AuthorizeRoleAgentConversation(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) error {
	return authorize(ctx, principal, workspaceID, conversationID)
}

func TestRecommendationRequiresExplicitConfirmationBeforeSessionExists(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	recommended, err := service.RecommendByMainAgent(t.Context(), principal, collaboration.RecommendRequest{
		WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", AssetID: assetID,
		Reason: "API 变更需要契约审查", IdempotencyKey: "recommend-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if recommended.Status != collaboration.RecommendationPending || recommended.Source != collaboration.RecommendationByMainAgent || recommended.Agent.ReleaseID == "" || recommended.Agent.ReleaseVersion != "1.0.0" || recommended.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		t.Fatalf("recommendation = %#v", recommended)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Recommendations) != 1 || len(state.Sessions) != 0 || len(state.Events) != 1 || state.Events[0].Type != collaboration.EventRecommended {
		t.Fatalf("state before confirmation = %#v, %v", state, err)
	}

	decided, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{
		WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommended.ID,
		Decision: collaboration.RecommendationConfirmed, ExpectedRevision: recommended.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if decided.Status != collaboration.RecommendationConfirmed || decided.Revision != 2 || session == nil || session.Status != collaboration.SessionReady || session.Agent.ReleaseID != recommended.Agent.ReleaseID {
		t.Fatalf("confirmation = %#v, %#v", decided, session)
	}
	state, _ = service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if len(state.Sessions) != 1 || len(state.Events) != 2 || state.Events[1].Type != collaboration.EventConfirmed {
		t.Fatalf("state after confirmation = %#v", state)
	}

	if _, _, err = service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommended.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1}); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("second confirmation error = %v", err)
	}
}

func TestUserRecommendationAndConfirmationOnlyJoinMemberUntilARealTurnDelegates(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "should not run"}}
	collaboration.SetInvoker(service, invoker)

	recommended, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "用户明确选择协作成员", IdempotencyKey: "join-only"})
	if err != nil {
		t.Fatal(err)
	}
	confirmed, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommended.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: recommended.Revision})
	if err != nil || confirmed.Status != collaboration.RecommendationConfirmed || session == nil || session.Status != collaboration.SessionReady || invoker.calls != 0 {
		t.Fatalf("join-only confirmation=%#v session=%#v invokerCalls=%d err=%v", confirmed, session, invoker.calls, err)
	}
}

func TestRecommendationFreezesReleaseAndRejectsCrossWorkspaceAccess(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	recommended, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{
		WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, ReleaseVersion: "1.0.0",
		Reason: "用户从 Agent Hub 选择", IdempotencyKey: "recommend-user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if recommended.TurnID != "" || recommended.Source != collaboration.RecommendationByUser || recommended.Agent.ReleaseDigest == "" || recommended.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		t.Fatalf("recommendation lock = %#v", recommended)
	}

	foreign := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}
	if _, err = service.List(t.Context(), foreign, "workspace-a", "conversation-a"); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("foreign list error = %v", err)
	}
	if _, err = service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, ReleaseVersion: "9.9.9", Reason: "missing", IdempotencyKey: "missing-version"}); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("missing release error = %v", err)
	}
}

func TestRecommendationIdempotencyDoesNotDuplicateSessionOrAudit(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	request := collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "same"}
	first, err := service.RecommendByUser(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.RecommendByUser(t.Context(), principal, request)
	if err != nil || second.ID != first.ID {
		t.Fatalf("retry = %#v, %v", second, err)
	}
	request.Reason = "different"
	if _, err = service.RecommendByUser(t.Context(), principal, request); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("reused key error = %v", err)
	}
	state, _ := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if len(state.Recommendations) != 1 || len(state.Events) != 1 {
		t.Fatalf("idempotent state = %#v", state)
	}
}

func TestRoleAgentCanOnlyLeaveWhenItIsNotWorking(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	recommendation, _ := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "leave"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	left, err := service.Leave(t.Context(), principal, collaboration.LeaveRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", SessionID: session.ID, ExpectedRevision: session.Revision})
	if err != nil || left.Status != collaboration.SessionLeft || left.LeftAt == nil || left.Revision != 2 {
		t.Fatalf("left = %#v, %v", left, err)
	}
	if _, err = service.Leave(t.Context(), principal, collaboration.LeaveRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", SessionID: session.ID, ExpectedRevision: left.Revision}); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("second leave error = %v", err)
	}
}

func TestAgentCredentialIsUserWorkspaceAndAgentScoped(t *testing.T) {
	service, principal, assetID := newTestService(t)
	secret := "runtime-token"
	status, err := service.SaveCredential(t.Context(), principal, collaboration.SaveCredentialRequest{WorkspaceID: "workspace-a", AgentAssetID: assetID, Scheme: "bearer", Kind: collaboration.CredentialBearer, Secret: &secret})
	if err != nil || !status.Configured || status.Revision != 1 {
		t.Fatalf("save = %#v, %v", status, err)
	}
	recommendation, err := seedHistoricalA2ARecommendation(t, service, principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "secure review", IdempotencyKey: "secure-review"})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := service.ResolveCredential(t.Context(), principal, recommendation.Agent)
	if err != nil || resolved.Authorization != "Bearer runtime-token" {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
	foreign := identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}
	if _, err = service.ResolveCredential(t.Context(), foreign, recommendation.Agent); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("foreign resolve = %v", err)
	}
	if err = service.DeleteCredential(t.Context(), principal, collaboration.DeleteCredentialRequest{WorkspaceID: "workspace-a", AgentAssetID: assetID, Scheme: "bearer", ExpectedRevision: status.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ResolveCredential(t.Context(), principal, recommendation.Agent); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("resolve after delete = %v", err)
	}
}

func newTestService(t *testing.T) (*collaboration.Service, identity.Principal, string) {
	service, principal, assetID, _ := newTestServiceWithMarketplace(t, testAgentCard())
	return service, principal, assetID
}

func newTestServiceWithCard(t *testing.T, card []byte) (*collaboration.Service, identity.Principal, string) {
	service, principal, assetID, _ := newTestServiceWithMarketplace(t, card)
	return service, principal, assetID
}

func newTestServiceWithMarketplace(t *testing.T, card []byte) (*collaboration.Service, identity.Principal, string, *assetlibrary.Service) {
	t.Helper()
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if assetlibrary.IsManagedRoleContent(card) {
		if err := marketplace.SetAgentModelRecommendationValidator(permissiveManagedModelValidator{}); err != nil {
			t.Fatal(err)
		}
		if err := marketplace.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
			return nil
		})); err != nil {
			t.Fatal(err)
		}
	}
	created, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "contract-reviewer", DisplayName: "契约审查 Agent", Content: card})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), principal, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	authorizer := conversationAuthorizerFunc(func(_ context.Context, got identity.Principal, workspaceID, conversationID string) error {
		if got.SubjectID != principal.SubjectID || workspaceID != "workspace-a" || conversationID != "conversation-a" {
			return collaboration.ErrForbidden
		}
		return nil
	})
	service, err := collaboration.New(collaboration.Config{Repository: collaborationtest.NewMemoryRepository(), Marketplace: marketplace, Conversations: authorizer, Cipher: passthroughCipher{}, ManagedCapabilities: &fakeManagedCapabilityValidator{}})
	if err != nil {
		t.Fatal(err)
	}
	collaboration.SetNow(service, func() time.Time { return time.Date(2026, 9, 4, 10, 0, 0, 0, time.UTC) })
	attachRoleMemory(t, service, principal)
	return service, principal, published.ID, marketplace
}

func TestUnpublishedAgentBlocksNewRecommendationButKeepsFrozenHistory(t *testing.T) {
	service, principal, assetID, marketplace := newTestServiceWithMarketplace(t, testManagedRoleContent())
	before, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "before", IdempotencyKey: "before"})
	if err != nil {
		t.Fatal(err)
	}
	asset, err := marketplace.Get(t.Context(), principal, assetID)
	if err != nil {
		t.Fatal(err)
	}
	unpublished, err := marketplace.Unpublish(t.Context(), principal, assetlibrary.LifecycleRequest{AssetID: assetID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: asset.Revision})
	if err != nil || len(unpublished.Releases) != 1 {
		t.Fatalf("unpublish=%#v err=%v", unpublished, err)
	}
	if _, _, err = service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: before.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: before.Revision}); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("confirm after unpublish error = %v", err)
	}
	if _, err = service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "after", IdempotencyKey: "after"}); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("new recommendation error = %v", err)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Recommendations) != 1 || state.Recommendations[0].Agent.ReleaseID != before.Agent.ReleaseID {
		t.Fatalf("historical state=%#v err=%v", state, err)
	}
}

func testAgentCardWithEndpoint(endpoint string) []byte {
	return []byte(strings.Replace(string(testAgentCard()), "https://agents.example.com/reviewer/rpc", endpoint, 1))
}

func testAgentCard() []byte {
	card := map[string]any{
		"name": "Contract Reviewer", "description": "Review API contracts.", "version": "1.0.0",
		"supportedInterfaces": []map[string]any{{"url": "https://agents.example.com/reviewer/rpc", "protocolBinding": "JSONRPC", "protocolVersion": "1.0"}},
		"capabilities":        map[string]any{"streaming": true}, "defaultInputModes": []string{"text/plain"}, "defaultOutputModes": []string{"text/plain"},
		"skills":               []map[string]any{{"id": "review", "name": "Review", "description": "Review a contract.", "tags": []string{"api"}}},
		"securitySchemes":      map[string]any{"bearer": map[string]any{"httpAuthSecurityScheme": map[string]any{"scheme": "Bearer"}}},
		"securityRequirements": []map[string]any{{"schemes": map[string]any{"bearer": map[string]any{"list": []string{"agent.invoke"}}}}},
	}
	value, _ := json.Marshal(card)
	return value
}

// seedHistoricalA2ARecommendation 模拟升级前已持久化的推荐，不经当前 Hub 新增入口。
func seedHistoricalA2ARecommendation(t *testing.T, service *collaboration.Service, principal identity.Principal, request collaboration.RecommendRequest) (collaboration.Recommendation, error) {
	t.Helper()
	asset, err := collaboration.GetMarketplace(service).Get(t.Context(), principal, request.AssetID)
	if err != nil {
		return collaboration.Recommendation{}, err
	}
	lock, err := collaboration.LockAgentRelease(t.Context(), service, principal, request.WorkspaceID, asset, request.ReleaseVersion)
	if err != nil {
		return collaboration.Recommendation{}, err
	}
	lock.WorkspaceID = request.WorkspaceID
	now := collaboration.Now(service).UTC()
	rec := collaboration.Recommendation{ID: "historical-" + request.IdempotencyKey, UserID: principal.SubjectID, WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, TurnID: request.TurnID, Agent: lock, Source: collaboration.RecommendationByUser, Reason: request.Reason, Status: collaboration.RecommendationPending, Revision: 1, IdempotencyKey: request.IdempotencyKey, CreatedAt: now, UpdatedAt: now}
	return collaboration.GetRepository(service).CreateRecommendation(t.Context(), rec, collaboration.Event{ID: "historical-event-" + request.IdempotencyKey, ConversationID: request.ConversationID, RecommendationID: rec.ID, TurnID: request.TurnID, Type: collaboration.EventRecommended, ActorUserID: principal.SubjectID, OccurredAt: now})
}

func TestDirectDispatchPropagatesAndClampsActionMode(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	repository := &directRepositoryStub{Repository: collaboration.GetRepository(service), values: map[string]agentconversationv1.DirectDispatchReceipt{}, digests: map[string]string{}}
	collaboration.SetRepository(service, repository)
	collaboration.SetValidateExecutionBinding(service, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	collaboration.SetInvoker(service, &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "完成"}})
	collaboration.SetResolveDirectActionMode(service, func(_ context.Context, _ identity.Principal, _, requested string) (string, error) {
		if requested == "automatic" {
			return "smart_approval", nil
		}
		return requested, nil
	})
	recommendation, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, ReleaseVersion: "1.0.0", Reason: "prepare", IdempotencyKey: "mode-prepare"})
	if err != nil {
		t.Fatal(err)
	}
	_, prepared, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1, ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}})
	if err != nil {
		t.Fatal(err)
	}
	request := collaboration.DirectDispatchRequest{
		WorkspaceID:    "workspace-a",
		ConversationID: "conversation-a",
		AgentAssetID:   assetID,
		ReleaseVersion: "1.0.0",
		SessionID:      prepared.ID,
		ActionMode:     "automatic",
		Instruction:    "查询用户数",
		IdempotencyKey: "mode-dispatch-1",
	}
	if _, err := service.DispatchDirect(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}
	if len(repository.dispatches) != 1 || repository.dispatches[0].ActionMode != "smart_approval" {
		t.Fatalf("dispatches = %#v, want ActionMode smart_approval", repository.dispatches)
	}
	request.IdempotencyKey = "mode-dispatch-invalid"
	request.ActionMode = "bogus"
	if _, err := service.DispatchDirect(t.Context(), principal, request); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("invalid action mode err = %v, want ErrInvalid", err)
	}
}
