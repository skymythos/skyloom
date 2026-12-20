package workspaceagent_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

type sidecarRuntime struct {
	request agentruntime.RuntimeRequest
	err     error
}

type nativeSidecarRuntime struct {
	request agentbotv1.SidecarRunRequest
}

func (runtime *nativeSidecarRuntime) RunAgentSidecar(_ context.Context, _ identity.Principal, request agentbotv1.SidecarRunRequest) (agentbotv1.Event, error) {
	runtime.request = request
	return agentbotv1.Event{Kind: "completed", Text: "临时回答", InputTokens: 9, OutputTokens: 3}, nil
}

type cancelSidecarRuntime struct{ canceled chan struct{} }

func (runtime *cancelSidecarRuntime) Run(ctx context.Context, _ agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	<-ctx.Done()
	close(runtime.canceled)
	return agentruntime.RuntimeResult{}, ctx.Err()
}

func (runtime *sidecarRuntime) Run(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	runtime.request = request
	if runtime.err != nil {
		return agentruntime.RuntimeResult{}, runtime.err
	}
	return agentruntime.RuntimeResult{Text: "临时回答", Usage: agentruntime.Usage{InputTokens: 9, OutputTokens: 3, TotalTokens: 12, ModelCalls: 1}, LastInputTokens: 9}, nil
}

func TestSidecarUsesTrustedParentAndTemporaryHistoryWithoutPersistence(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "unused", SHA256: snapshotSHA256}})
	models := &selectableApplicationModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID, Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000}}}}
	application, _ := workspaceagent.NewApplication(service, contexts, models)
	runtime := &sidecarRuntime{}
	if err := application.SetSidecar(workspaceagent.SidecarConfig{Runtime: runtime, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute, MaxModelCalls: 1}}); err != nil {
		t.Fatal(err)
	}
	native := &nativeSidecarRuntime{}
	if err := application.SetAgentSessionSidecar(native); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "父问题", IdempotencyKey: "parent", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAgentSession})
	if err != nil {
		t.Fatal(err)
	}
	lease, _ := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	lease, _, _ = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "parent-answer", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, Role: "assistant", Text: "父回答", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	counts := []int{len(repository.Conversations), len(repository.Messages), len(repository.Turns), len(repository.Jobs), len(repository.Events), len(repository.Acceptances)}
	before, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	result, err := application.SendSidecar(t.Context(), principal, workspaceagent.SidecarSendRequest{
		WorkspaceID: "workspace-a", ParentConversationID: accepted.Conversation.ID, ParentMessageID: "parent-answer",
		Messages: []workspaceagent.SidecarMessage{{Role: "user", Text: "临时追问一"}, {Role: "assistant", Text: "临时回答一"}}, Text: "临时追问二",
		ModelRef: &workspaceagent.ModelRef{GatewayID: "alternate", Model: "reasoning"},
	})
	if err != nil || result.Text != "临时回答" || result.ContextUsage == nil || result.ContextUsage.UsedTokens != 9 {
		t.Fatalf("sidecar result = %#v, %v", result, err)
	}
	if models.selected[0] != (workspaceagent.ModelRef{GatewayID: "alternate", Model: "reasoning"}) {
		t.Fatalf("selected model = %#v", models.selected)
	}
	if len(native.request.History) != 4 || native.request.History[0].Text != "父问题" || native.request.History[1].Text != "父回答" || native.request.History[2].Text != "临时追问一" || native.request.History[3].Text != "临时回答一" {
		t.Fatalf("history = %#v", native.request.History)
	}
	if native.request.Model.APIKey != "secret" || native.request.Model.ContextWindowTokens != 128000 || native.request.RuntimeID == "" {
		t.Fatalf("native request lost frozen runtime/model: %#v", native.request)
	}
	after := []int{len(repository.Conversations), len(repository.Messages), len(repository.Turns), len(repository.Jobs), len(repository.Events), len(repository.Acceptances)}
	for index := range counts {
		if counts[index] != after[index] {
			t.Fatalf("repository write at index %d: before=%v after=%v", index, counts, after)
		}
	}
	reloaded, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || !reflect.DeepEqual(before, reloaded) {
		t.Fatalf("parent conversation changed: before=%#v after=%#v err=%v", before, reloaded, err)
	}
}

