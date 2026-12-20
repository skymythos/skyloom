package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type questionChatStub struct {
	ChatService
	questions []userquestionv1.Question
	respond   userquestionv1.RespondRequest
	deliver   workspaceagent.DeliverUserQuestionRequest
}

func (s *questionChatStub) ListUserQuestions(_ context.Context, _ iam.Principal, workspaceID, conversationID string) ([]userquestionv1.Question, error) {
	if workspaceID != "w" || conversationID != "conversation" {
		return nil, workspaceagent.ErrNotFound
	}
	return s.questions, nil
}

func (s *questionChatStub) RespondUserQuestion(_ context.Context, _ iam.Principal, workspaceID, conversationID string, request userquestionv1.RespondRequest) (userquestionv1.Question, error) {
	if workspaceID != "w" || conversationID != "conversation" {
		return userquestionv1.Question{}, workspaceagent.ErrNotFound
	}
	s.respond = request
	return s.questions[0], nil
}

func (s *questionChatStub) DeliverUserQuestion(_ context.Context, _ iam.Principal, request workspaceagent.DeliverUserQuestionRequest) (userquestionv1.Question, error) {
	s.deliver = request
	return s.questions[0], nil
}

func TestUserQuestionHTTPCommandsKeepAnswerOffChatSend(t *testing.T) {
	question := userquestionv1.Question{ID: "question", UserID: "user-1", WorkspaceID: "w", ConversationID: "conversation", TurnID: "turn", Message: "Choose", Schema: json.RawMessage(`{"type":"object","properties":{"choice":{"type":"string"}}}`), State: userquestionv1.StatePending, WaitState: userquestionv1.WaitWaiting, DeliveryState: userquestionv1.DeliveryPending, Revision: 3, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)}
	chat := &questionChatStub{questions: []userquestionv1.Question{question}}
	handler := New(Services{Chat: chat})

	list := authenticatedRequest(http.MethodGet, "/api/v1/chat/question-list?workspaceId=w&conversationId=conversation", nil)
	listed := httptest.NewRecorder()
	handler.ServeHTTP(listed, list)
	if listed.Code != http.StatusOK || !json.Valid(listed.Body.Bytes()) {
		t.Fatalf("list status = %d, body = %s", listed.Code, listed.Body.String())
	}

	respond := authenticatedRequest(http.MethodPost, "/api/v1/chat/question-respond", []byte(`{"workspaceId":"w","conversationId":"conversation","questionId":"question","action":"accept","answers":{"choice":"a"},"expectedRevision":3}`))
	respond.Header.Set("Idempotency-Key", "answer-once")
	responded := httptest.NewRecorder()
	handler.ServeHTTP(responded, respond)
	if responded.Code != http.StatusOK || chat.respond.IdempotencyKey != "answer-once" || string(chat.respond.Answers) != `{"choice":"a"}` {
		t.Fatalf("respond status = %d, request = %#v, body = %s", responded.Code, chat.respond, responded.Body.String())
	}

	deliver := authenticatedRequest(http.MethodPost, "/api/v1/chat/question-deliver", []byte(`{"workspaceId":"w","conversationId":"conversation","questionId":"question","expectedRevision":3}`))
	deliver.Header.Set("Idempotency-Key", "deliver-once")
	delivered := httptest.NewRecorder()
	handler.ServeHTTP(delivered, deliver)
	if delivered.Code != http.StatusAccepted || chat.deliver.IdempotencyKey != "deliver-once" || chat.deliver.QuestionID != "question" {
		t.Fatalf("deliver status = %d, request = %#v, body = %s", delivered.Code, chat.deliver, delivered.Body.String())
	}
}

func TestUserQuestionRespondRequiresIdempotencyKey(t *testing.T) {
	handler := New(Services{Chat: &questionChatStub{}})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/question-respond", []byte(`{"workspaceId":"w","conversationId":"conversation","questionId":"question","action":"decline","expectedRevision":1}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}
