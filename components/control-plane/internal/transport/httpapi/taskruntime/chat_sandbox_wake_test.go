package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/events"
)

func TestChatFailureMapsSandboxWakingAndRecoveryRequired(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "waking", err: workspaceagent.ErrSandboxWaking, wantStatus: http.StatusServiceUnavailable, wantCode: "chat.sandbox_waking"},
		{name: "recovery", err: workspaceagent.ErrSandboxRecoveryRequired, wantStatus: http.StatusConflict, wantCode: "chat.sandbox_recovery_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/conversation", nil)
			chatFailure(rec, req, tc.err)
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantCode) {
				t.Fatalf("status=%d body=%s, want %d / %s", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantCode)
			}
		})
	}
}

type stubWakingEventService struct{ err error }

func (s stubWakingEventService) SubscribeEvents(context.Context, string, string, string, uint64) (workspaceagent.EventSubscription, error) {
	return workspaceagent.EventSubscription{}, s.err
}

func TestChatEventsHandlerMapsSandboxWakingAndRecoveryRequired(t *testing.T) {
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}
	for _, tc := range []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{err: workspaceagent.ErrSandboxWaking, wantStatus: http.StatusServiceUnavailable, wantCode: "chat.sandbox_waking"},
		{err: workspaceagent.ErrSandboxRecoveryRequired, wantStatus: http.StatusConflict, wantCode: "chat.sandbox_recovery_required"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/events?workspaceId=ws-1&conversationId=chat-1", nil)
		req = req.WithContext(identity.WithPrincipal(req.Context(), principal))
		events.NewChatEventsHandler(stubWakingEventService{err: tc.err}).ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantCode) {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func TestRoleAgentFailureMapsSleepingSandboxUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "agent unavailable", err: workspaceagent.ErrAgentServerUnavailable, wantStatus: http.StatusServiceUnavailable, wantCode: "chat.agent_server_unavailable"},
		{name: "waking", err: workspaceagent.ErrSandboxWaking, wantStatus: http.StatusServiceUnavailable, wantCode: "chat.sandbox_waking"},
		{name: "recovery", err: workspaceagent.ErrSandboxRecoveryRequired, wantStatus: http.StatusConflict, wantCode: "chat.sandbox_recovery_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/role-agent-state?workspaceId=ws-1&conversationId=chat-1", nil)
			roleAgentFailure(rec, req, tc.err)
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantCode) {
				t.Fatalf("status=%d body=%s, want %d / %s", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantCode)
			}
		})
	}
}
