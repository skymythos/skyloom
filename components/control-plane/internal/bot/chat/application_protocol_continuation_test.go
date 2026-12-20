package workspaceagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type protocolContinuationFixture struct {
	app       *workspaceagent.Application
	gateway   *llmgateway.Registry
	admin     context.Context
	user      context.Context
	principal identity.Principal
	first     workspaceagent.Acceptance
}

func newProtocolContinuationFixture(t *testing.T) protocolContinuationFixture {
	t.Helper()
	app, gateway, admin, principal := mainRuntimeApplication(t)
	user := identity.WithPrincipal(t.Context(), principal)
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "old-personal"}); err != nil {
		t.Fatal(err)
	}
	first, err := app.SubmitTurn(user, principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "old session", IdempotencyKey: "old-session"})
	if err != nil || first.Conversation.RuntimeID != "pi" || first.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("old Pi Responses session=%+v err=%v", first, err)
	}
	return protocolContinuationFixture{app: app, gateway: gateway, admin: admin, user: user, principal: principal, first: first}
}

func (f protocolContinuationFixture) saveProtocols(t *testing.T, protocols []runnerv1.ModelProtocol) {
	t.Helper()
	catalog, err := f.gateway.GetAdmin(f.admin, "models")
	if err != nil {
		t.Fatal(err)
	}
	model := catalog.Models["coding"]
	model.SupportedProtocols = protocols
	catalog.Models["coding"] = model
	catalog.Models["other"] = model
	if _, err = f.gateway.Save(f.admin, llmgateway.SaveRequest{Gateway: catalog, ExpectedRevision: catalog.Revision}); err != nil {
		t.Fatal(err)
	}
}

func TestExistingPiSessionKeepsProtocolWithCurrentPersonalCredential(t *testing.T) {
	for _, explicitSameModel := range []bool{false, true} {
		t.Run(map[bool]string{false: "implicit model", true: "explicit same model"}[explicitSameModel], func(t *testing.T) {
			f := newProtocolContinuationFixture(t)
			f.saveProtocols(t, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages})
			if _, err := f.gateway.SetCurrent(f.user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "new-personal", ExpectedRevision: f.first.Turn.Model.CredentialRevision}); err != nil {
				t.Fatal(err)
			}
			request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: f.first.Conversation.ID, Text: "continue", IdempotencyKey: "continue"}
			if explicitSameModel {
				request.ModelRef = &workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}
			}
			continued, err := f.app.SubmitTurn(f.user, f.principal, request)
			if err != nil || continued.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses || continued.Turn.Model.CredentialRevision <= f.first.Turn.Model.CredentialRevision || continued.Turn.Model.GatewayRevision <= f.first.Turn.Model.GatewayRevision {
				t.Fatalf("continued=%+v err=%v", continued, err)
			}
			models := f.app.ModelsForTest().(*workspaceagent.PlatformModelResolver)
			frozen, err := models.ResolvePersonal(f.user, continued.Turn.Model)
			if err != nil || frozen.APIKey != "new-personal" {
				t.Fatalf("current personal credential not frozen: %+v err=%v", frozen, err)
			}
			request.ConversationID, request.ModelRef, request.IdempotencyKey = "", nil, "new-session"
			fresh, err := f.app.SubmitTurn(f.user, f.principal, request)
			if err != nil || fresh.Turn.Model.Protocol != modelconfig.ModelProtocolAnthropicMessages {
				t.Fatalf("new session did not prefer Messages: %+v err=%v", fresh, err)
			}
		})
	}
}

func TestExistingPiSessionAllowsCrossProtocolModelSwitchAndSingleProtocolRejects(t *testing.T) {
	f := newProtocolContinuationFixture(t)
	f.saveProtocols(t, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages})
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: f.first.Conversation.ID, Text: "switch", IdempotencyKey: "switch", ModelRef: &workspaceagent.ModelRef{GatewayID: "models", Model: "other"}}
	switched, err := f.app.SubmitTurn(f.user, f.principal, request)
	if err != nil || switched.Turn.Model.LogicalModel != "other" || switched.Turn.Model.Protocol != modelconfig.ModelProtocolAnthropicMessages {
		t.Fatalf("Pi cross-protocol switch failed: %+v err=%v", switched, err)
	}
	if workspaceagent.AllowsConversationProtocolChange("codex", modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolAnthropicMessages) {
		t.Fatal("single-protocol runtime must not allow cross-protocol change")
	}
	if !workspaceagent.AllowsConversationProtocolChange("pi", modelconfig.ModelProtocolOpenAIResponses, modelconfig.ModelProtocolAnthropicMessages) {
		t.Fatal("Pi must allow cross-protocol handoff")
	}
}

