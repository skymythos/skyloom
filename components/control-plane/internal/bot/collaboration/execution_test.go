package collaboration_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	collaborationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/collaborationtest"
)

func TestManagedExecutionAppendFailureKeepsCompletedResult(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	collaboration.SetInvoker(service, &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "review complete"}})
	recommendation, _ := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "append-failure"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	result, err := service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", Instruction: "review"})
	if err != nil || result.Status != collaboration.SessionReady || result.Text != "review complete" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Events) == 0 {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	var data map[string]string
	if err = json.Unmarshal(state.Events[len(state.Events)-1].Data, &data); err != nil || data["memoryStatus"] != collaboration.MemoryStatusNotCollected {
		t.Fatalf("done data=%s err=%v", state.Events[len(state.Events)-1].Data, err)
	}
}

func TestA2AAppendFailureRetainsLegacyFailure(t *testing.T) {
	service, principal, assetID := newTestService(t)
	collaboration.SetRoleMemory(service, nil)
	collaboration.SetInvoker(service, &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "review complete"}})
	recommendation, _ := seedHistoricalA2ARecommendation(t, service, principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "a2a-append-failure"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	if _, err := service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", Instruction: "review"}); !errors.Is(err, collaboration.ErrMemoryUnavailable) {
		t.Fatalf("A2A append error=%v", err)
	}
}

type fakeInvoker struct {
	input collaboration.InvokeInput
	lock  collaboration.AgentLock
	value collaboration.InvokeOutput
	err   error
	calls int
}

func (invoker *fakeInvoker) Invoke(_ context.Context, _ identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	invoker.calls++
	invoker.lock, invoker.input = lock, input
	return invoker.value, invoker.err
}

type fakeAsyncInvoker struct {
	start      collaboration.InvokeOutput
	pollValue  collaboration.InvokeOutput
	startErr   error
	pollErr    error
	startCalls int
	pollCalls  int
	input      collaboration.InvokeInput
}

type fakeManagedCapabilityValidator struct {
	workspaceID string
	references  []assetlibrary.ManagedCapabilityReference
	err         error
}

type managedCapabilityValidatorFunc func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error

func (validate managedCapabilityValidatorFunc) ValidateManagedRoleCapabilities(ctx context.Context, principal identity.Principal, workspaceID string, references []assetlibrary.ManagedCapabilityReference) error {
	return validate(ctx, principal, workspaceID, references)
}

func (validator *fakeManagedCapabilityValidator) ValidateManagedRoleCapabilities(_ context.Context, _ identity.Principal, workspaceID string, references []assetlibrary.ManagedCapabilityReference) error {
	validator.workspaceID = workspaceID
	validator.references = append([]assetlibrary.ManagedCapabilityReference(nil), references...)
	return validator.err
}

func (invoker *fakeAsyncInvoker) Invoke(_ context.Context, _ identity.Principal, _ collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	invoker.startCalls++
	invoker.input = input
	return invoker.start, invoker.startErr
}

func (invoker *fakeAsyncInvoker) Poll(_ context.Context, _ identity.Principal, _ collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	invoker.pollCalls++
	invoker.input = input
	return invoker.pollValue, invoker.pollErr
}

func TestDelegateUsesOnlyConfirmedSessionAndNamespacedMemory(t *testing.T) {
	service, principal, assetID := newTestService(t)
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "No breaking changes.", RemoteContextID: "remote-context", RemoteTaskID: "remote-task"}}
	collaboration.SetInvoker(service, invoker)
	recommendation, _ := seedHistoricalA2ARecommendation(t, service, principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "delegate"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})

	result, err := service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", Instruction: "Review the OpenAPI diff"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != collaboration.SessionReady || result.Text != "No breaking changes." || invoker.lock.ReleaseID != session.Agent.ReleaseID || invoker.input.Memory == nil {
		t.Fatalf("result=%#v input=%#v lock=%#v", result, invoker.input, invoker.lock)
	}
	state, _ := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if len(state.Events) < 4 || state.Events[2].Type != collaboration.EventInvocationStarted || state.Events[len(state.Events)-1].Type != collaboration.EventInvocationDone || state.Sessions[0].RemoteTaskID != "remote-task" {
		t.Fatalf("state = %#v", state)
	}
}

