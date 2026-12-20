package conversationworkspace

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func TestEditControlMethodsForwardAuthorizedRequestsOnce(t *testing.T) {
	var runtimeCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		runtimeCalls++
		if r.Header.Get("X-Forwarded-User") != "user-1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Errorf("runtime identity headers missing: %#v", r.Header)
		}
		switch r.URL.Path {
		case "/internal/v1/session-workspaces/edit-control":
			if r.Method != http.MethodGet || r.URL.Query().Get("clientId") != "client-1" || r.URL.Query().Get("grantId") != "grant-1" || r.URL.Query().Get("fence") != "3" {
				t.Errorf("control query was not forwarded: %s %s", r.Method, r.URL.String())
			}
			_, _ = w.Write([]byte(`{"state":"held","clientId":"client-1","grantId":"grant-1","fence":3,"generation":7}`))
		case "/internal/v1/session-workspaces/edit-control/acquire", "/internal/v1/session-workspaces/edit-control/renew", "/internal/v1/session-workspaces/edit-control/release":
			if r.Method != http.MethodPost {
				t.Errorf("control mutation method = %s", r.Method)
			}
			var request workspaceedit.ControlRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.WorkspaceID != "workspace-1" || request.ConversationID != "conversation-1" || request.ClientID != "client-1" {
				t.Errorf("control body lost client target: %#v err=%v", request, err)
			}
			_, _ = w.Write([]byte(`{"state":"held","clientId":"client-1","grantId":"grant-1","fence":3,"generation":7}`))
		case "/internal/v1/session-workspaces/file-edit-status":
			if r.Method != http.MethodGet || r.URL.Query().Get("requestId") != "request-1" || r.URL.Query().Get("scope") != "inputs" {
				t.Errorf("status query was not forwarded: %s %s", r.Method, r.URL.String())
			}
			_, _ = w.Write([]byte(`{"requestId":"request-1","resourceId":"resource-1","phase":"unknown","path":"main.ts"}`))
		case "/internal/v1/session-workspaces/file-edit-reconcile":
			var request workspaceedit.ReconcileRequest
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&request) != nil || request.RequestID != "request-1" || request.Resolution != "" || request.ResourceID != "resource-1" || request.SourceFence != "source-1" || request.Generation != 7 {
				t.Errorf("reconcile default did not query original intent: %#v", request)
			}
			_, _ = w.Write([]byte(`{"requestId":"request-1","resourceId":"resource-1","phase":"unknown","path":"main.ts","reconciliation":"matched"}`))
		default:
			t.Errorf("unexpected runtime path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	control := workspaceedit.ControlRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", ClientID: "client-1", GrantID: "grant-1", Fence: 3}
	if got, err := service.GetEditControl(t.Context(), memberPrincipal(), control); err != nil || got.State != "held" {
		t.Fatalf("get control = %#v, %v", got, err)
	}
	for name, call := range map[string]func() (workspaceedit.Control, error){
		"acquire": func() (workspaceedit.Control, error) {
			return service.AcquireEditControl(t.Context(), memberPrincipal(), control)
		},
		"renew": func() (workspaceedit.Control, error) {
			return service.RenewEditControl(t.Context(), memberPrincipal(), control)
		},
		"release": func() (workspaceedit.Control, error) {
			return service.ReleaseEditControl(t.Context(), memberPrincipal(), control)
		},
	} {
		if got, err := call(); err != nil || got.State != "held" {
			t.Errorf("%s control = %#v, %v", name, got, err)
		}
	}
	status := workspaceedit.StatusRequest{WorkspaceID: control.WorkspaceID, ConversationID: control.ConversationID, ClientID: control.ClientID, Scope: "inputs", RequestID: "request-1"}
	if got, err := service.GetFileEditStatus(t.Context(), memberPrincipal(), status); err != nil || got.Phase != workspaceedit.PhaseUnknown {
		t.Fatalf("unknown status = %#v, %v", got, err)
	}
	if got, err := service.ReconcileFileEdit(t.Context(), memberPrincipal(), workspaceedit.ReconcileRequest{StatusRequest: status, ResourceID: "resource-1", SourceFence: "source-1", Generation: 7}); err != nil || got.Reconciliation != "matched" {
		t.Fatalf("default reconcile = %#v, %v", got, err)
	}
	if runtimeCalls != 6 {
		t.Fatalf("runtime calls=%d, want one fresh authorized dispatch per operation", runtimeCalls)
	}
}

