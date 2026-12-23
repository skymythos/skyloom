package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

type fileEditControlChatStub struct {
	chatFilesStub
	principal  string
	called     string
	control    workspaceedit.ControlRequest
	status     workspaceedit.StatusRequest
	reconcile  workspaceedit.ReconcileRequest
	controlErr error
	result     workspaceedit.FileEditResult
}

func (s *fileEditControlChatStub) EditConversationFile(_ context.Context, p iam.Principal, _ conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error) {
	s.principal = p.SubjectID
	s.called = "edit"
	return conversationworkspace.FileEditResult{}, nil
}
func (s *fileEditControlChatStub) GetConversationFileEditControl(_ context.Context, p iam.Principal, v workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	s.principal, s.called, s.control = p.SubjectID, "get", v
	return workspaceedit.Control{State: "idle", ClientID: v.ClientID}, s.controlErr
}
func (s *fileEditControlChatStub) AcquireConversationFileEditControl(_ context.Context, p iam.Principal, v workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	s.principal, s.called, s.control = p.SubjectID, "acquire", v
	return workspaceedit.Control{State: "held", ClientID: v.ClientID, GrantID: "grant-1", Fence: 2}, s.controlErr
}
func (s *fileEditControlChatStub) RenewConversationFileEditControl(_ context.Context, p iam.Principal, v workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	s.principal, s.called, s.control = p.SubjectID, "renew", v
	return workspaceedit.Control{State: "held", ClientID: v.ClientID, GrantID: v.GrantID, Fence: v.Fence}, s.controlErr
}
func (s *fileEditControlChatStub) ReleaseConversationFileEditControl(_ context.Context, p iam.Principal, v workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	s.principal, s.called, s.control = p.SubjectID, "release", v
	return workspaceedit.Control{State: "idle", ClientID: v.ClientID}, s.controlErr
}
func (s *fileEditControlChatStub) GetConversationFileEditStatus(_ context.Context, p iam.Principal, v workspaceedit.StatusRequest) (workspaceedit.FileEditResult, error) {
	s.principal, s.called, s.status = p.SubjectID, "status", v
	return s.result, s.controlErr
}
func (s *fileEditControlChatStub) ReconcileConversationFileEdit(_ context.Context, p iam.Principal, v workspaceedit.ReconcileRequest) (workspaceedit.FileEditResult, error) {
	s.principal, s.called, s.reconcile = p.SubjectID, "reconcile", v
	return s.result, s.controlErr
}

func TestSessionFileEditControlRoutesUseAuthenticatedPrincipalAndPreserveUnknown(t *testing.T) {
	chat := &fileEditControlChatStub{result: workspaceedit.FileEditResult{RequestID: "request-1", ResourceID: "resource-1", Phase: workspaceedit.PhaseUnknown, Path: "main.ts"}}
	handler := New(Services{Chat: chat})
	baseControl := `{"workspaceId":"w","conversationId":"c","clientId":"client-1","grantId":"grant-1","fence":2}`
	baseStatus := "workspaceId=w&conversationId=c&clientId=client-1&scope=inputs&requestId=request-1"
	cases := []struct {
		name, method, target, body, called string
	}{
		{name: "get", method: http.MethodGet, target: "/api/v1/chat/session-file-edit-control?workspaceId=w&conversationId=c&clientId=client-1&grantId=grant-1&fence=2", called: "get"},
		{name: "acquire", method: http.MethodPost, target: "/api/v1/chat/session-file-edit-control-acquire", body: baseControl, called: "acquire"},
		{name: "renew", method: http.MethodPost, target: "/api/v1/chat/session-file-edit-control-renew", body: baseControl, called: "renew"},
		{name: "release", method: http.MethodPost, target: "/api/v1/chat/session-file-edit-control-release", body: baseControl, called: "release"},
		{name: "status", method: http.MethodGet, target: "/api/v1/chat/session-file-edit-status?" + baseStatus, called: "status"},
		{name: "reconcile", method: http.MethodPost, target: "/api/v1/chat/session-file-edit-reconcile", body: `{"workspaceId":"w","conversationId":"c","clientId":"client-1","scope":"inputs","requestId":"request-1","resourceId":"resource-1","sourceFence":"source-1","generation":7}`, called: "reconcile"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request := authenticatedRequest(test.method, test.target, []byte(test.body))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK || chat.called != test.called || chat.principal != "user-1" {
				t.Fatalf("status=%d route=%q principal=%q body=%s", response.Code, chat.called, chat.principal, response.Body.String())
			}
			if test.called == "status" && !strings.Contains(response.Body.String(), `"phase":"unknown"`) {
				t.Fatalf("unknown command status was not returned as query data: %s", response.Body.String())
			}
			if test.called == "reconcile" && (chat.reconcile.Resolution != "" || chat.reconcile.ResourceID != "resource-1" || chat.reconcile.SourceFence != "source-1" || chat.reconcile.Generation != 7) {
				t.Fatalf("default reconcile did not preserve settlement context: %#v", chat.reconcile)
			}
		})
	}
}