func TestDelegateFailsClosedWithoutSandboxMemoryOrOnConcurrentUse(t *testing.T) {
	service, principal, assetID := newTestService(t)
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "done"}}
	collaboration.SetInvoker(service, invoker)
	collaboration.SetRoleMemory(service, nil)
	recommendation, _ := seedHistoricalA2ARecommendation(t, service, principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "memory"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	if _, err := service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", Instruction: "review"}); !errors.Is(err, collaboration.ErrMemoryUnavailable) {
		t.Fatalf("memory error = %v", err)
	}
	if invoker.input.InvocationID != "" {
		t.Fatal("remote Agent was called before memory namespace was available")
	}
}

func TestManagedExecutionPersistsWorkingAndPollsTheSameInvocation(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	invoker := &fakeAsyncInvoker{start: collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: "execution-a"}, pollValue: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "review complete", ExecutionID: "execution-a"}}
	collaboration.SetInvoker(service, invoker)
	recommendation, _ := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "async"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	request := collaboration.InvocationRequest{InvocationID: "invoke-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", Instruction: "review"}
	working, err := service.Delegate(t.Context(), principal, request)
	if err != nil || working.Status != collaboration.SessionWorking || working.ExecutionID != "execution-a" || invoker.startCalls != 1 || invoker.pollCalls != 0 {
		t.Fatalf("start = %#v calls=%d/%d err=%v", working, invoker.startCalls, invoker.pollCalls, err)
	}
	done, err := service.Delegate(t.Context(), principal, request)
	if err != nil || done.Status != collaboration.SessionReady || done.Text != "review complete" || done.ExecutionID != "execution-a" || invoker.startCalls != 1 || invoker.pollCalls != 1 {
		t.Fatalf("same-invocation poll = %#v calls=%d/%d err=%v", done, invoker.startCalls, invoker.pollCalls, err)
	}
	cached, err := service.Poll(t.Context(), principal, request)
	if err != nil || cached.Text != "review complete" || invoker.pollCalls != 1 {
		t.Fatalf("terminal poll = %#v calls=%d err=%v", cached, invoker.pollCalls, err)
	}
	foreign := request
	foreign.ConversationID = "conversation-b"
	if _, err = service.Poll(t.Context(), principal, foreign); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("cross-conversation poll = %v", err)
	}
}

func TestManagedExecutionUnavailableKeepsWorkingAndRetriesSameInvocation(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	invoker := &fakeAsyncInvoker{startErr: collaboration.ErrExecutionUnavailable}
	collaboration.SetInvoker(service, invoker)
	recommendation, _ := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "retryable"})
	_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	request := collaboration.InvocationRequest{InvocationID: "invoke-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", Instruction: "review"}
	working, err := service.Delegate(t.Context(), principal, request)
	if !errors.Is(err, collaboration.ErrExecutionUnavailable) || working.Status != collaboration.SessionWorking || working.ExecutionID != "" || invoker.startCalls != 1 {
		t.Fatalf("unavailable start = %#v calls=%d err=%v", working, invoker.startCalls, err)
	}
	state, _ := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if state.Sessions[0].Status != collaboration.SessionWorking || state.Sessions[0].LastFailureCode != "" {
		t.Fatalf("unavailable start persisted terminal state: %#v", state.Sessions[0])
	}
	invoker.startErr, invoker.start = nil, collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: "execution-a"}
	retry := request
	retry.TurnID = "later-turn-must-not-replace-original"
	working, err = service.Delegate(t.Context(), principal, retry)
	if err != nil || working.Status != collaboration.SessionWorking || working.ExecutionID != "execution-a" || invoker.startCalls != 2 || invoker.input.TurnID != request.TurnID {
		t.Fatalf("recovered start = %#v calls=%d err=%v", working, invoker.startCalls, err)
	}
	invoker.pollErr = collaboration.ErrExecutionUnavailable
	working, err = service.Poll(t.Context(), principal, retry)
	if !errors.Is(err, collaboration.ErrExecutionUnavailable) || working.Status != collaboration.SessionWorking || working.ExecutionID != "execution-a" || invoker.pollCalls != 1 {
		t.Fatalf("unavailable poll = %#v calls=%d err=%v", working, invoker.pollCalls, err)
	}
	invoker.pollErr, invoker.pollValue = nil, collaboration.InvokeOutput{Status: collaboration.SessionReady, ExecutionID: "execution-a", Text: "done"}
	done, err := service.Poll(t.Context(), principal, retry)
	if err != nil || done.Status != collaboration.SessionReady || done.Text != "done" || invoker.pollCalls != 2 {
		t.Fatalf("recovered poll = %#v calls=%d err=%v", done, invoker.pollCalls, err)
	}
}