func TestEditControlAuthorizationRunsBeforeEveryRuntimeDispatch(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++ }))
	defer server.Close()
	service := newTestService(t, server.URL)
	principal := memberPrincipal()
	principal.SubjectID = ""
	control := workspaceedit.ControlRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", ClientID: "client-1"}
	status := workspaceedit.StatusRequest{WorkspaceID: control.WorkspaceID, ConversationID: control.ConversationID, ClientID: control.ClientID, Scope: "inputs", RequestID: "request-1"}
	for name, call := range map[string]func() error{
		"get":     func() error { _, err := service.GetEditControl(t.Context(), principal, control); return err },
		"acquire": func() error { _, err := service.AcquireEditControl(t.Context(), principal, control); return err },
		"renew":   func() error { _, err := service.RenewEditControl(t.Context(), principal, control); return err },
		"release": func() error { _, err := service.ReleaseEditControl(t.Context(), principal, control); return err },
		"status":  func() error { _, err := service.GetFileEditStatus(t.Context(), principal, status); return err },
		"reconcile": func() error {
			_, err := service.ReconcileFileEdit(t.Context(), principal, workspaceedit.ReconcileRequest{StatusRequest: status})
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s authorization err=%v", name, err)
		}
	}
	if calls != 0 {
		t.Fatalf("unauthorized operations reached runtime %d times", calls)
	}
}

func TestEditControlServiceRejectsInvalidTargetAndResolutionBeforeDispatch(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++ }))
	defer server.Close()
	service := newTestService(t, server.URL)
	principal := memberPrincipal()
	control := workspaceedit.ControlRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", ClientID: "bad client"}
	if _, err := service.GetEditControl(t.Context(), principal, control); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid control target err=%v", err)
	}
	if _, err := service.AcquireEditControl(t.Context(), principal, control); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid acquire target err=%v", err)
	}
	status := workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", ClientID: "client-1", Scope: "unknown", RequestID: "request-1"}
	if _, err := service.GetFileEditStatus(t.Context(), principal, status); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid status target err=%v", err)
	}
	status.Scope = "inputs"
	if _, err := service.ReconcileFileEdit(t.Context(), principal, workspaceedit.ReconcileRequest{StatusRequest: status, Resolution: "auto"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsupported resolution err=%v", err)
	}
	if calls != 0 {
		t.Fatalf("invalid requests reached runtime %d times", calls)
	}
}

func TestFileEditStatusAndReconcileRequireRunnerPhase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	defer server.Close()
	service := newTestService(t, server.URL)
	status := workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: "request-1"}
	if _, err := service.GetFileEditStatus(t.Context(), memberPrincipal(), status); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("empty status phase err=%v", err)
	}
	if _, err := service.ReconcileFileEdit(t.Context(), memberPrincipal(), workspaceedit.ReconcileRequest{StatusRequest: status}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("empty reconcile phase err=%v", err)
	}
}

