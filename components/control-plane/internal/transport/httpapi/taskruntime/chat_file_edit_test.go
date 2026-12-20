package taskruntime

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type editingChatStub struct {
	chatFilesStub
	value conversationworkspace.FileEditRequest
	calls int
}

func TestSessionFileEditAcceptsUploadBodyAboveDefaultLimit(t *testing.T) {
	chat := &editingChatStub{}
	handler := New(Services{Chat: chat})
	content := base64.StdEncoding.EncodeToString(make([]byte, 1<<20))
	body := []byte(`{"workspaceId":"w","conversationId":"c","scope":"inputs","action":"upload","path":"binary.dat","contentBase64":"` + content + `","clientId":"client-1","requestId":"request-1","generation":7,"sourceFence":"source-1"}`)
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-file-edit", body)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusConflict || chat.calls != 1 || chat.value.Action != "upload" || len(chat.value.ContentBase64) != len(content) {
		t.Fatalf("status %d calls %d action %q body %s", response.Code, chat.calls, chat.value.Action, response.Body.String())
	}
}

func (s *editingChatStub) EditConversationFile(_ context.Context, p iam.Principal, v conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error) {
	s.calls++
	s.value = v
	if p.SubjectID != "user-1" {
		return conversationworkspace.FileEditResult{}, conversationworkspace.ErrForbidden
	}
	return conversationworkspace.FileEditResult{}, conversationworkspace.ErrConflict
}
func TestSessionFileEditRoutesAuthorizedCommandAndConflict(t *testing.T) {
	chat := &editingChatStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-file-edit", []byte(`{"workspaceId":"w","conversationId":"c","scope":"inputs","action":"write","path":"main.ts","revision":"read-version","contentBase64":"YQ==","clientId":"client-1","requestId":"request-1","generation":7,"sourceFence":"source-1"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 409 || !strings.Contains(response.Body.String(), "chat.session_file_conflict") || chat.value.Revision != "read-version" || chat.calls != 1 {
		t.Fatalf("status %d calls %d body %s", response.Code, chat.calls, response.Body.String())
	}
}

func TestSessionFileEditStillRequiresClientRequestAndSourceIdentity(t *testing.T) {
	chat := &editingChatStub{}
	handler := New(Services{Chat: chat})
	valid := `{"workspaceId":"w","conversationId":"c","scope":"inputs","action":"create","path":"note.txt","contentBase64":"YQ==","clientId":"client-1","requestId":"request-1","generation":7,"sourceFence":"source-1"}`
	for _, pair := range [][2]string{{`"clientId":"client-1"`, `"clientId":""`}, {`"requestId":"request-1"`, `"requestId":""`}, {`"generation":7`, `"generation":0`}, {`"sourceFence":"source-1"`, `"sourceFence":""`}} {
		request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-file-edit", []byte(strings.Replace(valid, pair[0], pair[1], 1)))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("missing source %d %s", response.Code, response.Body.String())
		}
	}
	if chat.calls != 0 {
		t.Fatal("missing source identity reached runtime")
	}
}
