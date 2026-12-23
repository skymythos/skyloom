package autopilothttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	openapikeytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/openapikeytest"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

func setupCompatFixture(t *testing.T) (http.Handler, string, string, string, *testOrch) {
	t.Helper()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	admin := iam.Principal{
		SubjectID: "u-admin", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	orch := &testOrch{runs: make(map[string]managed.RunRecord), live: managed.NewLiveHub(16)}
	autoSvc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(),
		Orch:  orch,
		ResolveEnvironmentImage: func(_ context.Context, _, envID string) (string, string, error) {
			if envID == "env-ops" {
				return "img-ops-19", "sha256:ops", nil
			}
			return "img-other", "sha256:other", nil
		},
		Now: func() time.Time { return now },
	}
	allowedAgent, err := autoSvc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Compat Bot", EnvironmentID: "env-ops", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = autoSvc.PublishAgent(t.Context(), admin, "ws-1", allowedAgent.ID)

	deniedAgent, err := autoSvc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Other Bot", EnvironmentID: "env-other", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = autoSvc.PublishAgent(t.Context(), admin, "ws-1", deniedAgent.ID)

	keySvc := openapikey.Service{
		Store:     openapikeytest.NewMemoryStore(),
		Resolve:   func(context.Context, string) (iam.Principal, error) { return admin, nil },
		Now:       func() time.Time { return now },
		TouchSync: true,
	}
	days := 30
	createdKey, err := keySvc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID:   "ws-1",
		Name:          "compat-key",
		ExpiresInDays: &days,
		Grants: []openapikey.Grant{
			{Scope: openapikey.ScopeAutopilotSessionsInvoke, ResourceType: openapikey.ResourceManagedAgent, ResourceIDs: []string{allowedAgent.ID}},
			{Scope: openapikey.ScopeAutopilotSessionsRead, ResourceType: openapikey.ResourceManagedAgent, ResourceIDs: []string{allowedAgent.ID}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := openapikeyhttp.DualAuthMiddleware(&keySvc, func(next http.Handler) http.Handler { return next }, CompatHandler{Service: autoSvc})
	return handler, createdKey.Token, allowedAgent.ID, deniedAgent.ID, orch
}

func TestOpenAIAndClaudeCompatSessionsLifecycle(t *testing.T) {
	h, token, agentID, deniedID, orch := setupCompatFixture(t)

	// OpenAI Agents API: create session -> send turn -> get session
	oaiCreate := doReq(h, http.MethodPost, "/api/autopilot/compat/openai/v1/agents/sessions", `{"agent_id":"`+agentID+`"}`, nil, token)
	if oaiCreate.Code != http.StatusCreated {
		t.Fatalf("openai create = %d %s", oaiCreate.Code, oaiCreate.Body.String())
	}
	var oaiResp struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		AgentID string `json:"agent_id"`
	}
	_ = json.Unmarshal(oaiCreate.Body.Bytes(), &oaiResp)
	if oaiResp.Object != "agent.session" || oaiResp.AgentID != agentID {
		t.Fatalf("unexpected openai response: %+v", oaiResp)
	}
	if rec := doReq(h, http.MethodPost, "/api/autopilot/compat/openai/v1/agents/sessions/"+oaiResp.ID, `{"input":"check 502"}`, nil, token); rec.Code != http.StatusOK {
		t.Fatalf("openai send turn = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodGet, "/api/autopilot/compat/openai/v1/agents/sessions/"+oaiResp.ID, "", nil, token); rec.Code != http.StatusOK {
		t.Fatalf("openai get session = %d %s", rec.Code, rec.Body.String())
	}

	// Claude Managed Agents: x-api-key auth, environment_id ignored, create -> post event -> get
	claudeReq := httptest.NewRequest(http.MethodPost, "/api/autopilot/compat/anthropic/v1/sessions", strings.NewReader(`{"agent":"`+agentID+`","environment_id":"env-other"}`))
	claudeReq.Header.Set("X-Api-Key", token)
	claudeRec := httptest.NewRecorder()
	h.ServeHTTP(claudeRec, claudeReq)
	if claudeRec.Code != http.StatusCreated {
		t.Fatalf("claude create = %d %s", claudeRec.Code, claudeRec.Body.String())
	}
	var claudeResp struct {
		ID    string `json:"id"`
		Type  string `json:"type"`
		Agent string `json:"agent"`
	}
	_ = json.Unmarshal(claudeRec.Body.Bytes(), &claudeResp)
	if claudeResp.Type != "session" || claudeResp.Agent != agentID {
		t.Fatalf("unexpected claude response: %+v", claudeResp)
	}
	// Verify security: passed environment_id ("env-other") was ignored and did NOT override env-ops!
	for _, r := range orch.runs {
		if strings.Contains(r.RunID, "mrun_") && r.Spec.TemplateKey == "img-other" {
			t.Fatalf("claude environment_id overrode bound agent environment: %+v", r.Spec)
		}
	}

	evReq := httptest.NewRequest(http.MethodPost, "/api/autopilot/compat/anthropic/v1/sessions/"+claudeResp.ID+"/events", strings.NewReader(`{"events":[{"type":"user.message","content":[{"type":"text","text":"ping"}]}]}`))
	evReq.Header.Set("X-Api-Key", token)
	evRec := httptest.NewRecorder()
	h.ServeHTTP(evRec, evReq)
	if evRec.Code != http.StatusOK {
		t.Fatalf("claude post events = %d %s", evRec.Code, evRec.Body.String())
	}

	// Unauthorized Managed Agent ID must return 403
	if rec := doReq(h, http.MethodPost, "/api/autopilot/compat/openai/v1/agents/sessions", `{"agent_id":"`+deniedID+`"}`, nil, token); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ungranted agent_id, got %d %s", rec.Code, rec.Body.String())
	}
}