func TestFileEditControlErrorCodesSurviveSameConflictStatusWithoutRetry(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		code := "grant_required"
		if calls == 2 {
			code = "writers_busy"
		}
		_, _ = w.Write([]byte(`{"code":"` + code + `"}`))
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	request := FileEditRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", Scope: "inputs", Action: "write", Path: "main.ts", ClientID: "client-1", RequestID: "request-1", GrantID: "grant-1", Fence: 1, Generation: 7, SourceFence: "source-1"}
	var typed *RuntimeCodeError
	for index, wantCode := range []string{"grant_required", "writers_busy"} {
		_, err := service.EditFile(t.Context(), memberPrincipal(), request)
		if !errors.As(err, &typed) || typed.Code != wantCode || typed.Status != http.StatusConflict || !errors.Is(err, ErrConflict) {
			t.Fatalf("control error %d folded into legacy conflict: %#v", index, err)
		}
	}
	if calls != 2 {
		t.Fatalf("one request caused an unexpected automatic retry: dispatch count=%d", calls)
	}

	unknown := runtimeError(http.StatusConflict, "future_code")
	if errors.As(unknown, &typed) || !errors.Is(unknown, ErrConflict) {
		t.Fatalf("unknown code did not use legacy mapping: %#v", unknown)
	}
}

func TestFileEditUnknownReceiptIsReturnedWithoutRetry(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var request FileEditRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.RequestID != "request-1" {
			t.Errorf("original request id was not forwarded: %#v err=%v", request, err)
		}
		_, _ = w.Write([]byte(`{"requestId":"request-1","resourceId":"resource-1","phase":"unknown","path":"main.ts"}`))
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	request := FileEditRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", Scope: "inputs", Action: "write", Path: "main.ts", ClientID: "client-1", RequestID: "request-1", GrantID: "grant-1", Fence: 1, Generation: 7, SourceFence: "source-1"}
	result, err := service.EditFile(t.Context(), memberPrincipal(), request)
	if err != nil || result.Phase != workspaceedit.PhaseUnknown || result.RequestID != request.RequestID {
		t.Fatalf("unknown receipt = %#v, %v", result, err)
	}
	if calls != 1 {
		t.Fatalf("unknown receipt triggered %d runtime calls", calls)
	}
}

func TestFileEditRejectsRunnerResponseWithoutPhase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"path":"main.ts"}`)) }))
	defer server.Close()
	service := newTestService(t, server.URL)
	request := FileEditRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", Scope: "inputs", Action: "write", Path: "main.ts", ClientID: "client-1", RequestID: "request-1", GrantID: "grant-1", Fence: 1, Generation: 7, SourceFence: "source-1"}
	if _, err := service.EditFile(t.Context(), memberPrincipal(), request); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing result phase err=%v", err)
	}
}

func TestRunnerEditErrorCodesRetainTheirStatusAndCode(t *testing.T) {
	for _, test := range []struct {
		code   string
		status int
	}{
		{code: "grant_required", status: http.StatusConflict},
		{code: "grant_stale", status: http.StatusConflict},
		{code: "grant_busy", status: http.StatusConflict},
		{code: "file_command_pending", status: http.StatusConflict},
		{code: "source_changed", status: http.StatusConflict},
		{code: "request_id_conflict", status: http.StatusConflict},
		{code: "invalid", status: http.StatusBadRequest},
		{code: "forbidden", status: http.StatusForbidden},
		{code: "not_found", status: http.StatusNotFound},
		{code: "unavailable", status: http.StatusServiceUnavailable},
		{code: "receipt_stale", status: http.StatusConflict},
		{code: "writer_busy", status: http.StatusConflict},
		{code: "resume_unsupported", status: http.StatusConflict},
		{code: "writers_busy", status: http.StatusConflict},
		{code: "writer_unproven", status: http.StatusConflict},
		{code: "digest_conflict", status: http.StatusConflict},
		{code: "revision_conflict", status: http.StatusConflict},
		{code: "state_unavailable", status: http.StatusServiceUnavailable},
	} {
		t.Run(test.code, func(t *testing.T) {
			err := runtimeError(test.status, test.code)
			var typed *RuntimeCodeError
			if !errors.As(err, &typed) || typed.Code != test.code || typed.Status != test.status || typed.Error() != test.code {
				t.Fatalf("runtime error = %#v, want code=%s status=%d", err, test.code, test.status)
			}
		})
	}
}
