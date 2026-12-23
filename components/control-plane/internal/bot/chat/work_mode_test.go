package workspaceagent_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestWorkModeIsFrozenOnTurnAndChangesIdempotencyDigest(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	base := workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "plan the change", IdempotencyKey: "default", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex"}
	defaultTurn, err := service.StartTurn(t.Context(), base)
	if err != nil || defaultTurn.Turn.WorkMode != workspaceagent.WorkModeDefault {
		t.Fatalf("default work mode=%q err=%v", defaultTurn.Turn.WorkMode, err)
	}
	base.IdempotencyKey = "plan"
	base.WorkMode = workspaceagent.WorkModePlan
	planTurn, err := service.StartTurn(t.Context(), base)
	if err != nil || planTurn.Turn.WorkMode != workspaceagent.WorkModePlan {
		t.Fatalf("plan work mode=%q err=%v", planTurn.Turn.WorkMode, err)
	}
	if defaultTurn.Turn.RequestSHA256 == planTurn.Turn.RequestSHA256 {
		t.Fatal("work mode was omitted from request identity")
	}
	legacy, _ := json.Marshal(struct {
		WorkspaceID      string                           `json:"workspaceId"`
		UserID           string                           `json:"userId"`
		ConversationID   string                           `json:"conversationId"`
		Text             string                           `json:"text"`
		AgentBotID       string                           `json:"agentBotId,omitempty"`
		RetryTurnID      string                           `json:"retryTurnId,omitempty"`
		RuntimeID        string                           `json:"runtimeId,omitempty"`
		ConversationType workspaceagent.ConversationType  `json:"conversationType"`
		DesignSession    *workspaceagent.DesignSession    `json:"designSession,omitempty"`
		QuestionResponse *workspaceagent.QuestionResponse `json:"questionResponse,omitempty"`
	}{"workspace-a", "user-a", "", "plan the change", "", "", "codex", workspaceagent.ConversationTypeAgentSession, nil, nil})
	legacySHA := sha256.Sum256(legacy)
	if defaultTurn.Turn.RequestSHA256 != hex.EncodeToString(legacySHA[:]) {
		t.Fatal("default work mode changed the rolling-upgrade idempotency digest")
	}
	base.IdempotencyKey = "assistant-plan"
	base.ConversationType = workspaceagent.ConversationTypeAssistantChat
	if _, err = service.StartTurn(t.Context(), base); !isErr(err, workspaceagent.ErrInvalid) {
		t.Fatalf("assistant accepted native plan mode: %v", err)
	}
}

func TestApplicationRetryInheritsFailedTurnWorkMode(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "plan", IdempotencyKey: "first", ConversationType: workspaceagent.ConversationTypeAgentSession, WorkMode: workspaceagent.WorkModePlan})
	if err != nil {
		t.Fatal(err)
	}
	lease, _ := repository.Claim(context.Background(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	lease, _, _ = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}, FailureCode: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "plan", IdempotencyKey: "retry", ConversationType: workspaceagent.ConversationTypeAgentSession, RetryTurnID: first.Turn.ID})
	if err != nil || retry.Turn.WorkMode != workspaceagent.WorkModePlan {
		t.Fatalf("retry mode=%q err=%v", retry.Turn.WorkMode, err)
	}
	repeated, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "plan", IdempotencyKey: "retry", ConversationType: workspaceagent.ConversationTypeAgentSession, RetryTurnID: first.Turn.ID})
	if err != nil || repeated.Turn.ID != retry.Turn.ID || repeated.Turn.WorkMode != workspaceagent.WorkModePlan {
		t.Fatalf("idempotent retry=%#v err=%v", repeated.Turn, err)
	}
}

func TestApplicationIdempotencyRejectsWorkModeChange(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "plan", IdempotencyKey: "same", ConversationType: workspaceagent.ConversationTypeAgentSession, WorkMode: workspaceagent.WorkModePlan}
	accepted, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil || accepted.Turn.WorkMode != workspaceagent.WorkModePlan {
		t.Fatalf("accepted=%#v err=%v", accepted.Turn, err)
	}
	request.WorkMode = workspaceagent.WorkModeDefault
	if _, err = application.SubmitTurn(t.Context(), principal, request); !isErr(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed work mode reused acceptance: %v", err)
	}
}

func isErr(got, want error) bool { return got == want }
