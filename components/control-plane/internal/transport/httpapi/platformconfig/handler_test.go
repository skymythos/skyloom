package platformconfighttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	distillationconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/distillationconfig"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPlatformConfigHTTPContract(t *testing.T) {
	service := &fakeCustomConnector{}
	handler := New(Config{CustomConnectors: service})
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}}
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}}

	t.Run("route inventory is complete and query command verbs are explicit", func(t *testing.T) {
		if got := len(operationMethods); got != 91 {
			t.Fatalf("operation route count = %d, want 91", got)
		}
		for path, method := range operationMethods {
			wrong := http.MethodPost
			if method == http.MethodPost {
				wrong = http.MethodGet
			}
			assertEnvelope(t, serve(handler, wrong, path, "", admin, "request-1"), http.StatusMethodNotAllowed, "request.method_not_allowed")
			requestBody := ""
			if method == http.MethodPost {
				requestBody = `{}`
			}
			recorder := serve(handler, method, path, requestBody, admin, "request-dispatch")
			if recorder.Code == http.StatusNotFound {
				t.Fatalf("registered operation %s was not dispatched: %s", path, recorder.Body.String())
			}
		}
	})

	t.Run("personal LLM credentials expose only status", func(t *testing.T) {
		for _, action := range []string{"set", "delete"} {
			path := "/api/v1/user-llm-credential/" + action
			assertEnvelope(t, serve(handler, http.MethodPost, path, `{"gatewayId":"platform","expectedRevision":1}`, member, "retired-write"), http.StatusNotFound, "request.not_found")
		}
		registry := embeddingHTTPRegistry(t)
		adminCtx := iam.WithPrincipal(t.Context(), admin)
		if _, err := registry.Save(adminCtx, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
			ID: "llm-gw", Name: "LLM", BaseURL: "https://llm.invalid/v1",
			Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
			Models:    map[string]llmgateway.Model{"m": {ProviderID: "openai", ModelID: "m", Protocol: runnerv1.ModelProtocolOpenAIResponses}},
		}}); err != nil {
			t.Fatal(err)
		}
		wsAdmin := iam.WithPrincipal(t.Context(), iam.Principal{
			SubjectID: "ws-admin", Roles: []iam.Role{iam.RoleWorkspaceAdmin},
			Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}},
		})
		if _, err := registry.SetWorkspace(wsAdmin, llmgateway.SetWorkspaceCredentialRequest{WorkspaceID: "workspace-a", GatewayID: "llm-gw", APIKey: "ws-secret"}); err != nil {
			t.Fatal(err)
		}
		readonly := New(Config{LLMGateways: registry})
		assertEnvelope(t, serve(readonly, http.MethodGet, "/api/v1/user-llm-credential/status", "", member, ""), http.StatusOK, "ok")
		assertEnvelope(t, serve(readonly, http.MethodGet, "/api/v1/user-llm-credential/status?workspaceId=workspace-b", "", member, ""), http.StatusForbidden, "auth.forbidden")
		rec := serve(readonly, http.MethodGet, "/api/v1/user-llm-credential/status?workspaceId=workspace-a", "", member, "")
		wsResp := assertEnvelope(t, rec, http.StatusOK, "ok")
		if strings.Contains(rec.Body.String(), "ws-secret") {
			t.Fatalf("workspace secret leaked in status response: %s", rec.Body.String())
		}
		items, ok := wsResp.Data.([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("unexpected workspace status response: %#v", wsResp.Data)
		}
		first, _ := items[0].(map[string]any)
		if first["source"] != "workspace" || first["configured"] != true {
			t.Fatalf("expected workspace fallback status, got %#v", first)
		}
	})

	t.Run("list uses strict query one based pagination and exact total", func(t *testing.T) {
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/custom-connector/list?workspaceId=workspace-a&unexpected=1", "", member, ""), http.StatusBadRequest, "http.invalid_request")
		body := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/custom-connector/list?workspaceId=workspace-a&page=2&size=1", "", member, ""), http.StatusOK, "ok")
		if body.Total == nil || *body.Total != 2 {
			t.Fatalf("total = %#v, want 2", body.Total)
		}
		items, ok := body.Data.([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("data = %#v, want one item", body.Data)
		}
	})

	t.Run("platform route requires trusted platform operator", func(t *testing.T) {
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/platform-custom-connector/list?workspaceId=workspace-a", "", member, ""), http.StatusForbidden, "auth.forbidden")
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/platform-custom-connector/list?workspaceId=workspace-a", "", admin, ""), http.StatusOK, "ok")
	})

	t.Run("commands reject unknown fields and require idempotency key", func(t *testing.T) {
		valid := `{"connector":{"id":"connector-a","workspaceId":"workspace-a","name":"Connector A"},"clientSecret":"top-secret","expectedRevision":0}`
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/platform-custom-connector/save", valid, admin, ""), http.StatusBadRequest, "request.idempotency_key_required")
		invalid := `{"connector":{"id":"connector-a","workspaceId":"workspace-a","name":"Connector A"},"clientSecret":"top-secret","expectedRevision":0,"unexpected":true}`
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/platform-custom-connector/save", invalid, admin, "request-1"), http.StatusBadRequest, "http.invalid_request")
	})

	t.Run("read only POST operations do not require an idempotency key", func(t *testing.T) {
		for path := range readOnlyPostOperations {
			recorder := serve(handler, http.MethodPost, path, `{}`, admin, "")
			body := assertEnvelope(t, recorder, recorder.Code, decodeCode(t, recorder))
			if body.Code == "request.idempotency_key_required" {
				t.Fatalf("read-only operation %s required an idempotency key", path)
			}
		}
	})

	t.Run("secret inputs are write only and never echoed", func(t *testing.T) {
		payload := `{"connector":{"id":"connector-a","workspaceId":"workspace-a","name":"Connector A"},"clientSecret":"top-secret","expectedRevision":0}`
		recorder := serve(handler, http.MethodPost, "/api/v1/platform-custom-connector/save", payload, admin, "request-2")
		assertEnvelope(t, recorder, http.StatusCreated, "ok")
		if strings.Contains(recorder.Body.String(), "top-secret") {
			t.Fatalf("secret leaked in response: %s", recorder.Body.String())
		}
		if service.saved.ClientSecret == nil || *service.saved.ClientSecret != "top-secret" {
			t.Fatalf("secret was not passed to domain service")
		}
		service.err = errors.New("provider rejected top-secret")
		recorder = serve(handler, http.MethodPost, "/api/v1/platform-custom-connector/save", payload, admin, "request-3")
		assertEnvelope(t, recorder, http.StatusInternalServerError, "custom_connector.operation_failed")
		if strings.Contains(recorder.Body.String(), "top-secret") {
			t.Fatalf("secret leaked through classified error: %s", recorder.Body.String())
		}
		service.err = nil
	})
}