func TestExistingPiSessionAllowsDifferentModelWithSameProtocol(t *testing.T) {
	f := newProtocolContinuationFixture(t)
	f.saveProtocols(t, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses})
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: f.first.Conversation.ID, Text: "switch", IdempotencyKey: "same-protocol-switch", ModelRef: &workspaceagent.ModelRef{GatewayID: "models", Model: "other"}}
	accepted, err := f.app.SubmitTurn(f.user, f.principal, request)
	if err != nil || accepted.Turn.Model.LogicalModel != "other" || accepted.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("same protocol switch rejected: %+v err=%v", accepted, err)
	}
}

type continuationMemoryProbe struct{ calls int }

func (p *continuationMemoryProbe) CreateSnapshot(context.Context, identity.Principal, personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error) {
	p.calls++
	return personalmemory.Snapshot{}, errors.New("unexpected memory side effect")
}

func TestExistingPiSessionMigratesRemovedProtocolWhileSingleProtocolRejects(t *testing.T) {
	f := newProtocolContinuationFixture(t)
	codexStart, err := f.app.SubmitTurn(f.user, f.principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", RuntimeID: "codex", Text: "codex session", IdempotencyKey: "codex-session"})
	if err != nil || codexStart.Conversation.RuntimeID != "codex" || codexStart.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("codex start=%+v err=%v", codexStart, err)
	}
	f.saveProtocols(t, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages})
	piContinued, err := f.app.SubmitTurn(f.user, f.principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: f.first.Conversation.ID, Text: "continue", IdempotencyKey: "pi-migrated-protocol"})
	if err != nil || piContinued.Turn.Model.Protocol != modelconfig.ModelProtocolAnthropicMessages {
		t.Fatalf("Pi did not migrate removed protocol: %+v err=%v", piContinued, err)
	}
	codexReq := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: codexStart.Conversation.ID, Text: "continue", IdempotencyKey: "codex-removed-protocol"}
	originalContexts := f.app.ContextsForTest()
	defer func() { (*f.app.ContextsPtrForTest()) = originalContexts }()
	probe := &continuationMemoryProbe{}
	(*f.app.ContextsPtrForTest()), _ = workspaceagent.NewContextAssembler(probe)
	if _, err := f.app.SubmitTurn(f.user, f.principal, codexReq); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("codex incompatible continuation: %v; want %v", err, workspaceagent.ErrInvalid)
	}
	if probe.calls != 0 {
		t.Fatalf("rejected continuation created %d memory snapshots", probe.calls)
	}
}

func TestFailedTurnsAndCleanContextDoNotPinStaleProtocol(t *testing.T) {
	gateway, models, admin, _ := credentialBoundaryModels(t)
	configureMainRuntimeModel(t, gateway, admin, "codex", 100000)
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "main-snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, models)
	_ = app.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	user := identity.WithPrincipal(t.Context(), principal)
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "old-personal"}); err != nil {
		t.Fatal(err)
	}
	f := protocolContinuationFixture{app: app, gateway: gateway, admin: admin, user: user, principal: principal}
	first, err := app.SubmitTurn(user, principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "first", IdempotencyKey: "first"})
	if err != nil || first.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "provider_rejected", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	f.saveProtocols(t, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages})
	afterFailure, err := app.SubmitTurn(user, principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "retry after failure", IdempotencyKey: "after-failure"})
	if err != nil || afterFailure.Turn.Model.Protocol != modelconfig.ModelProtocolAnthropicMessages {
		t.Fatalf("failed turn pinned stale protocol: %+v err=%v", afterFailure, err)
	}

	lease2, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease2, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease2.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "assistant-2", Role: "assistant", Text: "ok", CreatedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	// 清理上下文后，不再受清理前已完成轮次协议限制。
	f.saveProtocols(t, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses})
	if _, err = app.CleanContext(user, principal, workspaceagent.CleanContextRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, IdempotencyKey: "clean-for-new-protocol"}); err != nil {
		t.Fatal(err)
	}
	afterClean, err := app.SubmitTurn(user, principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "after clean", IdempotencyKey: "after-clean"})
	if err != nil || afterClean.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("clean context pinned stale protocol: %+v err=%v", afterClean, err)
	}
}

func TestPersonalProtocolLockRejectsInvalidOrIncompatibleProtocol(t *testing.T) {
	_, models, _, user := credentialBoundaryModels(t)
	if _, err := models.LockModelForProtocol(user, workspaceagent.ModelRef{}, "pi", "unknown"); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid frozen protocol accepted: %v", err)
	}
	f := newProtocolContinuationFixture(t)
	f.saveProtocols(t, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages})
	models = f.app.ModelsForTest().(*workspaceagent.PlatformModelResolver)
	if _, err := models.LockModelForProtocol(f.user, workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, "codex", runnerv1.ModelProtocolAnthropicMessages); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("CLI-incompatible frozen protocol accepted: %v", err)
	}
}