func TestCancelDirectConvergesEmptyExecutionSession(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	collaboration.SetInvoker(service, &fakeAsyncInvoker{startErr: collaboration.ErrExecutionUnavailable})
	recommendation, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "cancel-direct-empty"})
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-empty", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-empty", Instruction: "review"})
	if !errors.Is(err, collaboration.ErrExecutionUnavailable) {
		t.Fatalf("expected ErrExecutionUnavailable on failed start, got %v", err)
	}
	if err = service.CancelDirect(t.Context(), principal, "workspace-a", "conversation-a", "turn-empty"); err != nil {
		t.Fatalf("CancelDirect on empty executionId failed: %v", err)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].Status != collaboration.SessionReady {
		t.Fatalf("converged state = %#v err=%v", state.Sessions, err)
	}
}

func TestA2AWorkingInvocationRemainsConflictedAndCannotPoll(t *testing.T) {
	for _, test := range []struct {
		name       string
		legacyKind bool
	}{{name: "explicit A2A"}, {name: "historical empty kind", legacyKind: true}} {
		t.Run(test.name, func(t *testing.T) {
			service, principal, assetID := newTestService(t)
			invoker := &fakeAsyncInvoker{start: collaboration.InvokeOutput{Status: collaboration.SessionWorking, ExecutionID: "external-working"}}
			collaboration.SetInvoker(service, invoker)
			recommendation, _ := seedHistoricalA2ARecommendation(t, service, principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "review", IdempotencyKey: "a2a-working"})
			_, session, _ := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1})
			if test.legacyKind {
				persisted, err := collaboration.GetRepository(service).GetSession(t.Context(), session.ID)
				if err != nil {
					t.Fatal(err)
				}
				persisted.Agent.ExecutionKind = ""
				expectedRevision := persisted.Revision
				persisted.Revision++
				if _, err = collaboration.GetRepository(service).UpdateSession(t.Context(), persisted, expectedRevision, collaboration.Event{ID: "legacy-kind", ConversationID: persisted.ConversationID, SessionID: persisted.ID}); err != nil {
					t.Fatal(err)
				}
			}
			request := collaboration.InvocationRequest{InvocationID: "invoke-a", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-a", Instruction: "review"}
			working, err := service.Delegate(t.Context(), principal, request)
			if err != nil || working.Status != collaboration.SessionWorking || invoker.startCalls != 1 {
				t.Fatalf("initial A2A invocation = %#v calls=%d err=%v", working, invoker.startCalls, err)
			}
			if _, err = service.Delegate(t.Context(), principal, request); !errors.Is(err, collaboration.ErrConflict) {
				t.Fatalf("repeated working A2A invocation = %v, want conflict", err)
			}
			if _, err = service.Poll(t.Context(), principal, request); !errors.Is(err, collaboration.ErrInvalid) {
				t.Fatalf("A2A poll = %v, want invalid", err)
			}
			if invoker.startCalls != 1 || invoker.pollCalls != 0 {
				t.Fatalf("A2A working invocation was re-dispatched or polled: start=%d poll=%d", invoker.startCalls, invoker.pollCalls)
			}
		})
	}
}

func newManagedExecutionTestService(t *testing.T) (*collaboration.Service, identity.Principal, string) {
	t.Helper()
	principal := identity.Principal{SubjectID: "user-a", Status: identity.UserActive, WorkspaceIDs: []string{"workspace-a"}}
	marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err = marketplace.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err = marketplace.SetAgentModelRecommendationValidator(permissiveManagedModelValidator{}); err != nil {
		t.Fatal(err)
	}
	created, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "managed-reviewer", DisplayName: "Managed Reviewer", Content: testManagedRoleContent()})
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
	service, err := collaboration.New(collaboration.Config{Repository: collaborationtest.NewMemoryRepository(), Marketplace: marketplace, Conversations: authorizer, Cipher: passthroughCipher{}, ManagedCapabilities: &fakeManagedCapabilityValidator{}, ResolveModelExecutionBinding: func(_ context.Context, _ identity.Principal, _ string, model assetlibrary.ManagedModelRecommendation) (collaboration.ExecutionBinding, error) {
		return collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: model.GatewayID, Model: model.Model}, nil
	}, ValidateExecutionBinding: func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	attachRoleMemory(t, service, principal)
	return service, principal, published.ID
}

type permissiveManagedModelValidator struct{}

func (permissiveManagedModelValidator) ValidateManagedRoleModel(context.Context, identity.Principal, assetlibrary.ManagedModelRecommendation, string) error {
	return nil
}

