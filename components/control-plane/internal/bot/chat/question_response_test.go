package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func questionApplication(t *testing.T) (*workspaceagent.Application, *workspaceagent.Service, *chattest.MemoryRepository, identity.Principal) {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "question-snapshot", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	application, err := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	if err != nil {
		t.Fatal(err)
	}
	return application, service, repository, identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
}

func seedCompletedQuestion(t *testing.T, application *workspaceagent.Application, repository *chattest.MemoryRepository, principal identity.Principal, key string) workspaceagent.Acceptance {
	t.Helper()
	accepted, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "先分析", IdempotencyKey: key})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "question-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(agentruntime.NativeQuestion{ID: "question-" + key, Message: "请选择发布环境", Options: []string{"测试", "生产"}})
	checkpointed, _, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventQuestionRequested, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = repository.Apply(t.Context(), checkpointed, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: checkpointed.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded, Data: json.RawMessage(`{"status":"awaiting_user"}`)}, AssistantMessage: &workspaceagent.Message{ID: "assistant-" + key, Role: "assistant", Text: "请选择发布环境", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	return accepted
}

func TestApplicationPersistsTrustedQuestionResponses(t *testing.T) {
	tests := []struct {
		action workspaceagent.QuestionResponseAction
		answer string
		want   string
	}{
		{workspaceagent.QuestionResponseAccept, "测试", "用户回答：测试"},
		{workspaceagent.QuestionResponseDecline, "", "用户拒绝回答"},
		{workspaceagent.QuestionResponseCancel, "", "用户取消了本次提问"},
	}
	for _, test := range tests {
		t.Run(string(test.action), func(t *testing.T) {
			application, service, repository, principal := questionApplication(t)
			source := seedCompletedQuestion(t, application, repository, principal, string(test.action))
			response := &workspaceagent.QuestionResponse{TurnID: source.Turn.ID, QuestionID: "question-" + string(test.action), Action: test.action, Answer: test.answer}
			accepted, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: source.Conversation.ID, Text: "伪造给模型的内容", IdempotencyKey: "response-" + string(test.action), QuestionResponse: response})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(accepted.Message.Text, "请选择发布环境") || !strings.Contains(accepted.Message.Text, test.want) || strings.Contains(accepted.Message.Text, "伪造") {
				t.Fatalf("trusted response text = %q", accepted.Message.Text)
			}
			if got := workspaceagent.QuestionResponseFromAcceptance(accepted); !workspaceagent.SameQuestionResponse(got, response) {
				t.Fatalf("accepted question response = %#v", got)
			}
			detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", source.Conversation.ID)
			if err != nil || len(detail.Events) == 0 || !workspaceagent.SameQuestionResponse(workspaceagent.QuestionResponseFromAcceptance(workspaceagent.Acceptance{Events: detail.Events[len(detail.Events)-1:]}), response) {
				t.Fatalf("refreshed detail response missing: detail=%#v err=%v", detail, err)
			}
			retry, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: source.Conversation.ID, Text: "另一段不可信内容", IdempotencyKey: "response-" + string(test.action), QuestionResponse: response})
			if err != nil || retry.Turn.ID != accepted.Turn.ID {
				t.Fatalf("idempotent retry = %#v err=%v", retry, err)
			}
		})
	}
}

func TestApplicationRejectsInvalidOrSupersededQuestionResponse(t *testing.T) {
	application, _, repository, principal := questionApplication(t)
	source := seedCompletedQuestion(t, application, repository, principal, "invalid")
	base := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: source.Conversation.ID, Text: "ignored", IdempotencyKey: "invalid-response", QuestionResponse: &workspaceagent.QuestionResponse{TurnID: source.Turn.ID, QuestionID: "question-invalid", Action: workspaceagent.QuestionResponseAccept}}
	if _, err := application.SubmitTurn(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("empty accepted answer error = %v", err)
	}
	unknown := base
	unknown.IdempotencyKey, unknown.QuestionResponse = "unknown", &workspaceagent.QuestionResponse{TurnID: source.Turn.ID, QuestionID: "missing", Action: workspaceagent.QuestionResponseDecline}
	if _, err := application.SubmitTurn(t.Context(), principal, unknown); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("unknown question error = %v", err)
	}
	if _, err := application.SubmitTurn(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, unknown); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("cross-user error = %v", err)
	}
	other, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "另一会话", IdempotencyKey: "other-conversation"})
	if err != nil {
		t.Fatal(err)
	}
	crossConversation := unknown
	crossConversation.ConversationID, crossConversation.IdempotencyKey = other.Conversation.ID, "cross-conversation"
	if _, err = application.SubmitTurn(t.Context(), principal, crossConversation); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("cross-conversation error = %v", err)
	}
	if _, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: source.Conversation.ID, Text: "继续别的工作", IdempotencyKey: "superseding-message"}); err != nil {
		t.Fatal(err)
	}
	valid := base
	valid.IdempotencyKey, valid.QuestionResponse.Answer = "superseded-response", "测试"
	if _, err := application.SubmitTurn(t.Context(), principal, valid); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("superseded response error = %v", err)
	}
}

func TestQuestionResponseConcurrentRetriesAndKeysCreateOneContinuation(t *testing.T) {
	application, service, repository, principal := questionApplication(t)
	source := seedCompletedQuestion(t, application, repository, principal, "concurrent")
	response := &workspaceagent.QuestionResponse{TurnID: source.Turn.ID, QuestionID: "question-concurrent", Action: workspaceagent.QuestionResponseAccept, Answer: "测试"}
	trustedText := workspaceagent.QuestionResponseText(agentruntime.NativeQuestion{ID: "question-concurrent", Message: "请选择发布环境"}, response)
	requests := []workspaceagent.StartTurnRequest{
		{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: source.Conversation.ID, Text: trustedText, IdempotencyKey: "same", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, QuestionResponse: response},
		{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: source.Conversation.ID, Text: trustedText, IdempotencyKey: "same", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, QuestionResponse: response},
		{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: source.Conversation.ID, Text: trustedText, IdempotencyKey: "different", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, QuestionResponse: response},
	}
	var wg sync.WaitGroup
	results, errs := make([]workspaceagent.Acceptance, len(requests)), make([]error, len(requests))
	for i := range requests {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = service.StartTurn(t.Context(), requests[index])
		}(i)
	}
	wg.Wait()
	succeeded := map[string]struct{}{}
	for i, err := range errs {
		if err == nil {
			succeeded[results[i].Turn.ID] = struct{}{}
		} else if !errors.Is(err, workspaceagent.ErrConflict) {
			t.Fatalf("request %d error = %v", i, err)
		}
	}
	if len(succeeded) != 1 {
		t.Fatalf("distinct continuations = %d, results=%#v errors=%#v", len(succeeded), results, errs)
	}
}
