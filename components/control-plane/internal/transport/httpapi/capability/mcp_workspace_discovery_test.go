package capabilityhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gatewayclient "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type testEnvCipher struct{}

func (testEnvCipher) Version() string { return "v1" }
func (testEnvCipher) Wrap(_ context.Context, plain, _ []byte) (string, error) {
	return string(plain), nil
}
func (testEnvCipher) Unwrap(_ context.Context, _, wrapped string, _ []byte) ([]byte, error) {
	return []byte(wrapped), nil
}

type testAllowAuthorizer struct{}

func (testAllowAuthorizer) AuthorizeArtifact(context.Context, iam.Principal, environmentconfig.ArtifactRef, environmentconfig.Action) error {
	return nil
}

type marketplaceMCPTemplateBridge struct {
	assets *assetlibrary.Service
}

func (b marketplaceMCPTemplateBridge) GetMCPTemplate(ctx context.Context, p iam.Principal, ref environmentconfig.ArtifactRef) (environmentconfig.Template, error) {
	asset, err := b.assets.Get(ctx, p, ref.ID)
	if err != nil {
		return environmentconfig.Template{}, environmentconfig.ErrNotFound
	}
	for _, rel := range asset.Releases {
		if rel.Version == ref.Version || ref.Version == "current" && rel.Version == asset.LatestVersion {
			return environmentconfig.Template{Artifact: ref, Content: rel.Content, Revision: 1}, nil
		}
	}
	return environmentconfig.Template{}, environmentconfig.ErrNotFound
}

func (b marketplaceMCPTemplateBridge) GetMCPRelease(ctx context.Context, p iam.Principal, ref environmentconfig.ArtifactRef, version string) (environmentconfig.Release, error) {
	asset, err := b.assets.Get(ctx, p, ref.ID)
	if err != nil {
		return environmentconfig.Release{}, environmentconfig.ErrNotFound
	}
	target := version
	if target == "current" {
		target = asset.LatestVersion
	}
	for _, rel := range asset.Releases {
		if rel.Version == target {
			return environmentconfig.Release{Artifact: ref, Version: rel.Version, Content: rel.Content, Digest: rel.Digest}, nil
		}
	}
	return environmentconfig.Release{}, environmentconfig.ErrNotFound
}

func (b marketplaceMCPTemplateBridge) ListMCPReleases(context.Context, iam.Principal, environmentconfig.ArtifactRef) ([]environmentconfig.Release, error) {
	return nil, nil
}