func testManagedRoleContent() []byte {
	return []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"managed-reviewer","description":"Reviews a requested change.","version":"1.0.0","instructions":"Review the requested change.","defaultModel":{"gatewayId":"gateway","model":"model"}}`)
}

func TestLegacyAgentLockWithoutExecutionKindKeepsA2AConfiguration(t *testing.T) {
	if !collaboration.UsesA2AConfiguration(collaboration.AgentLock{}) {
		t.Fatal("historical empty execution kind must retain A2A configuration behavior")
	}
	if collaboration.UsesA2AConfiguration(collaboration.AgentLock{ExecutionKind: assetlibrary.AgentExecutionManagedRole}) {
		t.Fatal("managed role must not use A2A endpoint configuration")
	}
}

func TestManagedLockIsRevalidatedBeforeDelegateAndPoll(t *testing.T) {
	service, principal, _ := newTestService(t)
	validator := &fakeManagedCapabilityValidator{}
	collaboration.SetManagedCapabilities(service, validator)
	session := collaboration.Session{WorkspaceID: "workspace-a", Agent: collaboration.AgentLock{ExecutionKind: assetlibrary.AgentExecutionManagedRole, ManagedRole: &assetlibrary.ManagedRoleSpec{CapabilityRefs: []assetlibrary.ManagedCapabilityReference{{Kind: "skill", Name: "review", Version: "1.0.0", Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}}}
	if err := collaboration.ValidateManagedLock(t.Context(), service, principal, session); err != nil || validator.workspaceID != "workspace-a" || len(validator.references) != 1 {
		t.Fatalf("managed validation workspace=%q refs=%#v err=%v", validator.workspaceID, validator.references, err)
	}
	validator.err = errors.New("release no longer visible")
	if err := collaboration.ValidateManagedLock(t.Context(), service, principal, session); !errors.Is(err, collaboration.ErrAgentUnavailable) {
		t.Fatalf("revoked managed release error = %v", err)
	}
}

type managedMemoryFixture struct {
	owner    string
	sessions collaboration.Repository
}

func (f managedMemoryFixture) AuthorizeRoleMemory(_ context.Context, p identity.Principal, _ rolememory.Action, scope rolememory.Scope) error {
	if p.SubjectID != f.owner || scope.Audience.Kind != rolememory.AudienceUser || scope.Audience.ID != f.owner {
		return rolememory.ErrForbidden
	}
	return nil
}
func (f managedMemoryFixture) AuthorizeInvocation(ctx context.Context, p identity.Principal, _ rolememory.Action, claim rolememory.InvocationClaim) error {
	s, err := f.sessions.GetSession(ctx, collaboration.SessionHint(ctx))
	if err != nil {
		return err
	}
	if s.UserID != p.SubjectID || s.LastInvocationID != claim.InvocationID || s.MemoryIntent == nil || s.MemoryIntent.Frame != claim.Frame {
		return rolememory.ErrForbidden
	}
	return nil
}
func (f managedMemoryFixture) ResolveConversationScope(_ context.Context, p identity.Principal, ws, conv string) (collaboration.ConversationScope, error) {
	if p.SubjectID != f.owner {
		return collaboration.ConversationScope{}, collaboration.ErrForbidden
	}
	return collaboration.ConversationScope{OwnerUserID: f.owner, WorkspaceID: ws, ConversationID: conv, Audience: collaboration.ConversationAudienceOwnerPrivate}, nil
}
func (f managedMemoryFixture) AuthorizeRoleOutput(_ context.Context, p identity.Principal, s collaboration.Session) error {
	if p.SubjectID != f.owner || s.UserID != f.owner {
		return rolememory.ErrForbidden
	}
	return nil
}

func attachRoleMemory(t *testing.T, service *collaboration.Service, principal identity.Principal) {
	t.Helper()
	fixture := managedMemoryFixture{owner: principal.SubjectID, sessions: collaboration.GetRepository(service)}
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	native, err := projectmemory.NewStoreBackend(memstore.New(), func(_ context.Context, _ string, op func() error) error { mu.Lock(); defer mu.Unlock(); return op() })
	if err != nil {
		t.Fatal(err)
	}
	store, err := rolememory.Open(rolememory.Config{Backend: native, Records: backend, Authorizer: fixture, InvocationAuthorizer: fixture, Invocations: collaboration.NewRoleMemoryAuthorityUnchecked(collaboration.RoleMemoryAuthorityConfig{Sessions: collaboration.GetRepository(service)})})
	if err != nil {
		t.Fatal(err)
	}
	collaboration.SetRoleMemory(service, store)
	collaboration.SetConversationScopes(service, fixture)
	collaboration.SetRoleOutput(service, fixture)
}
