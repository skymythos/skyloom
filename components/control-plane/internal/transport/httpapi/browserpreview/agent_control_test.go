package browserpreview

import (
	"net/http"
	"net/url"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestAgentControlBindsAuthorizedConversation(t *testing.T) {
	f := newFixture(t)
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"enable", `{"generation":7,"action":"agent-enable","operationId":"enable","expectedRevision":2,"sessionId":"session-one","workspaceId":"workspace","conversationId":"conversation"}`, 200},
		{"wrong conversation", `{"generation":7,"action":"agent-enable","operationId":"wrong","expectedRevision":2,"sessionId":"session-one","workspaceId":"workspace","conversationId":"other"}`, 403},
		{"wrong workspace", `{"generation":7,"action":"agent-enable","operationId":"wrong","expectedRevision":2,"sessionId":"session-one","workspaceId":"other","conversationId":"conversation"}`, 403},
		{"takeover", `{"generation":7,"action":"agent-disable","operationId":"takeover","expectedRevision":2,"sessionId":"session-one"}`, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := request(f, http.MethodPost, "control", test.body); got.Code != test.status {
				t.Fatalf("status %d, body %s", got.Code, got.Body)
			}
		})
	}
}

func TestAgentControlViewAndUnsupportedRuntime(t *testing.T) {
	status := publicStatus(runnerv1.BrowserPreviewStatus{State: "running", SessionID: "session", AgentSupported: true, ResizeSupported: true, AgentControl: true, AgentWorkspaceID: "workspace", AgentConversationID: "conversation"}, Prefix, "environment", 7)
	view, err := url.Parse(status.ViewURL)
	if err != nil || view.Query().Get("view_only") != "true" || view.Query().Get("resize") != "scale" || status.AgentConversationID != "conversation" {
		t.Fatalf("agent view: %+v, %v", status, err)
	}
	viewOnlyResidual := publicStatus(runnerv1.BrowserPreviewStatus{State: "running", SessionID: "session", AgentSupported: true, ResizeSupported: true, AgentViewOnly: true}, Prefix, "environment", 7)
	view, err = url.Parse(viewOnlyResidual.ViewURL)
	if err != nil || view.Query().Get("view_only") != "true" || view.Query().Get("resize") != "scale" {
		t.Fatalf("residual view-only: %+v, %v", viewOnlyResidual, err)
	}
	manual := publicStatus(runnerv1.BrowserPreviewStatus{State: "running", SessionID: "session", ResizeSupported: true}, Prefix, "environment", 7)
	view, err = url.Parse(manual.ViewURL)
	if err != nil || view.Query().Has("view_only") || view.Query().Get("resize") != "remote" {
		t.Fatalf("manual adaptive view: %+v, %v", manual, err)
	}
	legacyManual := publicStatus(runnerv1.BrowserPreviewStatus{State: "running", SessionID: "session"}, Prefix, "environment", 7)
	view, err = url.Parse(legacyManual.ViewURL)
	if err != nil || view.Query().Has("view_only") || view.Query().Get("resize") != "scale" {
		t.Fatalf("legacy manual view: %+v, %v", legacyManual, err)
	}
	f := newFixture(t)
	f.status.Store(http.StatusNotImplemented)
	body := `{"generation":7,"action":"agent-enable","operationId":"enable","expectedRevision":2,"sessionId":"session-one","workspaceId":"workspace","conversationId":"conversation"}`
	if got := request(f, http.MethodPost, "control", body); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("unsupported: %d %s", got.Code, got.Body)
	}
}
