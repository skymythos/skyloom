package agentflowshttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFlowAuthenticationRejectsMissingMalformedAndInvalidTokens(t *testing.T) {
	handler, keys, _ := runHandlerFixture(t)
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		handler.ServeHTTP(w, r)
	})
	protected := openapikeyhttp.DualAuthMiddleware(&keys, unauthorizedSession(), next)
	for name, authorization := range map[string]string{
		"wrong scheme":       "Basic abc",
		"wrong bearer":       "Bearer other",
		"invalid flow token": "Bearer fok_aaaaaaaaaaaa_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	} {
		t.Run(name, func(t *testing.T) {
			called = false
			request := httptest.NewRequest(http.MethodPost, "/api/v1/agent-flows/run-create", nil)
			request.Header.Set("Authorization", authorization)
			recorder := httptest.NewRecorder()
			protected.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusUnauthorized || called {
				t.Fatalf("response=%d called=%v", recorder.Code, called)
			}
		})
	}
}

func TestFlowTokenDoesNotAuthenticateUnexposedCoworkRoute(t *testing.T) {
	handler, keys, _ := runHandlerFixture(t)
	token := createHTTPFlowKey(t, keys, "flow-a")
	session := unauthorizedSession()
	mux := http.NewServeMux()
	mux.Handle("/api/v1/agent-flows/", openapikeyhttp.DualAuthMiddleware(&keys, session, handler))
	mux.Handle("/api/v1/cowork/", openapikeyhttp.DualAuthMiddleware(&keys, session, handler))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/cowork/run-create", nil)
	request.Header.Set("Authorization", "Bearer "+token.Token)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestFlowAuthenticationRejectsRevokedAndExpiredTokens(t *testing.T) {
	handler, keys, pool := runHandlerFixture(t)
	now := time.Date(2026, time.November, 11, 12, 0, 0, 0, time.UTC)
	keys.Now = func() time.Time { return now }
	admin := testFlowAdmin()
	revoked := createHTTPFlowKey(t, keys, "flow-a")
	if _, err := keys.Revoke(t.Context(), admin, "workspace-a", revoked.Key.ID, revoked.Key.Revision); err != nil {
		t.Fatal(err)
	}
	expired := createHTTPFlowKey(t, keys, "flow-a")
	if _, err := pool.Exec(t.Context(), `UPDATE platform_openapi_keys SET expires_at=$2 WHERE id=$1`, expired.Key.ID, now); err != nil {
		t.Fatal(err)
	}
	protected := openapikeyhttp.DualAuthMiddleware(&keys, unauthorizedSession(), handler)
	for name, raw := range map[string]string{"revoked": revoked.Token, "expired": expired.Token} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/agent-flows/run-create", nil)
			request.Header.Set("Authorization", "Bearer "+raw)
			recorder := httptest.NewRecorder()
			protected.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestRunCreateTokenScopeReplayReceiptAndErrors(t *testing.T) {
	handler, keys, pool := runHandlerFixture(t)
	flowToken := createHTTPFlowKey(t, keys, "flow-a")
	workspaceToken := createHTTPFlowKey(t, keys, "")
	protected := openapikeyhttp.DualAuthMiddleware(&keys, unauthorizedSession(), handler)
	requestWithToken := func(token, body, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/agent-flows/run-create", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		protected.ServeHTTP(w, r)
		return w
	}
	request := func(body, key string) *httptest.ResponseRecorder {
		return requestWithToken(flowToken.Token, body, key)
	}
	body := `{"workspaceId":"workspace-a","definitionId":"flow-a","inputs":{"value":"ok"}}`
	first := request(body, "request-a")
	if first.Code != http.StatusAccepted {
		t.Fatalf("first response = %d %s", first.Code, first.Body.String())
	}
	replay := request(body, "request-a")
	if replay.Code != http.StatusAccepted || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay response = %d %s", replay.Code, replay.Body.String())
	}
	assertHTTPFailure(t, request(strings.ReplaceAll(body, `"ok"`, `"changed"`), "request-a"), 409, "agent_flows.idempotency_conflict")
	assertHTTPFailure(t, request(`{"workspaceId":"workspace-a","definitionId":"flow-b"}`, "cross-flow"), 403, "agent_flows.forbidden")
	assertHTTPFailure(t, requestWithToken(workspaceToken.Token,
		`{"workspaceId":"workspace-a","definitionId":"missing"}`, "missing"), 404, "agent_flows.not_found")
	assertHTTPFailure(t, request(`{"workspaceId":"workspace-a","definitionId":"flow-a","inputs":{"value":3}}`, "inputs"), 400, "agent_flows.invalid_inputs")
	assertHTTPFailure(t, request(`{"workspaceId":"workspace-a","definitionId":"flow-a","unknown":true}`, "unknown"), 400, "agent_flows.invalid")
	assertHTTPFailure(t, request(body, ""), 400, "agent_flows.invalid")
	if _, err := pool.Exec(t.Context(), `UPDATE cowork_dag_definitions SET paused=true WHERE workspace_id='workspace-a' AND id='flow-a'`); err != nil {
		t.Fatal(err)
	}
	assertHTTPFailure(t, request(body, "paused"), 409, "agent_flows.flow_paused")

	receiptRequest := httptest.NewRequest(http.MethodGet, "/api/v1/agent-flows/run-receipt?workspaceId=workspace-a&requestId=request-a", nil)
	receiptRequest.Header.Set("Authorization", "Bearer "+flowToken.Token)
	receipt := httptest.NewRecorder()
	protected.ServeHTTP(receipt, receiptRequest)
	if receipt.Code != http.StatusOK || !strings.Contains(receipt.Body.String(), `"requestId":"request-a"`) {
		t.Fatalf("receipt response = %d %s", receipt.Code, receipt.Body.String())
	}
}

func TestRunCreateCookieCallerRequiresWriteAccess(t *testing.T) {
	handler, _, _ := runHandlerFixture(t)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/agent-flows/run-create",
		strings.NewReader(`{"workspaceId":"workspace-a","definitionId":"flow-a"}`))
	request.Header.Set("Idempotency-Key", "cookie")
	request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{
		SubjectID: "viewer", WorkspaceIDs: []string{"workspace-a"},
		Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceViewer}},
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertHTTPFailure(t, recorder, http.StatusForbidden, "agent_flows.forbidden")
}

