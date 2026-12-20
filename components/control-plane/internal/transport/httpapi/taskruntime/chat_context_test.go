package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type contextChatStub struct {
	chatFilesStub
	clean    workspaceagent.CleanContextRequest
	fork     workspaceagent.ForkConversationRequest
	imported workspaceagent.ImportConversationRequest
	sidecar  workspaceagent.SidecarSendRequest
	edit     workspaceagent.EditQueuedMessageRequest
	err      error
}

func (s *contextChatStub) CleanContext(_ context.Context, _ iam.Principal, q workspaceagent.CleanContextRequest) (workspaceagent.ConversationDetail, error) {
	s.clean = q
	return workspaceagent.ConversationDetail{}, s.err
}
func (s *contextChatStub) ForkConversation(_ context.Context, _ iam.Principal, q workspaceagent.ForkConversationRequest) (workspaceagent.ConversationDetail, error) {
	s.fork = q
	return workspaceagent.ConversationDetail{}, s.err
}
func (s *contextChatStub) ImportConversation(_ context.Context, _ iam.Principal, q workspaceagent.ImportConversationRequest) (workspaceagent.ConversationDetail, error) {
	s.imported = q
	return workspaceagent.ConversationDetail{}, s.err
}
func (s *contextChatStub) SendSidecar(_ context.Context, _ iam.Principal, q workspaceagent.SidecarSendRequest) (workspaceagent.SidecarSendResult, error) {
	s.sidecar = q
	return workspaceagent.SidecarSendResult{Text: "answer"}, s.err
}
func (s *contextChatStub) EditQueuedMessage(_ context.Context, _ iam.Principal, q workspaceagent.EditQueuedMessageRequest) (workspaceagent.Turn, error) {
	s.edit = q
	return workspaceagent.Turn{ID: q.TurnID}, s.err
}
func TestChatContextCommandsDecodeAndAuthorize(t *testing.T) {
	for _, test := range []struct{ method, path, body string }{
		{http.MethodPost, "context/clean", `{"workspaceId":"w","conversationId":"c"}`},
		{http.MethodPost, "conversations/fork", `{"workspaceId":"w","conversationId":"c","messageId":"m","excludeTarget":true}`},
		{http.MethodPost, "conversations/import", `{"workspaceId":"w","title":"排查构建","source":"codex","messages":[{"role":"user","text":"hello"},{"role":"assistant","text":"world"}]}`},
		{http.MethodPost, "sidecar/send", `{"workspaceId":"w","parentConversationId":"c","parentMessageId":"m","messages":[{"role":"user","text":"one"}],"text":"two"}`},
		{http.MethodPost, "queue/message", `{"workspaceId":"w","conversationId":"c","turnId":"t","text":"编辑","expectedRevision":2}`},
	} {
		t.Run(test.path, func(t *testing.T) {
			stub := &contextChatStub{}
			h := New(Services{Chat: stub})
			r := authenticatedRequest(test.method, "/api/v1/chat/"+test.path, []byte(test.body))
			r.Header.Set("Idempotency-Key", "fork-key")
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d %s", w.Code, w.Body.String())
			}
			if test.path == "conversations/fork" && (stub.fork.MessageID != "m" || !stub.fork.ExcludeTarget || stub.fork.IdempotencyKey != "fork-key") {
				t.Fatal("fork boundary/key lost")
			}
			if test.path == "conversations/import" && (stub.imported.Title != "排查构建" || stub.imported.Source != "codex" || len(stub.imported.Messages) != 2 || stub.imported.IdempotencyKey != "fork-key") {
				t.Fatal("import request/key lost")
			}
			if test.path == "context/clean" && stub.clean.IdempotencyKey != "fork-key" {
				t.Fatal("clean idempotency key lost")
			}
			if test.path == "queue/message" && (stub.edit.Text != "编辑" || stub.edit.ExpectedRevision != 2) {
				t.Fatal("queue CAS lost")
			}
			if test.path == "sidecar/send" && (stub.sidecar.ParentMessageID != "m" || len(stub.sidecar.Messages) != 1 || stub.sidecar.Text != "two") {
				t.Fatal("sidecar context lost")
			}
		})
	}
}
func TestChatContextConflictAndMissingForkKey(t *testing.T) {
	stub := &contextChatStub{err: workspaceagent.ErrTurnActive}
	h := New(Services{Chat: stub})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/context/clean", []byte(`{"workspaceId":"w","conversationId":"c"}`))
	r.Header.Set("Idempotency-Key", "clean-active")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusConflict {
		t.Fatalf("active clean %d %s", w.Code, w.Body.String())
	}
	r = authenticatedRequest(http.MethodPost, "/api/v1/chat/context/clean", []byte(`{"workspaceId":"w","conversationId":"c"}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("clean without key %d %s", w.Code, w.Body.String())
	}
	r = authenticatedRequest(http.MethodPost, "/api/v1/chat/conversations/fork", []byte(`{"workspaceId":"w","conversationId":"c","messageId":"m"}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest || stub.fork.MessageID != "" {
		t.Fatalf("fork without key %d", w.Code)
	}
	r = authenticatedRequest(http.MethodPost, "/api/v1/chat/conversations/import", []byte(`{"workspaceId":"w","messages":[{"role":"user","text":"hi"}]}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest || len(stub.imported.Messages) != 0 {
		t.Fatalf("import without key %d", w.Code)
	}
	stub.err = errors.New("private internals")
	r = authenticatedRequest(http.MethodPost, "/api/v1/chat/context/clean", []byte(`{"workspaceId":"other","conversationId":"c"}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("workspace guard %d", w.Code)
	}
}

func TestAgentSidecarErrorsRemainStable(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{
		{workspaceagent.ErrSidecarCapacity, "chat.sidecar_capacity"},
		{workspaceagent.ErrSidecarStartFailed, "chat.sidecar_start_failed"},
		{workspaceagent.ErrSidecarReadOnly, "chat.sidecar_read_only_unsupported"},
	} {
		stub := &contextChatStub{err: test.err}
		h := New(Services{Chat: stub})
		r := authenticatedRequest(http.MethodPost, "/api/v1/chat/sidecar/send", []byte(`{"workspaceId":"w","parentConversationId":"c","parentMessageId":"m","text":"explain"}`))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		assertCode(t, w, test.code)
	}
}
func TestChatSendCarriesStructuredSkillReferences(t *testing.T) {
	stub := &contextChatStub{}
	h := New(Services{Chat: stub})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","text":"review","workMode":"plan","skillReferences":[{"capabilityId":"skill-a","releaseVersion":"1.0.0"}]}`))
	r.Header.Set("Idempotency-Key", "skill-send")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted || stub.submitRequest.WorkMode != workspaceagent.WorkModePlan || len(stub.submitRequest.SkillReferences) != 1 || stub.submitRequest.SkillReferences[0].CapabilityID != "skill-a" {
		t.Fatalf("skill decode %d %s", w.Code, w.Body.String())
	}
}

func TestChatSendCarriesQuestionResponse(t *testing.T) {
	stub := &contextChatStub{}
	h := New(Services{Chat: stub})
	r := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","conversationId":"c","text":"untrusted","questionResponse":{"turnId":"turn-source","questionId":"question-source","action":"accept","answer":"测试"}}`))
	r.Header.Set("Idempotency-Key", "question-response")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	response := stub.submitRequest.QuestionResponse
	if w.Code != http.StatusAccepted || response == nil || response.TurnID != "turn-source" || response.QuestionID != "question-source" || response.Action != workspaceagent.QuestionResponseAccept || response.Answer != "测试" {
		t.Fatalf("question response decode %d request=%#v body=%s", w.Code, stub.submitRequest, w.Body.String())
	}
}