func TestSandboxRuntimeWorkspaceHTTPContract(t *testing.T) {
	runtime := &fakeSandboxRuntime{}
	handler := New(Config{SandboxRuntime: runtime})
	workspaceAdmin := iam.Principal{SubjectID: "workspace-admin", Roles: []iam.Role{iam.RoleWorkspaceAdmin}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	member := iam.Principal{SubjectID: "member", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}}

	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/sandbox-runtime/get?workspaceId=workspace-a", "", workspaceAdmin, ""), http.StatusOK, "ok")
	if runtime.getWorkspaceID != "workspace-a" {
		t.Fatalf("get workspace ID = %q, want workspace-a", runtime.getWorkspaceID)
	}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/sandbox-runtime/get", "", workspaceAdmin, ""), http.StatusForbidden, "auth.forbidden")

	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/sandbox-runtime/options?workspaceId=workspace-a", "", member, ""), http.StatusOK, "ok")
	if runtime.optionsWorkspaceID != "workspace-a" {
		t.Fatalf("options workspace ID = %q, want workspace-a", runtime.optionsWorkspaceID)
	}

	reset := `{"workspaceId":"workspace-a","expectedRevision":7,"resetOverride":true}`
	runtime.err = sandboxsettings.ErrWorkspaceOverrideRetired
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/sandbox-runtime/save", reset, workspaceAdmin, "request-1"), http.StatusConflict, "sandbox_runtime.workspace_override_retired")
	if runtime.save.WorkspaceID != "workspace-a" || runtime.save.ExpectedRevision != 7 || !runtime.save.ResetOverride {
		t.Fatalf("save = %#v, want retired workspace override request", runtime.save)
	}
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/sandbox-runtime/save", reset, member, "request-2"), http.StatusForbidden, "auth.forbidden")
}