func TestWorkspaceSharedMCPDiscoveryUsesWorkspaceEnvironmentAndEmployeeAllowlist(t *testing.T) {
	owner := iam.Principal{
		SubjectID:    "user-owner",
		WorkspaceIDs: []string{"ws-fin"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-fin", Role: iam.WorkspaceAdmin}},
	}
	up := mcp.NewServer(&mcp.Implementation{Name: "erp", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "verify_sales_owner", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "shared-workspace-erp-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	upstreamURL, _ := url.Parse(upstream.URL)

	mgmtToken := strings.Repeat("m", 32)
	fakeGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+mgmtToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v1/discover":
			var body struct {
				Source struct {
					Headers map[string]string `json:"headers"`
				} `json:"source"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Source.Headers["X-Api-Key"] != "shared-workspace-erp-key" {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "upstream_http_error", "upstreamStatus": 401})
				return
			}
			_ = upstreamURL
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connectionId": "conn-shared-erp",
				"authStatus":   "not_required",
				"tools":        []map[string]any{{"name": "verify_sales_owner", "inputSchema": map[string]any{"type": "object"}}},
			})
		case "/v1/tool-catalog":
			var body struct {
				Source struct {
					Headers map[string]string `json:"headers"`
				} `json:"source"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Source.Headers["X-Api-Key"] != "shared-workspace-erp-key" {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "upstream_http_error", "upstreamStatus": 401})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connectionId": "conn-shared-erp",
				"authStatus":   "not_required",
				"allowedTools": nil,
				"tools":        []map[string]any{{"name": "verify_sales_owner", "inputSchema": map[string]any{"type": "object"}}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fakeGateway.Close)
	gwClient, err := gatewayclient.New(fakeGateway.URL, mgmtToken)
	if err != nil {
		t.Fatal(err)
	}

	marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	mcpContent := `{"mcpServers":{"erp":{"url":"https://erp.example.test/mcp","auth":{"type":"header"},"parameterBindings":{"headers":{"X-Api-Key":{"kind":"envRef","key":"ERP_API_KEY"}}}}}}`
	draft, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{
		Kind:        assetlibrary.KindMCP,
		Name:        "erp",
		DisplayName: "ERP 账单查询服务",
		Scope:       assetlibrary.ScopeWorkspace,
		WorkspaceID: "ws-fin",
		Content:     []byte(mcpContent),
	})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), owner, assetlibrary.PublishRequest{
		AssetID:          draft.ID,
		Scope:            assetlibrary.ScopeWorkspace,
		Version:          "1.0.0",
		Notes:            "v1",
		ExpectedRevision: draft.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}

	envSvc, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), testEnvCipher{}, testAllowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	envSvc.SetMCPGateway(gwClient)
	if err := envSvc.SetMCPTemplateSource(marketplaceMCPTemplateBridge{assets: marketplace}); err != nil {
		t.Fatal(err)
	}
	wsEnv, err := envSvc.SaveEnvironment(t.Context(), owner, environmentconfig.SaveEnvironmentRequest{
		Environment: environmentconfig.Environment{
			WorkspaceID: "ws-fin",
			Name:        "默认托管环境",
			Description: "工作区共享连接环境",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	secretVal := "shared-workspace-erp-key"
	if _, err := envSvc.SaveVariable(t.Context(), owner, environmentconfig.SaveVariableRequest{
		EnvironmentID:      wsEnv.ID,
		Key:                "ERP_API_KEY",
		Binding:            binding.Value{Kind: "literal", Value: &secretVal, Secret: true},
		Secret:             true,
		AllowedEmployeeIDs: []string{"emp-audit"},
	}); err != nil {
		t.Fatal(err)
	}

	handler := New(Config{
		Marketplace:      marketplace,
		MCPConfiguration: envSvc,
	}).WithMCPPolicy(mcpendpoint.Policy{AllowPlaintext: true})

	personalModeBody := `{"assetId":"` + published.ID + `","workspaceId":"ws-fin","version":"1.0.0","environmentId":"default","credentialMode":"obo"}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, mcpDiscoveryPath, personalModeBody, owner, "idem-personal"), http.StatusUnprocessableEntity, "marketplace.mcp.missing_parameters")

	unauthEmpBody := `{"assetId":"` + published.ID + `","workspaceId":"ws-fin","version":"1.0.0","environmentId":"default","credentialMode":"workspace","employeeId":"emp-legal"}`
	recUnauth := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, unauthEmpBody, owner, "idem-unauth")
	assertCapabilityEnvelope(t, recUnauth, http.StatusUnprocessableEntity, "marketplace.mcp.missing_parameters")
	var unauthPayload struct {
		Data struct {
			EmployeeID       string   `json:"employeeId"`
			UnauthorizedKeys []string `json:"unauthorizedKeys"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recUnauth.Body.Bytes(), &unauthPayload); err != nil {
		t.Fatal(err)
	}
	if unauthPayload.Data.EmployeeID != "emp-legal" || len(unauthPayload.Data.UnauthorizedKeys) != 1 || unauthPayload.Data.UnauthorizedKeys[0] != "ERP_API_KEY" {
		t.Fatalf("expected unauthorized employee metadata, got %+v", unauthPayload.Data)
	}

	sharedAuthBody := `{"assetId":"` + published.ID + `","workspaceId":"ws-fin","version":"1.0.0","environmentId":"default","credentialMode":"workspace","employeeId":"emp-audit"}`
	recAuth := serveCapability(handler, http.MethodPost, mcpDiscoveryPath, sharedAuthBody, owner, "idem-shared")
	if recAuth.Code != http.StatusOK {
		t.Fatalf("expected workspace shared discovery to succeed without personal key, got %d: %s", recAuth.Code, recAuth.Body.String())
	}
	recCatalog := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/mcp-tool-catalog", sharedAuthBody, owner, "idem-catalog")
	if recCatalog.Code != http.StatusOK {
		t.Fatalf("expected workspace shared tool-catalog to succeed without personal key, got %d: %s", recCatalog.Code, recCatalog.Body.String())
	}
}
