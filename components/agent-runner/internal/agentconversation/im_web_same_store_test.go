package agentconversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"google.golang.org/grpc/metadata"
)

// localRunner 只把回合写进当前 SQLite。它不访问模型或 IM 供应商。
type localRunner struct {
	hold chan struct{}
}

func (runner localRunner) Run(ctx context.Context, request native.RunRequest, emit func(native.Event) error) error {
	if request.TurnID == "turn-web" || request.Prompt == "Web 续聊" {
		select {
		case <-runner.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: "fixture-reply-" + request.TurnID})
}

func (localRunner) Permission(context.Context, native.PermissionResponse) error { return nil }

func TestIMAndWebUseTheSameSQLiteConversation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	hold := make(chan struct{})
	server, err := NewServer(t.Context(), store, 7, localRunner{hold: hold})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	call := func(request api.Request) api.Response {
		t.Helper()
		response, callErr := server.Call(ctx, &request)
		if callErr != nil || response.Error != "" {
			t.Fatalf("%s: %v %s", request.Operation, callErr, response.Error)
		}
		return *response
	}
	accept := func(id, key, text string, create bool) api.Accept {
		now := time.Now().UTC()
		return api.Accept{
			CreateConversation: create,
			Conversation:       api.Conversation{ID: "shared-conv", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "IM 与 Web", RuntimeID: "codex", ActionMode: "automatic", ActionModeRevision: 1, AgentBotID: "assistant", CreatedAt: now, UpdatedAt: now},
			Message:            api.Message{ID: id + "-message", ConversationID: "shared-conv", TurnID: id, Role: "user", Text: text, CreatedAt: now},
			Turn:               api.Turn{ID: id, ConversationID: "shared-conv", WorkspaceID: "workspace", UserID: "owner", MessageID: id + "-message", RequestSHA256: digest(id + text), Model: json.RawMessage(`{"modelId":"fixture"}`), CreatedAt: now},
			Job:                json.RawMessage(`{}`),
			InitialEvent:       api.Event{Type: "turn.accepted", Data: json.RawMessage(`{"status":"queued"}`)},
		}
	}
	nativeRequest := func(id, text string) *native.RunRequest {
		return &native.RunRequest{WorkspaceID: "workspace", ConversationID: "shared-conv", TurnID: id, RuntimeID: "codex", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", ModelID: "fixture"}, Prompt: text, ActionMode: "automatic", TimeoutSeconds: 10}
	}
	im := accept("turn-im", "im-message-1", "来自 IM 的需求", true)
	call(api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "im-message-1", Accept: &im, Native: nativeRequest("turn-im", im.Message.Text)})
	waitDetail := func(turn, status string) api.Detail {
		t.Helper()
		var out api.Detail
		testConvPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
			var detail api.Detail
			if json.Unmarshal(call(api.Request{Operation: "get", WorkspaceID: "workspace", ConversationID: "shared-conv"}).Data, &detail) != nil {
				t.Fatal("decode detail")
			}
			for _, item := range detail.Turns {
				if item.ID == turn && item.Status == status {
					out = detail
					return true
				}
			}
			return false
		}, func() {
			t.Fatalf("turn %s did not reach %s", turn, status)
		})
		return out
	}
	first := waitDetail("turn-im", "succeeded")
	var listed []api.Conversation
	if json.Unmarshal(call(api.Request{Operation: "list", WorkspaceID: "workspace"}).Data, &listed) != nil || len(listed) != 1 || listed[0].ID != "shared-conv" {
		t.Fatalf("web list = %+v", listed)
	}
	if len(first.Messages) != 2 || first.Messages[0].Text != "来自 IM 的需求" || first.Messages[1].Text != "fixture-reply-turn-im" {
		t.Fatalf("web detail = %+v", first.Messages)
	}
	replay := im
	replay.Message.Text = "另一个 Bot 改写了同一条回调"
	replay.Turn.RequestSHA256 = digest("turn-im" + replay.Message.Text)
	if response, callErr := server.Call(ctx, &api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "im-message-1", Accept: &replay, Native: nativeRequest("turn-im", replay.Message.Text)}); callErr != nil || response.Error == "" {
		t.Fatalf("cross-bot rewrite accepted: %v %+v", callErr, response)
	}
	same := im
	call(api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "im-message-1", Accept: &same, Native: nativeRequest("turn-im", same.Message.Text)})
	afterReplay := waitDetail("turn-im", "succeeded")
	if len(afterReplay.Messages) != 2 {
		t.Fatalf("duplicate callback wrote another message: %+v", afterReplay.Messages)
	}
	web := accept("turn-web", "web-continue", "Web 续聊", false)
	call(api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "web-continue", Accept: &web, Native: nativeRequest("turn-web", web.Message.Text)})
	running := waitDetail("turn-web", "running")
	var webTurn api.Turn
	for _, item := range running.Turns {
		if item.ID == "turn-web" {
			webTurn = item
		}
	}
	createdRaw, _ := json.Marshal(uq.CreateRequest{QuestionID: "approval-1", IdempotencyKey: "approval-create", WorkspaceID: "workspace", ConversationID: "shared-conv", TurnID: "turn-web", Message: "是否继续", Schema: questionSchema, WaitOwnerInstance: "runner"})
	var question uq.Question
	if json.Unmarshal(call(api.Request{Operation: "question.create", WorkspaceID: "workspace", ConversationID: "shared-conv", Value: createdRaw}).Data, &question) != nil || question.TurnID != "turn-web" {
		t.Fatalf("question = %+v", question)
	}
	answer, _ := json.Marshal(uq.RespondRequest{QuestionID: question.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"b"}`), ExpectedRevision: question.Revision, IdempotencyKey: "approval-answer"})
	if json.Unmarshal(call(api.Request{Operation: "question.respond", WorkspaceID: "workspace", ConversationID: "shared-conv", Value: answer}).Data, &question) != nil || question.State != uq.StateAnswered || question.Revision != 2 {
		t.Fatalf("web answer = %+v", question)
	}
	var again uq.Question
	if json.Unmarshal(call(api.Request{Operation: "question.respond", WorkspaceID: "workspace", ConversationID: "shared-conv", Value: answer}).Data, &again) != nil || again.Revision != question.Revision || string(again.Answers) != string(question.Answers) {
		t.Fatalf("cross-bot replay changed the answer: %+v", again)
	}
	other, _ := json.Marshal(uq.RespondRequest{QuestionID: question.ID, Action: uq.ActionDecline, ExpectedRevision: question.Revision, IdempotencyKey: "bot-b-decline"})
	if response, callErr := server.Call(ctx, &api.Request{Operation: "question.respond", WorkspaceID: "workspace", ConversationID: "shared-conv", Value: other}); callErr != nil || response.Error == "" {
		t.Fatalf("second bot overwrote the approval: %v %+v", callErr, response)
	}
	pendingRaw, _ := json.Marshal(uq.CreateRequest{QuestionID: "approval-2", IdempotencyKey: "approval-create-2", WorkspaceID: "workspace", ConversationID: "shared-conv", TurnID: "turn-web", Message: "等待取消", Schema: questionSchema, WaitOwnerInstance: "runner"})
	var pending uq.Question
	if json.Unmarshal(call(api.Request{Operation: "question.create", WorkspaceID: "workspace", ConversationID: "shared-conv", Value: pendingRaw}).Data, &pending) != nil {
		t.Fatal("pending question")
	}
	call(api.Request{Operation: "cancel", WorkspaceID: "workspace", ConversationID: "shared-conv", TurnID: "turn-web", ExpectedRevision: webTurn.Revision})
	if err = server.WaitTurnStopped(t.Context(), "turn-web"); err != nil {
		t.Fatal(err)
	}
	canceled := waitDetail("turn-web", "canceled")
	foundPending := false
	for _, item := range canceled.Questions {
		if item.ID == "approval-1" && item.State != uq.StateAnswered {
			t.Fatalf("answered approval changed after cancel: %+v", item)
		}
		if item.ID == pending.ID {
			foundPending = true
			if item.WaitState != uq.WaitInterrupted {
				t.Fatalf("cancel did not reach the same question: %+v", item)
			}
		}
	}
	if !foundPending || canceled.Conversation.ID != first.Conversation.ID {
		t.Fatalf("canceled detail lost the shared conversation: %+v", canceled)
	}
}
