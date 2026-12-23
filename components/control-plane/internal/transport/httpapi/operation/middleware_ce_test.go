package operation

import (
	"net/http"
	"testing"
)

func checkEditionOperationIDs(t *testing.T) {
	t.Helper()
	for _, test := range []struct{ method, path, id string }{
		{http.MethodGet, "/api/v1/autopilot/agents", "autopilotAgentsList"},
		{http.MethodGet, "/api/v1/autopilot/published-agents", "autopilotPublishedAgentsList"},
		{http.MethodGet, "/api/v1/autopilot/agents/agent-1/usage", "autopilotAgentUsageList"},
		{http.MethodPost, "/api/v1/autopilot/agents/employee-import/preview", "autopilotEmployeeImportPreview"},
		{http.MethodPost, "/api/v1/autopilot/agents/employee-import/apply", "autopilotEmployeeImportApply"},
		{http.MethodPost, "/api/v1/autopilot/agents/agent-1/publish-preview", "autopilotAgentsPublishPreview"},
		{http.MethodPost, "/api/v1/autopilot/agents/agent-1/versions/1/availability", "autopilotAgentReleaseAvailabilitySet"},
		{http.MethodPost, "/api/v1/autopilot/agents", "autopilotAgentsSave"},
		{http.MethodGet, "/api/v1/autopilot/agents/agent-1", "autopilotAgentsGet"},
		{http.MethodDelete, "/api/v1/autopilot/agents/agent-1", "autopilotAgentsDelete"},
		{http.MethodPost, "/api/v1/autopilot/agents/agent-1/publish", "autopilotAgentsPublish"},
		{http.MethodPost, "/api/v1/autopilot/agents/agent-1/im-bindings", "autopilotAgentsBindIM"},
		{http.MethodDelete, "/api/v1/autopilot/agents/agent-1/im-bindings/feishu", "autopilotAgentsUnbindIM"},
		{http.MethodPost, "/api/v1/autopilot/agents/agent-1/im-bindings/feishu/state", "autopilotAgentsSetIMState"},
		{http.MethodPost, "/api/v1/autopilot/agents/triage-bot/sessions", "autopilotSessionsCreate"},
		{http.MethodGet, "/api/v1/autopilot/sessions", "autopilotSessionsList"},
		{http.MethodGet, "/api/v1/autopilot/sessions/sess-1", "autopilotSessionsGet"},
		{http.MethodPost, "/api/v1/autopilot/sessions/sess-1/events", "autopilotSessionsPostEvent"},
		{http.MethodGet, "/api/v1/autopilot/sessions/sess-1/stream", "autopilotSessionsStream"},
	} {
		if got := Lookup(test.method, test.path); got != test.id {
			t.Fatalf("Lookup(%s, %s) = %q, want %q", test.method, test.path, got, test.id)
		}
	}
	if Lookup(http.MethodGet, "/api/v1/autopilot/agents/agent-1/group-bindings") == "" {
		if Lookup(http.MethodGet, "/api/v1/authz/roles") != "" || Lookup(http.MethodGet, "/api/v1/authz/idp-group-mappings") != "" {
			t.Fatalf("CE operation map must not expose EE RBAC routes")
		}
		if len(operationIDs) != 711 {
			t.Fatalf("CE operation count = %d, want 711", len(operationIDs))
		}
		return
	}
	if len(operationIDs) != 729 {
		t.Fatalf("operation count = %d, want 729", len(operationIDs))
	}
}
