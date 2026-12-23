package openapikeyhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

func TestMatchExposedRouteAutopilotPatterns(t *testing.T) {
	allowed := []struct {
		method string
		path   string
		want   openapikey.Scope
	}{
		{http.MethodPost, "/api/v1/autopilot/agents/triage-bot/sessions", openapikey.ScopeAutopilotSessionsInvoke},
		{http.MethodPost, "/api/v1/autopilot/sessions/sess-1/events", openapikey.ScopeAutopilotSessionsInvoke},
		{http.MethodGet, "/api/v1/autopilot/sessions/sess-1/stream", openapikey.ScopeAutopilotSessionsRead},
		{http.MethodGet, "/api/v1/autopilot/sessions/sess-1", openapikey.ScopeAutopilotSessionsRead},
		{http.MethodGet, "/api/v1/autopilot/sessions", openapikey.ScopeAutopilotSessionsRead},
		{http.MethodPost, "/api/autopilot/compat/openai/v1/agents/sessions", openapikey.ScopeAutopilotSessionsInvoke},
		{http.MethodPost, "/api/autopilot/compat/openai/v1/agents/sessions/sess-1", openapikey.ScopeAutopilotSessionsInvoke},
		{http.MethodGet, "/api/autopilot/compat/openai/v1/agents/sessions/sess-1", openapikey.ScopeAutopilotSessionsRead},
		{http.MethodPost, "/api/autopilot/compat/anthropic/v1/sessions", openapikey.ScopeAutopilotSessionsInvoke},
		{http.MethodPost, "/api/autopilot/compat/anthropic/v1/sessions/sess-1/events", openapikey.ScopeAutopilotSessionsInvoke},
		{http.MethodGet, "/api/autopilot/compat/anthropic/v1/sessions/sess-1/events/stream", openapikey.ScopeAutopilotSessionsRead},
		{http.MethodGet, "/api/autopilot/compat/anthropic/v1/sessions/sess-1", openapikey.ScopeAutopilotSessionsRead},
	}
	for _, tc := range allowed {
		scope, ok := matchExposedRoute(tc.method, tc.path)
		if !ok || scope != tc.want {
			t.Fatalf("%s %s = (%q, %v), want (%q, true)", tc.method, tc.path, scope, ok, tc.want)
		}
	}

	denied := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/autopilot/agents"},
		{http.MethodPost, "/api/v1/autopilot/agents"},
		{http.MethodDelete, "/api/v1/autopilot/agents/ma-1"},
		{http.MethodPost, "/api/v1/autopilot/agents/ma-1/publish"},
		{http.MethodPost, "/api/v1/autopilot/agents/ma-1/im-bindings"},
		{http.MethodPost, "/api/v1/autopilot/agents/ /sessions"},
	}
	for _, tc := range denied {
		if _, ok := matchExposedRoute(tc.method, tc.path); ok {
			t.Fatalf("%s %s unexpectedly exposed to OpenAPI keys", tc.method, tc.path)
		}
	}
}

func TestDualAuthMiddlewareEnforcesAutopilotScopes(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	admin := adminUser("u-admin", "ws-1")
	svc, _ := testServiceFixture(&now, map[string]iam.Principal{"u-admin": admin})
	days := 30
	readOnly, err := svc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID:   "ws-1",
		Name:          "reader",
		ExpiresInDays: &days,
		Grants:        []openapikey.Grant{{Scope: openapikey.ScopeAutopilotSessionsRead, ResourceType: openapikey.ResourceManagedAgent, ResourceIDs: []string{"ma_1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mw := DualAuthMiddleware(&svc, func(next http.Handler) http.Handler { return next }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for _, tc := range []struct {
		method string
		path   string
		header string
		want   int
	}{
		{http.MethodGet, "/api/v1/autopilot/sessions/sess-1", "Authorization", http.StatusNoContent},
		{http.MethodPost, "/api/v1/autopilot/sessions/sess-1/events", "Authorization", http.StatusForbidden},
		{http.MethodGet, "/api/v1/autopilot/agents", "Authorization", http.StatusForbidden},
		{http.MethodGet, "/api/autopilot/compat/anthropic/v1/sessions/sess-1", "X-Api-Key", http.StatusNoContent},
		{http.MethodPost, "/api/autopilot/compat/anthropic/v1/sessions", "X-Api-Key", http.StatusForbidden},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.header == "X-Api-Key" {
			req.Header.Set("X-Api-Key", readOnly.Token)
		} else {
			req.Header.Set("Authorization", "Bearer "+readOnly.Token)
		}
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s %s = %d %s, want %d", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}