func TestRunReceiptRejectsViewerAndMissingRequest(t *testing.T) {
	handler, keys, _ := runHandlerFixture(t)
	viewerRequest := httptest.NewRequest(http.MethodGet,
		"/api/v1/agent-flows/run-receipt?workspaceId=workspace-a&requestId=missing", nil)
	viewerRequest = viewerRequest.WithContext(iam.WithPrincipal(viewerRequest.Context(), iam.Principal{
		SubjectID: "viewer", WorkspaceIDs: []string{"workspace-a"},
		Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceViewer}},
	}))
	viewerResponse := httptest.NewRecorder()
	handler.ServeHTTP(viewerResponse, viewerRequest)
	assertHTTPFailure(t, viewerResponse, http.StatusForbidden, "agent_flows.forbidden")

	token := createHTTPFlowKey(t, keys, "flow-a")
	protected := openapikeyhttp.DualAuthMiddleware(&keys, unauthorizedSession(), handler)
	tokenRequest := httptest.NewRequest(http.MethodGet,
		"/api/v1/agent-flows/run-receipt?workspaceId=workspace-a&requestId=missing", nil)
	tokenRequest.Header.Set("Authorization", "Bearer "+token.Token)
	tokenResponse := httptest.NewRecorder()
	protected.ServeHTTP(tokenResponse, tokenRequest)
	assertHTTPFailure(t, tokenResponse, http.StatusNotFound, "agent_flows.not_found")
}

func TestRetiredTokenEndpointsReturn404(t *testing.T) {
	handler, _, _ := runHandlerFixture(t)
	for _, target := range []string{"token-create", "token-list", "token-revoke"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/agent-flows/"+target, strings.NewReader("{}")))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s returned %d, want 404", target, rec.Code)
		}
	}
}

func testFlowAdmin() iam.Principal {
	return iam.Principal{
		SubjectID:    "admin",
		WorkspaceIDs: []string{"workspace-a"},
		Memberships:  []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}},
	}
}

func runHandlerFixture(t *testing.T) (Handler, openapikey.Service, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := agentsservice.PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"flow-a", "flow-b"} {
		publishHTTPFlow(t, store, id)
	}
	service := &agentsservice.Service{Store: store}
	queue := &agentsservice.EventQueue{Store: store, Service: service}
	service.Events = queue
	keys := openapikey.Service{
		Store:     openapikey.PostgresStore{Pool: pool},
		TouchSync: true,
		Resolve: func(_ context.Context, uid string) (iam.Principal, error) {
			if uid == "admin" {
				return testFlowAdmin(), nil
			}
			return iam.Principal{}, iam.ErrAuthenticationFailed
		},
	}
	return Handler{Queue: queue}, keys, pool
}

func publishHTTPFlow(t *testing.T, store agentsservice.PostgresStore, id string) {
	t.Helper()
	definition := automation.Definition{ID: id, WorkspaceID: "workspace-a", Name: id, Revision: 1,
		ExecutionClass: "job", Activation: "manual", Graph: automation.Graph{WorkNodes: []automation.Node{{
			ID: "node", Name: "Node", Prompt: "run", Model: "gateway::model", ModelMode: "fixed", Timeout: "1m", Retries: "0",
			Inputs: []automation.Field{{Name: "value", Type: "string", Required: false, Source: "task:value"}},
		}}}}
	if _, err := store.SaveDefinition(t.Context(), definition, 0); err != nil {
		t.Fatal(err)
	}
	revision, err := automation.Freeze(definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(t.Context(), revision); err != nil {
		t.Fatal(err)
	}
}

func createHTTPFlowKey(t *testing.T, keys openapikey.Service, definition string) openapikey.CreatedKey {
	t.Helper()
	days := 30
	grant := openapikey.Grant{Scope: openapikey.ScopeAutomationRunsCreate, ResourceType: openapikey.ResourceWorkspace}
	if definition != "" {
		grant = openapikey.Grant{Scope: openapikey.ScopeAutomationRunsCreate, ResourceType: openapikey.ResourceAutomationFlow, ResourceIDs: []string{definition}}
	}
	created, err := keys.Create(t.Context(), testFlowAdmin(), openapikey.CreateInput{
		WorkspaceID: "workspace-a", Name: "http", ExpiresInDays: &days, Grants: []openapikey.Grant{grant},
	})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func unauthorizedSession() func(http.Handler) http.Handler {
	return func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
	}
}

func assertHTTPFailure(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != status || envelope.Code != code {
		t.Fatalf("response = %d %s, want %d %s", recorder.Code, recorder.Body.String(), status, code)
	}
}
