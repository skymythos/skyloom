package platformconfighttp

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestModelListDefaultIsAvailableToWorkspaceMembers(t *testing.T) {
	registry, admin := modelDefaultRegistry(t, true)
	roles := []iam.Principal{
		{SubjectID: "member", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}},
		{SubjectID: "workspace-admin", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}},
		{SubjectID: "operator", PlatformRole: iam.PlatformRoleOperations, WorkspaceIDs: []string{"workspace-a"}},
		{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin, WorkspaceIDs: []string{"workspace-a"}},
	}
	for _, principal := range roles {
		t.Run(principal.SubjectID, func(t *testing.T) {
			handler := New(Config{LLMGateways: registry})
			assertDefaultModel(t, handler, principal, "coding")
		})
	}
	if selected, err := registry.GetPlatformAgentModel(admin); err != nil || selected.Model != "coding" {
		t.Fatalf("platform selection changed: %#v, %v", selected, err)
	}
}

func TestModelListDefaultUsesWorkspaceOverrideAndPlatformInheritance(t *testing.T) {
	registry, _ := modelDefaultRegistry(t, true)
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}}
	defaults := &workspaceModelDefault{key: "platform:other"}
	if err := registry.SetWorkspaceDefaults(defaults); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{LLMGateways: registry})
	assertDefaultModel(t, handler, member, "other")
	if defaults.workspace != "workspace-a" || defaults.subject != "member" {
		t.Fatalf("default lookup scope = %#v", defaults)
	}
	page := serve(handler, http.MethodGet, "/api/v1/model/list-available?workspaceId=workspace-a&page=2&size=1", "", member, "")
	envelope := assertEnvelope(t, page, http.StatusOK, "ok")
	items := envelope.Data.([]any)
	if envelope.Total == nil || *envelope.Total != 2 || len(items) != 1 || items[0].(map[string]any)["isDefault"] != true {
		t.Fatalf("paginated default = %#v, total=%v", items, envelope.Total)
	}
	defaults.key = ""
	assertDefaultModel(t, handler, member, "coding")
	defaults.err = errors.New("preference storage unavailable")
	assertDefaultModel(t, handler, member, "")
}

func TestModelListDefaultDoesNotExposeUnavailablePreferences(t *testing.T) {
	registry, _ := modelDefaultRegistry(t, true)
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}}
	handler := New(Config{LLMGateways: registry, Models: modelDefaultAuthorizer{denied: "coding"}})
	items := assertDefaultModel(t, handler, member, "")
	if len(items) != 1 || items[0]["logicalName"] != "other" {
		t.Fatalf("unauthorized default exposed: %#v", items)
	}
	defaults := &workspaceModelDefault{key: "platform:absent"}
	if err := registry.SetWorkspaceDefaults(defaults); err != nil {
		t.Fatal(err)
	}
	assertDefaultModel(t, New(Config{LLMGateways: registry}), member, "")
	defaults.key = "platform:other"
	items = assertDefaultModel(t, handler, member, "other")
	if len(items) != 1 {
		t.Fatalf("filtered directory = %#v", items)
	}
}

func TestModelListWithoutWorkspaceDoesNotReadPreferences(t *testing.T) {
	registry, _ := modelDefaultRegistry(t, false)
	defaults := &workspaceModelDefault{key: "platform:other"}
	if err := registry.SetWorkspaceDefaults(defaults); err != nil {
		t.Fatal(err)
	}
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}}
	handler := New(Config{LLMGateways: registry})
	assertDefaultModel(t, handler, member, "other")
	defaults.calls = 0
	response := serve(handler, http.MethodGet, "/api/v1/model/list-available", "", member, "")
	assertEnvelope(t, response, http.StatusOK, "ok")
	if defaults.calls != 0 || strings.Contains(response.Body.String(), "isDefault") {
		t.Fatalf("unscoped directory read preference: calls=%d, body=%s", defaults.calls, response.Body.String())
	}
	defaults.key = ""
	assertDefaultModel(t, handler, member, "")
}