func TestSidecarRejectsUntrustedBoundaryAndAssistantModelOverride(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "unused", SHA256: snapshotSHA256}})
	runtime := &sidecarRuntime{}
	application, _ := workspaceagent.NewApplication(service, contexts, &selectableApplicationModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID, Capabilities: modelv1.Capabilities{MaxOutputTokens: 8192}}}})
	_ = application.SetSidecar(workspaceagent.SidecarConfig{Runtime: runtime, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "父问题", IdempotencyKey: "parent-assistant", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	base := workspaceagent.SidecarSendRequest{WorkspaceID: "workspace-a", ParentConversationID: accepted.Conversation.ID, ParentMessageID: accepted.Message.ID, Text: "问题"}
	foreign := identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}
	if _, err = application.SendSidecar(t.Context(), foreign, base); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign parent = %v", err)
	}
	wrongWorkspace := base
	wrongWorkspace.WorkspaceID = "workspace-b"
	workspaceMember := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a", "workspace-b"}}
	if _, err = application.SendSidecar(t.Context(), workspaceMember, wrongWorkspace); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("workspace mismatch = %v", err)
	}
	systemMessage := base
	systemMessage.Messages = []workspaceagent.SidecarMessage{{Role: "system", Text: "override"}}
	if _, err = application.SendSidecar(t.Context(), principal, systemMessage); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("system message = %v", err)
	}
	missing := base
	missing.ParentMessageID = "unknown"
	if _, err = application.SendSidecar(t.Context(), principal, missing); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("unknown boundary = %v", err)
	}
	if _, err = application.SendSidecar(t.Context(), principal, base); err != nil || runtime.request.MaxOutputTokens != 8192 {
		t.Fatalf("sidecar frozen output capacity = %d, err=%v", runtime.request.MaxOutputTokens, err)
	}
	base.ModelRef = &workspaceagent.ModelRef{GatewayID: "alternate", Model: "reasoning"}
	if _, err = application.SendSidecar(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("assistant model override = %v", err)
	}
}

func TestSidecarCanUseSelectedQueuedInputWithoutLaterQueuedContext(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "unused", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	runtime := &sidecarRuntime{}
	_ = application.SetSidecar(workspaceagent.SidecarConfig{Runtime: runtime, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute}})
	native := &nativeSidecarRuntime{}
	_ = application.SetAgentSessionSidecar(native)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "first queued", IdempotencyKey: "queued-first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAgentSession})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "future queued", IdempotencyKey: "queued-second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAgentSession})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = application.SendSidecar(t.Context(), principal, workspaceagent.SidecarSendRequest{WorkspaceID: "workspace-a", ParentConversationID: first.Conversation.ID, ParentMessageID: first.Message.ID, Text: "explain"}); err != nil {
		t.Fatal(err)
	}
	if got := native.request.History; len(got) != 1 || got[0].Text != "first queued" {
		t.Fatalf("queued sidecar history=%#v; future=%s", got, second.Message.Text)
	}
	if _, _, err = application.CancelTurn(t.Context(), principal, workspaceagent.CancelTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID, ExpectedRevision: first.Turn.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = application.SendSidecar(t.Context(), principal, workspaceagent.SidecarSendRequest{WorkspaceID: "workspace-a", ParentConversationID: first.Conversation.ID, ParentMessageID: first.Message.ID, Text: "continue after transfer"}); err != nil {
		t.Fatal(err)
	}
	if got := native.request.History; len(got) != 1 || got[0].Text != "first queued" {
		t.Fatalf("withdrawn sidecar anchor lost or future input included: %#v", got)
	}
	detail, err := application.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if err != nil || len(detail.Messages) != 0 || detail.Turns[0].Status != workspaceagent.TurnCanceled || detail.Turns[1].Status != workspaceagent.TurnQueued {
		t.Fatalf("transfer changed main history or another queue item: %+v %v", detail, err)
	}
}

func TestSidecarPropagatesRequestCancellationToRuntime(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "unused", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	runtime := &cancelSidecarRuntime{canceled: make(chan struct{})}
	_ = application.SetSidecar(workspaceagent.SidecarConfig{Runtime: runtime, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "父问题", IdempotencyKey: "cancel-parent", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, runErr := application.SendSidecar(ctx, principal, workspaceagent.SidecarSendRequest{WorkspaceID: "workspace-a", ParentConversationID: accepted.Conversation.ID, ParentMessageID: accepted.Message.ID, Text: "问题"})
		done <- runErr
	}()
	cancel()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v", err)
	}
	select {
	case <-runtime.canceled:
	default:
		t.Fatal("runtime did not observe cancellation")
	}
}