func TestSessionFileEditControlRoutesKeepTypedConflictCodes(t *testing.T) {
	chat := &fileEditControlChatStub{controlErr: &conversationworkspace.RuntimeCodeError{Status: http.StatusConflict, Code: "writers_busy"}}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-file-edit-control-acquire", []byte(`{"workspaceId":"w","conversationId":"c","clientId":"client-1"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	assertCode(t, response, "writers_busy")
	var body map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
}

func TestSessionFileEditControlBodyCannotClaimPrincipal(t *testing.T) {
	chat := &fileEditControlChatStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-file-edit-control-acquire", []byte(`{"workspaceId":"w","conversationId":"c","clientId":"client-1","userId":"attacker"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || chat.called != "" {
		t.Fatalf("spoofed principal field reached service: status=%d called=%q body=%s", response.Code, chat.called, response.Body.String())
	}
	assertCode(t, response, "request.invalid")
}

func TestSessionFileEditControlRejectsMalformedInputsAndMissingController(t *testing.T) {
	for _, test := range []struct{ method, target, body string }{
		{method: http.MethodGet, target: "/api/v1/chat/session-file-edit-control?workspaceId=w&conversationId=c&clientId=client-1&fence=nope"},
		{method: http.MethodPost, target: "/api/v1/chat/session-file-edit-control-acquire", body: "{"},
		{method: http.MethodGet, target: "/api/v1/chat/session-file-edit-status?workspaceId=w&conversationId=c&clientId=client-1&scope=inputs"},
		{method: http.MethodPost, target: "/api/v1/chat/session-file-edit-reconcile", body: "{"},
	} {
		t.Run(test.target, func(t *testing.T) {
			handler := New(Services{Chat: &fileEditControlChatStub{}})
			request := authenticatedRequest(test.method, test.target, []byte(test.body))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("malformed request status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
	for _, route := range []string{
		"/api/v1/chat/session-file-edit-control?workspaceId=w&conversationId=c&clientId=client-1",
		"/api/v1/chat/session-file-edit-status?workspaceId=w&conversationId=c&clientId=client-1&scope=inputs&requestId=request-1",
		"/api/v1/chat/session-file-edit-reconcile",
	} {
		method, body := http.MethodGet, []byte(nil)
		if strings.Contains(route, "reconcile") {
			method, body = http.MethodPost, []byte(`{"workspaceId":"w","conversationId":"c","clientId":"client-1","scope":"inputs","requestId":"request-1"}`)
		}
		request := authenticatedRequest(method, route, body)
		response := httptest.NewRecorder()
		New(Services{Chat: &chatFilesStub{}}).ServeHTTP(response, request)
		if response.Code != http.StatusServiceUnavailable {
			t.Fatalf("missing control controller route=%s status=%d body=%s", route, response.Code, response.Body.String())
		}
		assertCode(t, response, "chat.session_files_unavailable")
	}
}

func TestSessionFileEditStatusAndReconcilePreserveTypedErrors(t *testing.T) {
	cases := []struct {
		method, target, body, want string
		status                     int
	}{
		{method: http.MethodGet, target: "/api/v1/chat/session-file-edit-status?workspaceId=w&conversationId=c&clientId=client-1&scope=inputs&requestId=request-1", want: "source_changed", status: http.StatusConflict},
		{method: http.MethodPost, target: "/api/v1/chat/session-file-edit-reconcile", body: `{"workspaceId":"w","conversationId":"c","clientId":"client-1","scope":"inputs","requestId":"request-1"}`, want: "request_id_conflict", status: http.StatusConflict},
		{method: http.MethodGet, target: "/api/v1/chat/session-file-edit-status?workspaceId=w&conversationId=c&clientId=client-1&scope=inputs&requestId=request-1", want: "not_found", status: http.StatusNotFound},
	}
	for _, test := range cases {
		t.Run(test.want, func(t *testing.T) {
			chat := &fileEditControlChatStub{controlErr: &conversationworkspace.RuntimeCodeError{Status: test.status, Code: test.want}}
			response := httptest.NewRecorder()
			New(Services{Chat: chat}).ServeHTTP(response, authenticatedRequest(test.method, test.target, []byte(test.body)))
			wantCalled := "status"
			if test.want == "request_id_conflict" {
				wantCalled = "reconcile"
			}
			if response.Code != test.status || chat.called != wantCalled {
				t.Fatalf("status=%d called=%q body=%s", response.Code, chat.called, response.Body.String())
			}
			assertCode(t, response, test.want)
		})
	}
}