func TestModelListDefaultPreservesAuthorizationAndDirectoryFailures(t *testing.T) {
	registry, _ := modelDefaultRegistry(t, true)
	defaults := &workspaceModelDefault{key: "platform:other"}
	if err := registry.SetWorkspaceDefaults(defaults); err != nil {
		t.Fatal(err)
	}
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}}
	handler := New(Config{LLMGateways: registry})
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/model/list-available?workspaceId=workspace-b", "", member, ""), http.StatusForbidden, "auth.forbidden")
	if defaults.calls != 0 {
		t.Fatal("default read before workspace authorization")
	}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/llm-agent-model/get", "", member, ""), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/llm-agent-model/select", `{"gatewayId":"platform","model":"other","expectedRevision":1}`, member, "select-default"), http.StatusForbidden, "auth.forbidden")
	failing := New(Config{LLMGateways: unavailableModelDirectory{LLMGateway: registry}})
	assertEnvelope(t, serve(failing, http.MethodGet, "/api/v1/model/list-available?workspaceId=workspace-a", "", member, ""), http.StatusInternalServerError, "gateway.operation_failed")
	if defaults.calls != 0 {
		t.Fatal("default read after directory failure")
	}
}

func modelDefaultRegistry(t *testing.T, selectDefault bool) (*llmgateway.Registry, context.Context) {
	t.Helper()
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin})
	protocol := runnerv1.ModelProtocolOpenAIResponses
	_, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
		ID: "platform", Name: "Gateway", BaseURL: "https://gateway.example/v1", Protocols: []runnerv1.ModelProtocol{protocol},
		Models: map[string]llmgateway.Model{
			"coding": {ProviderID: "compatible", ModelID: "coding", Protocol: protocol},
			"other":  {ProviderID: "compatible", ModelID: "other", Protocol: protocol},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "platform", APIKey: "test-only-default-secret"}); err != nil {
		t.Fatal(err)
	}
	if selectDefault {
		if _, err := registry.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: "platform", Model: "coding"}); err != nil {
			t.Fatal(err)
		}
	}
	return registry, admin
}

func assertDefaultModel(t *testing.T, handler *Handler, principal iam.Principal, expected string) []map[string]any {
	t.Helper()
	response := serve(handler, http.MethodGet, "/api/v1/model/list-available?workspaceId=workspace-a", "", principal, "")
	envelope := assertEnvelope(t, response, http.StatusOK, "ok")
	if strings.Contains(response.Body.String(), "test-only-default-secret") || strings.Contains(response.Body.String(), "apiKey") || strings.Contains(response.Body.String(), "ciphertext") {
		t.Fatalf("model directory leaked a credential: %s", response.Body.String())
	}
	items, ok := envelope.Data.([]any)
	if !ok {
		t.Fatalf("model directory = %#v", envelope.Data)
	}
	projected := make([]map[string]any, 0, len(items))
	defaults := make([]string, 0)
	for _, item := range items {
		model, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("model = %#v", item)
		}
		projected = append(projected, model)
		if model["isDefault"] == true {
			defaults = append(defaults, model["logicalName"].(string))
		}
	}
	if expected == "" && len(defaults) != 0 || expected != "" && (len(defaults) != 1 || defaults[0] != expected) {
		t.Fatalf("default models = %#v, want %q", defaults, expected)
	}
	return projected
}

type workspaceModelDefault struct {
	key, workspace, subject string
	err                     error
	calls                   int
}

func (d *workspaceModelDefault) DefaultModelKey(ctx context.Context, workspace string) (string, error) {
	d.calls++
	d.workspace = workspace
	principal, _ := iam.PrincipalFromContext(ctx)
	d.subject = principal.SubjectID
	return d.key, d.err
}

type modelDefaultAuthorizer struct{ denied string }

func (a modelDefaultAuthorizer) AuthorizeTaskModel(_ context.Context, _ iam.Principal, _, _, model string) error {
	if model == a.denied {
		return errors.New("model denied")
	}
	return nil
}

type unavailableModelDirectory struct{ LLMGateway }

func (unavailableModelDirectory) ListAvailable(context.Context) ([]llmgateway.AvailableGateway, error) {
	return nil, errors.New("directory storage unavailable")
}