func TestMemoryDistillationHTTPContract(t *testing.T) {
	updatedAt := time.Date(2026, time.September, 9, 12, 0, 0, 0, time.UTC)
	service := &fakeMemoryDistillation{overview: distillationconfig.Overview{
		Configuration: distillationconfig.Configuration{
			Enabled: true, Revision: 3, UpdatedBy: "admin", UpdatedAt: &updatedAt,
		},

		Source: "native",
		Status: "ready",
	}}
	handler := New(Config{MemoryDistillation: service})
	admin := iam.Principal{SubjectID: "admin", Status: iam.UserActive, Roles: []iam.Role{iam.RolePlatformAdmin}}
	operator := iam.Principal{SubjectID: "operator", Status: iam.UserActive, PlatformRole: iam.PlatformRoleOperations, Roles: []iam.Role{iam.RolePlatformOperations}}
	legacyOperator := iam.Principal{SubjectID: "legacy-operator", Status: iam.UserActive, Roles: []iam.Role{iam.RolePlatformOperations}}

	t.Run("GET requires platform administrator and rejects unknown query", func(t *testing.T) {
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/memory-distillation/get", "", iam.Principal{}, ""), http.StatusUnauthorized, "auth.unauthenticated")
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/memory-distillation/get", "", operator, ""), http.StatusForbidden, "auth.forbidden")
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/memory-distillation/get", "", legacyOperator, ""), http.StatusForbidden, "auth.forbidden")
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/memory-distillation/get?unexpected=1", "", admin, ""), http.StatusBadRequest, "http.invalid_request")
		body := assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/memory-distillation/get", "", admin, ""), http.StatusOK, "ok")
		data, ok := body.Data.(map[string]any)
		if !ok || data["source"] != "native" || data["status"] != "ready" {
			t.Fatalf("overview data = %#v", body.Data)
		}
	})

	t.Run("POST enforces idempotency, strict decoding, CAS, and classified failures", func(t *testing.T) {
		payload := `{"enabled":true,"expectedRevision":3}`
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload, admin, ""), http.StatusBadRequest, "request.idempotency_key_required")
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload+`x`, admin, "request-1"), http.StatusBadRequest, "http.invalid_request")
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", `{}`, admin, "request-1a"), http.StatusBadRequest, "http.invalid_request")
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", `{"enabled":true,"gatewayId":"gateway-b","model":"memory-model-v2","expectedRevision":3}`, admin, "request-2"), http.StatusBadRequest, "http.invalid_request")
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload, operator, "request-3"), http.StatusForbidden, "auth.forbidden")
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload, legacyOperator, "request-3a"), http.StatusForbidden, "auth.forbidden")
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload, admin, "request-4"), http.StatusOK, "ok")
		if service.saved.Enabled != true || service.saved.ExpectedRevision != 3 {
			t.Fatalf("save request = %#v", service.saved)
		}
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", `{"enabled":false,"expectedRevision":3}`, admin, "request-4b"), http.StatusOK, "ok")
		if service.saved.Enabled {
			t.Fatalf("disabled save request = %#v", service.saved)
		}

		service.err = distillationconfig.ErrRevisionConflict
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload, admin, "request-5"), http.StatusConflict, "memory_distillation.revision_conflict")
		service.err = distillationconfig.ErrForbidden
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload, admin, "request-7"), http.StatusForbidden, "auth.forbidden")
		service.err = distillationconfig.ErrInvalid
		assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/memory-distillation/save", payload, admin, "request-8"), http.StatusBadRequest, "http.invalid_request")
	})
}

type testEnvelope struct {
	Code  string `json:"code"`
	Info  string `json:"info"`
	Data  any    `json:"data"`
	Total *int   `json:"total"`
}

