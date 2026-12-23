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

type testOrch struct {
	runs map[string]managed.RunRecord
	live *managed.LiveHub
}

func (o *testOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	rec := managed.RunRecord{WorkspaceID: spec.WorkspaceID, RunID: spec.RunID, State: managed.StateWaiting, WaitKind: managed.WaitKindIdleWarm, Result: managed.RunResult{TurnCount: 1}}
	o.runs[spec.RunID] = rec
	return rec, nil
}
func (o *testOrch) GetRun(_ context.Context, _, runID string) (managed.RunRecord, error) {
	return o.runs[runID], nil
}
func (o *testOrch) AppendSessionTurn(_ context.Context, _, runID, _ string) (managed.RunRecord, error) {
	rec := o.runs[runID]
	rec.Result.TurnCount++
	o.runs[runID] = rec
	return rec, nil
}
func (o *testOrch) ResolveToolApproval(_ context.Context, _, runID, _ string, _ uint64, _ managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	return o.runs[runID], true, nil
}
func (o *testOrch) CancelRun(_ context.Context, _, runID, _ string) (managed.RunRecord, error) {
	rec := o.runs[runID]
	rec.State = managed.StateCanceled
	o.runs[runID] = rec
	return rec, nil
}
func (o *testOrch) Live() *managed.LiveHub { return o.live }

