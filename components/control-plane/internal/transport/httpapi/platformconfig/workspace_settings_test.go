package platformconfighttp

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func workspaceHTTPFixture(t *testing.T) (*Handler, iam.Principal) {
	t.Helper()
	keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	git := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys)
	if err := git.Bootstrap(t.Context(), gitconnector.Connector{ID: "git", Name: "Git", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	gateways, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	platform := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "platform", PlatformRole: iam.PlatformRoleAdmin})
	if _, err := gateways.Save(platform, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{ID: "llm", Name: "LLM", BaseURL: "https://models.example/v1", Models: map[string]llmgateway.Model{"coding": {ProviderID: "openai", ModelID: "coding", SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateways.SaveEmbedding(platform, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{ID: "embedding", Name: "Embedding", BaseURL: "https://embedding.example/v1", Models: map[string]llmgateway.Model{"embed/model": {ProviderID: "openai", ModelID: "embed/model", EmbeddingDimension: 4}}}}); err != nil {
		t.Fatal(err)
	}
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleWorkspaceAdmin}, Memberships: []iam.Membership{{WorkspaceID: "a", Role: iam.WorkspaceAdmin}, {WorkspaceID: "b", Role: iam.WorkspaceMember}}}
	return New(Config{GitConnectors: git, LLMGateways: gateways, ModelPolicies: defaultPolicyHTTP{}}), admin
}

func TestWorkspaceGitHTTPAllowsTargetAdminAndRemovesGlobalTokenAPI(t *testing.T) {
	handler, admin := workspaceHTTPFixture(t)
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/workspace-git-credential/status?workspaceId=a", "", admin, ""), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/workspace-git-credential/set", `{"workspaceId":"a","connectorId":"git","token":"test-only-token","expectedRevision":0}`, admin, "key"), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/workspace-git-credential/status?workspaceId=b", "", admin, ""), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/workspace-git-credential/delete", `{"workspaceId":"a","connectorId":"git","expectedRevision":1}`, admin, "key"), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/platform-git-credential/status", "", admin, ""), http.StatusNotFound, "request.not_found")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/workspace-git-credential/set", `{"workspaceId":"a","connectorId":"git","token":"test-only-token","expectedRevision":0,"owner":"other"}`, admin, "key"), http.StatusBadRequest, "http.invalid_request")
}

func TestWorkspaceModelCredentialsBypassPlatformGateWithoutCatalogWrites(t *testing.T) {
	handler, admin := workspaceHTTPFixture(t)
	body := `{"workspaceId":"a","gatewayId":"llm","apiKey":"test-key","expectedRevision":0}`
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/workspace-llmcredential/set", body, admin, "key"), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/workspace-llmcredential/status?workspaceId=a", "", admin, ""), http.StatusOK, "ok")
	body = `{"workspaceId":"a","gatewayId":"llm","expectedRevision":1}`
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/workspace-llmcredential/delete", body, admin, "key"), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/llm-gateway/get", "", admin, ""), http.StatusForbidden, "auth.forbidden")
}

func TestWorkspaceEmbeddingHTTPRoutesAreRetired(t *testing.T) {
	handler, workspaceAdmin := workspaceHTTPFixture(t)
	actors := []iam.Principal{workspaceAdmin, {SubjectID: "platform", PlatformRole: iam.PlatformRoleAdmin}, {}}
	requests := []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/workspace-embedding-credential/status?workspaceId=a", ""},
		{http.MethodPost, "/api/v1/workspace-embedding-credential/set", `{"workspaceId":"a","gatewayId":"embedding","apiKey":"test-key","expectedRevision":0}`},
		{http.MethodPost, "/api/v1/workspace-embedding-credential/delete", `{"workspaceId":"a","gatewayId":"embedding","expectedRevision":1}`},
		{http.MethodGet, "/api/v1/embedding-model/list-available?workspaceId=a", ""},
	}
	for _, actor := range actors {
		for _, request := range requests {
			assertEnvelope(t, serve(handler, request.method, request.path, request.body, actor, "key"), http.StatusNotFound, "request.not_found")
		}
	}
	for _, path := range handler.Paths() {
		if strings.Contains(path, "workspace-embedding") || path == "/api/v1/embedding-model/list-available" {
			t.Fatalf("retired operation remains registered: %s", path)
		}
	}
}

func TestEmbeddingPlatformHTTPRemainsAvailableOnlyToPlatformAdmin(t *testing.T) {
	handler, workspaceAdmin := workspaceHTTPFixture(t)
	platformAdmin := iam.Principal{SubjectID: "platform", PlatformRole: iam.PlatformRoleAdmin}
	for _, path := range []string{"/api/v1/embedding-gateway/get", "/api/v1/embedding-credential/status", "/api/v1/embedding-gateway/options"} {
		assertEnvelope(t, serve(handler, http.MethodGet, path, "", workspaceAdmin, ""), http.StatusForbidden, "auth.forbidden")
		assertEnvelope(t, serve(handler, http.MethodGet, path, "", platformAdmin, ""), http.StatusOK, "ok")
	}
}

type defaultPolicyHTTP struct{ ModelPolicies }

func (defaultPolicyHTTP) GetDefault(_ context.Context, principal iam.Principal, workspaceID string) (modelpolicy.ModelPurposeSelection, error) {
	if !principal.CanAccessWorkspace(workspaceID) {
		return modelpolicy.ModelPurposeSelection{}, modelpolicy.ErrForbidden
	}
	return modelpolicy.ModelPurposeSelection{WorkspaceID: workspaceID}, nil
}
func (defaultPolicyHTTP) SelectDefault(_ context.Context, _ iam.Principal, request modelpolicy.SelectWorkspaceAgentModelRequest) (modelpolicy.ModelPurposeSelection, error) {
	return modelpolicy.ModelPurposeSelection{WorkspaceID: request.WorkspaceID, ModelKey: request.ModelKey, Revision: request.ExpectedRevision + 1}, nil
}

func TestWorkspaceDefaultHTTPAndDependencyFailures(t *testing.T) {
	handler, admin := workspaceHTTPFixture(t)
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/governance/model-default-get?workspaceId=a", "", admin, ""), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/governance/model-default-select", `{"workspaceId":"a","modelKey":"llm:coding","expectedRevision":1}`, admin, "key"), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/governance/model-default-select", `{"workspaceId":"b","modelKey":"llm:coding","expectedRevision":1}`, admin, "key"), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/governance/model-default-get?unexpected=x", "", admin, ""), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/governance/model-default-select", `{`, admin, "key"), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/workspace-git-credential/status?workspaceId=a", "", iam.Principal{}, ""), http.StatusUnauthorized, "auth.unauthenticated")
}