func serve(handler http.Handler, method, target, body string, principal iam.Principal, idempotencyKey string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if principal.SubjectID != "" {
		request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func assertEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) testEnvelope {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, status, recorder.Body.String())
	}
	var value testEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode envelope: %v; body=%s", err, recorder.Body.String())
	}
	if value.Code != code {
		t.Fatalf("code = %q, want %q; body=%s", value.Code, code, recorder.Body.String())
	}
	return value
}

func decodeCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var value testEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	return value.Code
}

type fakeCustomConnector struct {
	saved customconnector.SaveRequest
	err   error
}

type fakeSandboxRuntime struct {
	getWorkspaceID     string
	optionsWorkspaceID string
	save               sandboxsettings.SaveRequest
	err                error
}

type fakeMemoryDistillation struct {
	overview distillationconfig.Overview
	saved    distillationconfig.SaveRequest
	err      error
}

func (f *fakeMemoryDistillation) Get(context.Context, iam.Principal) (distillationconfig.Overview, error) {
	return f.overview, f.err
}

func (f *fakeMemoryDistillation) Save(_ context.Context, _ iam.Principal, request distillationconfig.SaveRequest) (distillationconfig.Overview, error) {
	f.saved = request
	return f.overview, f.err
}

func (f *fakeSandboxRuntime) Get(_ context.Context, _ iam.Principal, workspaceID string) (sandboxsettings.Catalog, error) {
	f.getWorkspaceID = workspaceID
	return sandboxsettings.Catalog{WorkspaceID: workspaceID}, nil
}

func (f *fakeSandboxRuntime) Options(_ context.Context, _ iam.Principal, workspaceID string) (sandboxsettings.Catalog, error) {
	f.optionsWorkspaceID = workspaceID
	return sandboxsettings.Catalog{WorkspaceID: workspaceID}, nil
}

func (f *fakeSandboxRuntime) Save(_ context.Context, _ iam.Principal, request sandboxsettings.SaveRequest) (sandboxsettings.Catalog, error) {
	f.save = request
	if f.err != nil {
		return sandboxsettings.Catalog{}, f.err
	}
	return sandboxsettings.Catalog{WorkspaceID: request.WorkspaceID, OverrideRevision: request.ExpectedRevision + 1}, nil
}

func (*fakeCustomConnector) List(context.Context, iam.Principal, string) ([]customconnector.Connector, error) {
	return []customconnector.Connector{{ID: "connector-a"}, {ID: "connector-b"}}, nil
}
func (*fakeCustomConnector) ListAdmin(context.Context, iam.Principal, string) ([]customconnector.Connector, error) {
	return []customconnector.Connector{{ID: "connector-a"}}, nil
}
func (f *fakeCustomConnector) Save(_ context.Context, _ iam.Principal, request customconnector.SaveRequest) (customconnector.Connector, error) {
	f.saved = request
	if f.err != nil {
		return customconnector.Connector{}, f.err
	}
	return customconnector.Connector{ID: request.Connector.ID, WorkspaceID: request.Connector.WorkspaceID, Name: request.Connector.Name, SecretConfigured: request.ClientSecret != nil}, nil
}
func (*fakeCustomConnector) Delete(context.Context, iam.Principal, customconnector.DeleteRequest) error {
	return nil
}
func (*fakeCustomConnector) Begin(context.Context, iam.Principal, customconnector.BeginRequest) (customconnector.AuthorizationRedirect, error) {
	return customconnector.AuthorizationRedirect{}, nil
}
func (*fakeCustomConnector) Finish(context.Context, customconnector.OAuthCallback) (customconnector.FinishOutcome, error) {
	return customconnector.FinishOutcome{}, nil
}
func (*fakeCustomConnector) Status(context.Context, iam.Principal, string) ([]customconnector.AuthorizationStatus, error) {
	return nil, nil
}
func (*fakeCustomConnector) Revoke(context.Context, iam.Principal, string, string, uint64) (customconnector.AuthorizationStatus, error) {
	return customconnector.AuthorizationStatus{}, nil
}
func (*fakeCustomConnector) SelectedAuthorization(context.Context, iam.Principal, string, string) (customconnector.SelectedConnection, error) {
	return customconnector.SelectedConnection{}, nil
}
func (*fakeCustomConnector) ResolveSelected(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
	return customconnector.SelectedConnection{}, nil, nil
}