func doReq(h http.Handler, method, path, body string, p *iam.Principal, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if p != nil {
		req = req.WithContext(iam.WithPrincipal(req.Context(), *p))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func setupHandlerAndKey(t *testing.T) (http.Handler, iam.Principal, string, *testOrch) {
	t.Helper()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	admin := iam.Principal{
		SubjectID: "u-1", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	orch := &testOrch{runs: make(map[string]managed.RunRecord), live: managed.NewLiveHub(16)}
	autoSvc := &autopilot.Service{Store: autopilot.NewMemoryStore(), Orch: orch, Now: func() time.Time { return now }}
	keySvc := openapikey.Service{
		Store: openapikeytest.NewMemoryStore(),
		Resolve: func(_ context.Context, uid string) (iam.Principal, error) {
			return admin, nil
		},
		Now:       func() time.Time { return now },
		TouchSync: true,
	}
	days := 30
	createdKey, err := keySvc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID:   "ws-1",
		Name:          "sdk",
		ExpiresInDays: &days,
		Grants: []openapikey.Grant{
			{Scope: openapikey.ScopeAutomationRunsCreate, ResourceType: openapikey.ResourceAutomationFlow, ResourceIDs: []string{"triage-bot"}},
			{Scope: openapikey.ScopeAutomationRunsRead, ResourceType: openapikey.ResourceAutomationFlow, ResourceIDs: []string{"triage-bot"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := openapikeyhttp.DualAuthMiddleware(&keySvc, func(next http.Handler) http.Handler { return next }, Handler{Service: autoSvc})
	return mux, admin, createdKey.Token, orch
}

func TestAutopilotManagementAndDualAuthSessions(t *testing.T) {
	h, user, token, orch := setupHandlerAndKey(t)

	// OpenAPI key must be rejected on management endpoints
	if rec := doReq(h, http.MethodGet, "/api/v1/autopilot/agents?workspaceId=ws-1", "", nil, token); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on OpenAPI key GET /agents, got %d %s", rec.Code, rec.Body.String())
	}

	saveRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents", `{"workspaceId":"ws-1","expectedRevision":0,"agent":{"slug":"triage-bot","name":"Triage"}}`, &user, "")
	if saveRec.Code != http.StatusCreated {
		t.Fatalf("saveAgent = %d %s", saveRec.Code, saveRec.Body.String())
	}
	var saveEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(saveRec.Body.Bytes(), &saveEnv)
	agentID := saveEnv.Data.ID

	if rec := doReq(h, http.MethodGet, "/api/v1/autopilot/agents?workspaceId=ws-1", "", &user, ""); rec.Code != http.StatusOK {
		t.Fatalf("listAgents = %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/autopilot/agents/"+agentID+"?workspaceId=ws-1", "", &user, ""); rec.Code != http.StatusOK {
		t.Fatalf("getAgent = %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+agentID+"/publish", `{"workspaceId":"ws-1"}`, &user, ""); rec.Code != http.StatusOK {
		t.Fatalf("publishAgent = %d %s", rec.Code, rec.Body.String())
	}

	// OpenAPI key creates session, reads list & detail, appends turn
	sessRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/triage-bot/sessions", `{"initialMessage":"hello"}`, nil, token)
	if sessRec.Code != http.StatusCreated {
		t.Fatalf("createSession = %d %s", sessRec.Code, sessRec.Body.String())
	}
	var sessEnv struct {
		Data autopilot.Session `json:"data"`
	}
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sessEnv)
	if rec := doReq(h, http.MethodGet, "/api/v1/autopilot/sessions", "", nil, token); rec.Code != http.StatusOK {
		t.Fatalf("listSessions = %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/autopilot/sessions/"+sessEnv.Data.ID, "", nil, token); rec.Code != http.StatusOK {
		t.Fatalf("getSession = %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/api/v1/autopilot/sessions/"+sessEnv.Data.ID+"/events", `{"type":"user.message","text":"follow up"}`, nil, token); rec.Code != http.StatusOK {
		t.Fatalf("postSessionEvent = %d %s", rec.Code, rec.Body.String())
	}
	// Cross-workspace mismatch rejected
	if rec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/triage-bot/sessions", `{"workspaceId":"ws-other","initialMessage":"hello"}`, nil, token); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-workspace key, got %d", rec.Code)
	}
	activeRec := orch.runs[sessEnv.Data.ManagedRunID]
	activeRec.State, activeRec.WaitKind = managed.StateRunning, ""
	orch.runs[sessEnv.Data.ManagedRunID] = activeRec
	if rec := doReq(h, http.MethodDelete, "/api/v1/autopilot/agents/"+agentID+"?workspaceId=ws-1", "", &user, ""); rec.Code != http.StatusConflict {
		t.Fatalf("deleteAgent with active session = %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/api/v1/autopilot/sessions/"+sessEnv.Data.ID+"/events", `{"type":"session.terminate"}`, nil, token); rec.Code != http.StatusOK {
		t.Fatalf("terminate session = %d %s", rec.Code, rec.Body.String())
	}
	idleSessRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/triage-bot/sessions", `{"initialMessage":"idle check"}`, nil, token)
	if idleSessRec.Code != http.StatusCreated {
		t.Fatalf("createIdleSession = %d %s", idleSessRec.Code, idleSessRec.Body.String())
	}
	var idleEnv struct {
		Data autopilot.Session `json:"data"`
	}
	if err := json.Unmarshal(idleSessRec.Body.Bytes(), &idleEnv); err != nil {
		t.Fatal(err)
	}
	if rec := doReq(h, http.MethodDelete, "/api/v1/autopilot/agents/"+agentID+"?workspaceId=ws-1", "", &user, ""); rec.Code != http.StatusOK {
		t.Fatalf("deleteAgent with idle session = %d %s", rec.Code, rec.Body.String())
	}
	if got := orch.runs[idleEnv.Data.ManagedRunID].State; got != managed.StateCanceled {
		t.Fatalf("idle run state after agent delete = %s, want canceled", got)
	}
}

func TestAutopilotSessionStreamSSEAndNilService(t *testing.T) {
	if rec := doReq(Handler{}, http.MethodGet, "/api/v1/autopilot/agents", "", nil, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on nil service, got %d", rec.Code)
	}
	h, user, token, orch := setupHandlerAndKey(t)
	saveRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents", `{"workspaceId":"ws-1","expectedRevision":0,"agent":{"slug":"triage-bot","name":"Triage"}}`, &user, "")
	var saveEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(saveRec.Body.Bytes(), &saveEnv)
	_ = doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+saveEnv.Data.ID+"/publish", `{"workspaceId":"ws-1"}`, &user, "")
	sessRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/triage-bot/sessions", `{"initialMessage":"hello"}`, nil, token)
	var sessEnv struct {
		Data autopilot.Session `json:"data"`
	}
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sessEnv)

	orch.live.Publish(managed.LiveEvent{WorkspaceID: "ws-1", RunID: sessEnv.Data.ManagedRunID, Seq: 1, Kind: "assistant.delta"})
	orch.live.Publish(managed.LiveEvent{WorkspaceID: "ws-1", RunID: sessEnv.Data.ManagedRunID, Seq: 2, Kind: "run.terminal"})

	rec := doReq(h, http.MethodGet, "/api/v1/autopilot/sessions/"+sessEnv.Data.ID+"/stream", "", nil, token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "event: snapshot") || !strings.Contains(rec.Body.String(), "event: run.terminal") {
		t.Fatalf("stream = %d body=%s", rec.Code, rec.Body.String())
	}

	// Error & edge paths for validation, auth, and not-found handling
	badStreamReq := httptest.NewRequest(http.MethodGet, "/api/v1/autopilot/sessions/"+sessEnv.Data.ID+"/stream", nil)
	badStreamReq.Header.Set("Authorization", "Bearer "+token)
	badStreamReq.Header.Set("Last-Event-ID", "not-a-number")
	badStreamRec := httptest.NewRecorder()
	h.ServeHTTP(badStreamRec, badStreamReq)
	if badStreamRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad Last-Event-ID, got %d", badStreamRec.Code)
	}
	for _, tc := range []struct {
		method, path, body string
		u                  *iam.Principal
		tok                string
		want               int
	}{
		{http.MethodGet, "/api/v1/autopilot/", "", &user, "", http.StatusNotFound},
		{http.MethodPatch, "/api/v1/autopilot/agents", "", &user, "", http.StatusNotFound},
		{http.MethodPatch, "/api/v1/autopilot/sessions", "", &user, "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/autopilot/agents", `{bad-json`, &user, "", http.StatusBadRequest},
		{http.MethodGet, "/api/v1/autopilot/agents?workspaceId=ws-denied", "", &user, "", http.StatusForbidden},
		{http.MethodGet, "/api/v1/autopilot/agents/missing?workspaceId=ws-1", "", &user, "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/autopilot/agents/other/sessions", `{"initialMessage":"hi"}`, nil, token, http.StatusForbidden},
	} {
		if r := doReq(h, tc.method, tc.path, tc.body, tc.u, tc.tok); r.Code != tc.want {
			t.Fatalf("%s %s = %d %s, want %d", tc.method, tc.path, r.Code, r.Body.String(), tc.want)
		}
	}
}

func TestAutopilotBrowserSessionsAndUpdateConflicts(t *testing.T) {
	h, user, _, _ := setupHandlerAndKey(t)
	saveRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents", `{"workspaceId":"ws-1","expectedRevision":0,"agent":{"slug":"triage-bot","name":"Triage"}}`, &user, "")
	var saveEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(saveRec.Body.Bytes(), &saveEnv)
	_ = doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+saveEnv.Data.ID+"/publish", `{"workspaceId":"ws-1"}`, &user, "")

	updRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents",
		`{"workspaceId":"ws-1","expectedRevision":2,"agent":{"id":"`+saveEnv.Data.ID+`","slug":"triage-bot","name":"Triage V2"}}`, &user, "")
	if updRec.Code != http.StatusOK {
		t.Fatalf("update agent = %d %s", updRec.Code, updRec.Body.String())
	}
	sessRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/triage-bot/sessions",
		`{"workspaceId":"ws-1","initialMessage":"browser hello"}`, &user, "")
	if sessRec.Code != http.StatusCreated {
		t.Fatalf("browser createSession = %d %s", sessRec.Code, sessRec.Body.String())
	}
	var sessEnv struct {
		Data autopilot.Session `json:"data"`
	}
	_ = json.Unmarshal(sessRec.Body.Bytes(), &sessEnv)

	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/api/v1/autopilot/sessions?workspaceId=ws-1", "", http.StatusOK},
		{http.MethodGet, "/api/v1/autopilot/sessions/" + sessEnv.Data.ID + "?workspaceId=ws-1", "", http.StatusOK},
		{http.MethodPost, "/api/v1/autopilot/sessions/" + sessEnv.Data.ID + "/events", `{"workspaceId":"ws-1","type":"session.terminate"}`, http.StatusOK},
		{http.MethodPost, "/api/v1/autopilot/agents", `{"workspaceId":"ws-1","agent":{"workspaceId":"ws-2","slug":"a","name":"A"}}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/autopilot/agents", `{"workspaceId":"ws-denied","agent":{"slug":"a","name":"A"}}`, http.StatusForbidden},
		{http.MethodPost, "/api/v1/autopilot/agents/missing/publish", `{"workspaceId":"ws-1"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/autopilot/agents/missing?workspaceId=ws-1", "", http.StatusNotFound},
		{http.MethodGet, "/api/v1/autopilot/sessions/missing?workspaceId=ws-1", "", http.StatusNotFound},
		{http.MethodGet, "/api/v1/autopilot/sessions/missing/stream?workspaceId=ws-1", "", http.StatusNotFound},
		{http.MethodPost, "/api/v1/autopilot/sessions/missing/events", `{"workspaceId":"ws-1","type":"user.message","text":"x"}`, http.StatusNotFound},
	} {
		if r := doReq(h, tc.method, tc.path, tc.body, &user, ""); r.Code != tc.want {
			t.Fatalf("%s %s = %d %s, want %d", tc.method, tc.path, r.Code, r.Body.String(), tc.want)
		}
	}
}

type testIMCipher struct{}

func (testIMCipher) Version() string                                     { return "v1" }
func (testIMCipher) Wrap(_ context.Context, p, _ []byte) (string, error) { return string(p), nil }
func (testIMCipher) Unwrap(_ context.Context, _, s string, _ []byte) ([]byte, error) {
	return []byte(s), nil
}

func TestAutopilotIMBindingAndManagedAgentKeyScope(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	admin := iam.Principal{
		SubjectID: "u-1", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	orch := &testOrch{runs: make(map[string]managed.RunRecord), live: managed.NewLiveHub(16)}
	autoSvc := &autopilot.Service{Store: autopilot.NewMemoryStore(), Orch: orch, IMCipher: testIMCipher{}, Now: func() time.Time { return now }}
	keySvc := openapikey.Service{
		Store:   openapikeytest.NewMemoryStore(),
		Resolve: func(_ context.Context, _ string) (iam.Principal, error) { return admin, nil },
		Now:     func() time.Time { return now },
	}
	h := openapikeyhttp.DualAuthMiddleware(&keySvc, func(next http.Handler) http.Handler { return next }, Handler{Service: autoSvc})

	// Create without slug -> ID auto-generated and reused as slug.
	saveRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents", `{"workspaceId":"ws-1","expectedRevision":0,"agent":{"name":"Support Bot"}}`, &admin, "")
	if saveRec.Code != http.StatusCreated {
		t.Fatalf("save agent = %d %s", saveRec.Code, saveRec.Body.String())
	}
	var saveEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(saveRec.Body.Bytes(), &saveEnv)
	agentID := saveEnv.Data.ID
	if !strings.HasPrefix(agentID, "ma_") || saveEnv.Data.Slug != agentID {
		t.Fatalf("unexpected generated id/slug: %+v", saveEnv.Data)
	}

	// Bind IM channel.
	bindRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+agentID+"/im-bindings",
		`{"workspaceId":"ws-1","provider":"feishu","botName":"Support Feishu","credentials":{"appId":"cli_abc123","appSecret":"sec_xyz"}}`, &admin, "")
	if bindRec.Code != http.StatusOK {
		t.Fatalf("bind IM = %d %s", bindRec.Code, bindRec.Body.String())
	}
	var bindEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(bindRec.Body.Bytes(), &bindEnv)
	if len(bindEnv.Data.Channels.IMBindings) != 1 || bindEnv.Data.Channels.IMBindings[0].Provider != "feishu" || bindEnv.Data.Channels.IMBindings[0].AppID != "cli_abc123" || !bindEnv.Data.Channels.IMEnabled {
		t.Fatalf("unexpected IM bindings: %+v", bindEnv.Data.Channels)
	}
	// Binding the same IM appId to another agent returns dedicated 409 code.
	dupSave := doReq(h, http.MethodPost, "/api/v1/autopilot/agents", `{"workspaceId":"ws-1","expectedRevision":0,"agent":{"name":"Second Bot"}}`, &admin, "")
	if dupSave.Code != http.StatusCreated {
		t.Fatalf("create second agent = %d %s", dupSave.Code, dupSave.Body.String())
	}
	var dupSaveEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(dupSave.Body.Bytes(), &dupSaveEnv)
	dupBindRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+dupSaveEnv.Data.ID+"/im-bindings",
		`{"workspaceId":"ws-1","provider":"feishu","credentials":{"appId":"cli_abc123","appSecret":"sec_xyz"}}`, &admin, "")
	if dupBindRec.Code != http.StatusConflict {
		t.Fatalf("duplicate bind = %d %s, want 409", dupBindRec.Code, dupBindRec.Body.String())
	}
	var dupErrEnv struct {
		Code string `json:"code"`
		Data struct {
			HolderKind string `json:"holderKind"`
			HolderName string `json:"holderName"`
		} `json:"data"`
	}
	_ = json.Unmarshal(dupBindRec.Body.Bytes(), &dupErrEnv)
	if dupErrEnv.Code != "autopilot.im_app_already_bound" {
		t.Fatalf("duplicate bind code = %q, want autopilot.im_app_already_bound", dupErrEnv.Code)
	}
	if dupErrEnv.Data.HolderKind != "managed_agent" || dupErrEnv.Data.HolderName == "" {
		t.Fatalf("duplicate bind missing holder details: %+v", dupErrEnv.Data)
	}
	getRec := doReq(h, http.MethodGet, "/api/v1/autopilot/agents/"+agentID+"?workspaceId=ws-1", "", &admin, "")
	if getRec.Code != http.StatusOK {
		t.Fatalf("get agent = %d %s", getRec.Code, getRec.Body.String())
	}
	var getEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(getRec.Body.Bytes(), &getEnv)
	if len(getEnv.Data.Channels.IMBindings) != 1 || getEnv.Data.Channels.IMBindings[0].AppID != "cli_abc123" {
		t.Fatalf("expected appId in GET agent response: %+v", getEnv.Data.Channels)
	}

	// Toggle IM binding state (disable then re-enable).
	disableRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+agentID+"/im-bindings/feishu/state",
		`{"workspaceId":"ws-1","enabled":false}`, &admin, "")
	if disableRec.Code != http.StatusOK {
		t.Fatalf("disable IM = %d %s", disableRec.Code, disableRec.Body.String())
	}
	var disableEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(disableRec.Body.Bytes(), &disableEnv)
	if disableEnv.Data.Channels.IMEnabled || disableEnv.Data.Channels.IMBindings[0].Enabled {
		t.Fatalf("expected disabled IM binding: %+v", disableEnv.Data.Channels)
	}
	enableRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+agentID+"/im-bindings/feishu/state",
		`{"workspaceId":"ws-1","enabled":true}`, &admin, "")
	if enableRec.Code != http.StatusOK {
		t.Fatalf("enable IM = %d %s", enableRec.Code, enableRec.Body.String())
	}

	// Unbind IM channel.
	unbindRec := doReq(h, http.MethodDelete, "/api/v1/autopilot/agents/"+agentID+"/im-bindings/feishu?workspaceId=ws-1", "", &admin, "")
	if unbindRec.Code != http.StatusOK {
		t.Fatalf("unbind IM = %d %s", unbindRec.Code, unbindRec.Body.String())
	}
	var unbindEnv struct {
		Data autopilot.ManagedAgent `json:"data"`
	}
	_ = json.Unmarshal(unbindRec.Body.Bytes(), &unbindEnv)
	if len(unbindEnv.Data.Channels.IMBindings) != 0 || unbindEnv.Data.Channels.IMEnabled {
		t.Fatalf("expected empty IM bindings after unbind: %+v", unbindEnv.Data.Channels)
	}

	if pub := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+agentID+"/publish", `{"workspaceId":"ws-1"}`, &admin, ""); pub.Code != http.StatusOK {
		t.Fatalf("publish = %d %s", pub.Code, pub.Body.String())
	}

	// Issue OpenAPI key scoped with domain=autopilot & ResourceManagedAgent on agentID.
	days := 30
	key, err := keySvc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID:   "ws-1",
		Name:          "managed-agent-sdk",
		ExpiresInDays: &days,
		Grants: []openapikey.Grant{
			{Scope: openapikey.ScopeAutopilotSessionsInvoke, ResourceType: openapikey.ResourceManagedAgent, ResourceIDs: []string{agentID}},
			{Scope: openapikey.ScopeAutopilotSessionsRead, ResourceType: openapikey.ResourceManagedAgent, ResourceIDs: []string{agentID}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/"+agentID+"/sessions", `{}`, nil, key.Token)
	if sessRec.Code != http.StatusCreated {
		t.Fatalf("create session with managed_agent key = %d %s", sessRec.Code, sessRec.Body.String())
	}
	if badRec := doReq(h, http.MethodPost, "/api/v1/autopilot/agents/ma_other/sessions", `{}`, nil, key.Token); badRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for ungranted managed_agent, got %d %s", badRec.Code, badRec.Body.String())
	}
}
