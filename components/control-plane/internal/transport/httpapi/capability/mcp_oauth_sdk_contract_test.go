package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/generated"
)

func TestGeneratedOAuthActionsSurviveRealMarketplaceCommandLifecycle(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	cipher, err := gateway.NewAESKeyProvider("test", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetSecretCipher(t.Context(), cipher); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Marketplace: service})
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember)
	var current assetlibrary.Asset
	for _, action := range []api.MCPSourceAuthOauthClientSecretAction{api.Replace, api.Keep, api.Clear} {
		var source api.MCPSource
		oauth := map[string]any{"clientId": "shared-client", "clientSecretAction": action}
		if action == api.Replace {
			oauth["clientSecret"] = "shared-secret"
		}
		raw, _ := json.Marshal(map[string]any{"url": "https://mcp.example.test", "auth": map[string]any{"type": "oauth", "oauth": oauth}})
		if err = json.Unmarshal(raw, &source); err != nil || !source.Auth.Oauth.ClientSecretAction.Valid() {
			t.Fatal(source, err)
		}
		content, _ := json.Marshal(map[string]any{"mcpServers": map[string]api.MCPSource{"tools": source}})
		var body []byte
		path := "asset-save-draft"
		if action == api.Replace {
			path = "asset-create"
			body, _ = json.Marshal(marketplaceCreateRequest{Kind: assetlibrary.KindMCP, Name: "sdk-oauth", DisplayName: "SDK OAuth", Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Content: content})
		} else {
			body, _ = json.Marshal(marketplaceSaveRequest{AssetID: current.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: current.Revision, Content: content})
		}
		response := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/"+path, string(body), owner, "sdk-"+string(action))
		expected := 200
		if action == api.Replace {
			expected = 201
		}
		if response.Code != expected || strings.Contains(response.Body.String(), "shared-secret") {
			t.Fatalf("%s: %d %s", action, response.Code, response.Body)
		}
		var envelope struct {
			Data assetlibrary.Asset `json:"data"`
		}
		if err = json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		current = envelope.Data
		raw, _ = json.Marshal(current.Draft.Content)
		if action != api.Clear && !strings.Contains(string(raw), "clientSecretConfigured") {
			t.Fatal("secret keep projection lost")
		}
	}
	var unknown api.MCPSource
	if err = json.Unmarshal([]byte(`{"auth":{"type":"oauth","oauth":{"clientSecretAction":"unsupported"}}}`), &unknown); err != nil {
		t.Fatal(err)
	}
	if unknown.Auth.Oauth.ClientSecretAction.Valid() {
		t.Fatal("SDK accepts unknown OAuth action")
	}
}
