package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assets "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	worknodes "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	provision "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestManagedRoleSourcesRenderThroughGatewayAndKeepOnlyLease(t *testing.T) {
	for _, source := range []api.Source{
		{Type: "remote_mcp", URL: "https://upstream.example/mcp", Headers: map[string]string{"Authorization": "Bearer {{artifact.TOKEN}}"}, Auth: api.Authentication{Type: "header"}},
		{Type: "openapi", Document: `{"openapi":"3.1.0","info":{"title":"fixture","version":"1"},"servers":[{"url":"https://upstream.example"}],"paths":{}}`, Auth: api.Authentication{Type: "none"}},
		{Type: "remote_mcp", URL: "https://upstream.example/mcp", Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: "client", ClientSecret: "{{artifact.CLIENT_SECRET}}"}}},
	} {
		t.Run(source.Type+"/"+source.Auth.Type, func(t *testing.T) { testManagedGatewaySource(t, source) })
	}
}

func testManagedGatewaySource(t *testing.T, source api.Source) {
	t.Helper()
	owner := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	seen := make(chan api.BindingRequest, 1)
	const lease = "Bearer managed-gateway-lease"
	const managementToken = "management-token-with-at-least-32-characters"
	var origin string
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/bindings" {
			if r.Header.Get("Authorization") != "Bearer "+managementToken {
				t.Error("management identity lost")
			}
			var request api.BindingRequest
			if json.NewDecoder(r.Body).Decode(&request) != nil {
				t.Error("invalid preparation request")
			}
			seen <- request
			_ = json.NewEncoder(w).Encode(api.Prepared{ConnectionID: strings.Repeat("a", 64), URL: origin + "/mcp/" + strings.Repeat("a", 64), Headers: map[string]string{"Authorization": lease}, AuthStatus: "ready"})
			return
		}
		if r.URL.Path != "/mcp/"+strings.Repeat("a", 64) || r.Header.Get("Authorization") != lease {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"gateway tool called"}]}}`))
	}))
	t.Cleanup(endpoint.Close)
	origin = strings.Replace(endpoint.URL, "127.0.0.1", "localhost", 1)
	t.Setenv("FUSION_MCP_GATEWAY_URL", origin)
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", managementToken)
	blobs := &managedAssetBlobs{values: map[string][]byte{}}
	legacy, err := registry.New(registry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := assets.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(map[string]any{"mcpServers": map[string]api.Source{"issues": source}})
	asset := publishManagedTestAsset(t, catalog, owner, assets.KindMCP, "issues", content, nil)
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	parameters, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher, appenv.ArtifactAuthorizer{Agents: catalog})
	if err != nil {
		t.Fatal(err)
	}
	parameters.SetMCPAssetPolicyReader(catalog)
	if err = parameters.SetMCPTemplateSource(appenv.MarketplaceMCPTemplateSource{Assets: catalog}); err != nil {
		t.Fatal(err)
	}
	client, err := mcpgateway.New(origin, managementToken)
	if err != nil {
		t.Fatal(err)
	}
	parameters.SetMCPGateway(client)
	for key, value := range map[string]string{"TOKEN": "source-private-token", "CLIENT_SECRET": "oauth-private-secret"} {
		if source.Auth.Type == "header" && key != "TOKEN" || source.Auth.Type == "oauth" && key != "CLIENT_SECRET" || source.Auth.Type == "none" {
			continue
		}
		if _, err = parameters.SaveArtifactValue(t.Context(), owner, environmentconfig.SaveValueRequest{EnvironmentID: artifactruntime.DefaultEnvironmentID, ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: asset.ID, ArtifactVersion: "1.0.0", Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := provision.New(provision.Config{WorkNodes: worknodes.NewMemory(), Capabilities: legacy, Blobs: blobs, TokenKey: bytes.Repeat([]byte("k"), 32), RegistryBaseURL: "https://registry.example", EgressProxyURL: "http://egress.example"})
	if err != nil {
		t.Fatal(err)
	}
	p.UseMarketplace(catalog, origin)
	ref := assets.ManagedCapabilityReference{Kind: "mcp", AssetID: asset.ID, Name: "issues", Version: "1.0.0", Digest: "sha256:" + asset.Releases[0].Digest}
	preparer := managedRoleCapabilityPreparer{provisioner: p, assets: managedRoleAssetDependencies{catalog: catalog, configurations: parameters}}
	result, err := preparer.Prepare(t.Context(), owner, managedRolePreparationRequest{TaskID: "task-managed-gateway", WorkspaceID: "ws", ReleaseID: "role-release", ReleaseDigest: "role-digest", Role: &assets.ManagedRoleSpec{AgentKind: assets.AgentExecutionManagedRole, SchemaVersion: "v1", Instructions: "Use issues", CapabilityRefs: []assets.ManagedCapabilityReference{ref}}})
	if err != nil {
		t.Fatal(err)
	}
	prepared := <-seen
	if prepared.OwnerUserID != "owner" || prepared.WorkspaceID != "ws" || prepared.EnvironmentID != artifactruntime.DefaultEnvironmentID || prepared.AssetID != asset.ID || prepared.Version != "1.0.0" || prepared.Source.Type != source.Type || prepared.Source.Auth.Type != source.Auth.Type {
		t.Fatalf("Gateway binding lost exact owner/source identity: %#v", prepared)
	}
	if source.Auth.Type == "header" && prepared.Source.Headers["Authorization"] != "Bearer source-private-token" {
		t.Fatal("header source was not rendered")
	}
	if source.Auth.Type == "oauth" && prepared.Source.Auth.OAuth.ClientSecret != "oauth-private-secret" {
		t.Fatal("OAuth source was not rendered")
	}
	result, err = prepareManagedRoleEgress(t.Context(), owner, managedruntime.StartRequest{}, result, nil, nil, "", "", ownerConnectorLease{})
	if err != nil {
		t.Fatal("pure Gateway required CONNECT dependencies", err)
	}
	if err = sandbox.ValidateCapabilityLock(result.Lock); err != nil {
		t.Fatal(err)
	}
	remote := result.Lock.RemoteMCP[0]
	if !remote.MCPGateway || remote.EndpointPath != "/mcp" || remote.HealthPath != "/healthz" || remote.EgressProxyURL != "" || len(result.MCPSecrets[remote.ID]) != 1 {
		t.Fatal("invalid Gateway sidecar lock", remote)
	}
	encoded, _ := json.Marshal(result.Lock)
	if bytes.Contains(encoded, []byte("private")) || bytes.Contains(encoded, []byte("managed-gateway-lease")) {
		t.Fatal("source or Gateway credentials leaked into lock")
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, remote.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"issues","arguments":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", string(result.MCPSecrets[remote.ID][remote.CredentialHeaders["Authorization"]]))
	response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("gateway tool called")) {
		t.Fatal("prepared Gateway lease could not call tool", response.StatusCode, err)
	}
}

type managedGatewayRuntimeFixture struct{ payload artifactruntime.Payload }

func (f managedGatewayRuntimeFixture) ResolveRuntime(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error) {
	return f.payload, nil
}

func TestManagedGatewayMarkerAndSourceReplacementAreStrict(t *testing.T) {
	t.Setenv("FUSION_MCP_GATEWAY_URL", "https://gateway.example")
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", "management")
	catalog, ref, principal := managedAssetFixture()
	for _, test := range []struct {
		name, url string
		marker    bool
	}{
		{"unmarked replacement", "https://other.example/mcp", false},
		{"unmarked gateway", "https://gateway.example/mcp/" + strings.Repeat("a", 64), false},
		{"wrong origin", "https://other.example/mcp/" + strings.Repeat("a", 64), true},
		{"wrong path", "https://gateway.example/arbitrary", true},
		{"short id", "https://gateway.example/mcp/abc", true},
		{"query", "https://gateway.example/mcp/" + strings.Repeat("a", 64) + "?q=x", true},
		{"empty query", "https://gateway.example/mcp/" + strings.Repeat("a", 64) + "?", true},
		{"escaped path", "https://gateway.example/%6dcp/" + strings.Repeat("a", 64), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			content, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"issues": map[string]any{"url": test.url, "headers": map[string]string{"Authorization": "Bearer lease"}}}})
			binding := artifactruntime.Binding{Kind: "mcp", ID: ref.AssetID, Version: ref.Version, TemplateVersion: ref.Version}
			runtime := managedGatewayRuntimeFixture{payload: artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{Binding: binding, MCPGateway: test.marker, Content: content}}}}
			p := managedRoleCapabilityPreparer{assets: managedRoleAssetDependencies{configurations: runtime}}
			if _, err := p.renderAssetMCP(t.Context(), principal, managedRolePreparationRequest{WorkspaceID: "ws", TaskID: "task-marker"}, ref, catalog.resolved); err == nil {
				t.Fatal("forged marker or source replacement accepted")
			}
		})
	}
}

func TestManagedMCPRuntimeKeepsBindingNameAndHeaderValidation(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	request := managedRolePreparationRequest{WorkspaceID: "ws", TaskID: "task-runtime-payload"}
	if _, err := (managedRoleCapabilityPreparer{}).renderAssetMCP(t.Context(), principal, request, ref, catalog.resolved); err == nil {
		t.Fatal("missing runtime resolver accepted")
	}
	for _, test := range []struct {
		name   string
		change func(*artifactruntime.Configuration, *assets.ResolvedCapability)
	}{
		{"version", func(c *artifactruntime.Configuration, _ *assets.ResolvedCapability) { c.Binding.Version = "2.0.0" }},
		{"malformed", func(c *artifactruntime.Configuration, _ *assets.ResolvedCapability) { c.Content = []byte(`{`) }},
		{"server name", func(c *artifactruntime.Configuration, _ *assets.ResolvedCapability) {
			c.Content = bytes.ReplaceAll(c.Content, []byte(`"issues"`), []byte(`"other"`))
		}},
		{"release metadata", func(_ *artifactruntime.Configuration, r *assets.ResolvedCapability) { r.MCP = nil }},
		{"headers", func(c *artifactruntime.Configuration, _ *assets.ResolvedCapability) {
			c.Content = []byte(`{"mcpServers":{"issues":{"url":"https://mcp.example.com/mcp","headers":{"Authorization":"bad\nvalue"}}}}`)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			configuration := artifactruntime.Configuration{Binding: artifactruntime.Binding{Kind: "mcp", ID: ref.AssetID, Version: ref.Version, TemplateVersion: ref.Version}, Content: []byte(`{"mcpServers":{"issues":{"url":"https://mcp.example.com/mcp","headers":{"Authorization":"Bearer personal"}}}}`)}
			resolved := catalog.resolved
			test.change(&configuration, &resolved)
			p := managedRoleCapabilityPreparer{assets: managedRoleAssetDependencies{configurations: managedGatewayRuntimeFixture{payload: artifactruntime.Payload{Configurations: []artifactruntime.Configuration{configuration}}}}}
			if _, err := p.renderAssetMCP(t.Context(), principal, request, ref, resolved); err == nil {
				t.Fatal("changed runtime payload accepted")
			}
		})
	}
}

func managedGatewayLockFixture() (sandbox.RemoteMCPLock, sandbox.SecretMaterial) {
	const environment = "FUSION_ARTIFACT_MCP_0123456789ABCDEF"
	return sandbox.RemoteMCPLock{MCPGateway: true, ID: "gateway", ServerName: "issues", Version: "1.0.0", URL: "https://gateway.example/mcp/" + strings.Repeat("a", 64), Transport: "streamable-http", ProxyPort: 18100, EndpointPath: "/mcp", HealthPath: "/healthz", CredentialHeaders: map[string]string{"Authorization": environment}}, sandbox.SecretMaterial{environment: []byte("Bearer lease")}
}

func TestManagedGatewayEgressRejectsLegacyInjectionAndPreservesMixedSources(t *testing.T) {
	t.Setenv("FUSION_MCP_GATEWAY_URL", "https://gateway.example")
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", "management")
	for _, test := range []struct {
		name   string
		change func(*provision.Result)
	}{
		{"origin", func(r *provision.Result) {
			r.Lock.RemoteMCP[0].URL = "https://other.example/mcp/" + strings.Repeat("a", 64)
		}},
		{"egress", func(r *provision.Result) { r.Lock.RemoteMCP[0].EgressProxyURL = "http://oldproxy.example" }},
		{"connector slots", func(r *provision.Result) { r.Lock.RemoteMCP[0].ConnectorSlots = []string{"issues"} }},
		{"connector binding", func(r *provision.Result) {
			r.Lock.ConnectorBindings = []sandbox.ConnectorBindingLock{{CapabilityID: "gateway", Slot: "issues"}}
		}},
		{"source secret", func(r *provision.Result) { r.MCPSecrets["gateway"]["UPSTREAM_TOKEN"] = []byte("private") }},
		{"missing lease", func(r *provision.Result) { r.MCPSecrets["gateway"] = nil }},
		{"invalid lease", func(r *provision.Result) {
			r.MCPSecrets["gateway"]["FUSION_ARTIFACT_MCP_0123456789ABCDEF"] = []byte("source-token")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			remote, material := managedGatewayLockFixture()
			r := provision.Result{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{remote}}, MCPSecrets: map[string]sandbox.SecretMaterial{"gateway": material}}
			test.change(&r)
			if _, err := prepareManagedRoleEgress(t.Context(), identity.Principal{}, managedruntime.StartRequest{}, r, nil, nil, "", "", ownerConnectorLease{}); !errors.Is(err, managedruntime.ErrInvalid) {
				t.Fatal("invalid Gateway injection accepted", err)
			}
		})
	}
	remote, material := managedGatewayLockFixture()
	result := provision.Result{Lock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{remote, {ID: "ordinary", URL: "https://ordinary.example/mcp"}}, ConnectorBindings: []sandbox.ConnectorBindingLock{{CapabilityID: "ordinary", Slot: "existing", ConnectorID: "connector", Revision: 1}}}, MCPSecrets: map[string]sandbox.SecretMaterial{"gateway": material}}
	principal := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	input := managedruntime.StartRequest{Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", EnvironmentGeneration: 3}}
	proxy := &managedProxyFixture{}
	value, err := prepareManagedRoleEgress(t.Context(), principal, input, result, principalEnvironment{}, proxy, "10.2.1.5", "0.0.0.0:8082", ownerConnectorLease{})
	if err != nil || len(proxy.authorities) != 1 || proxy.authorities[0] != "https://ordinary.example" || value.Lock.RemoteMCP[0].EgressProxyURL != "" || len(value.Lock.ConnectorBindings) != 1 {
		t.Fatal("mixed Gateway/ordinary egress changed", err)
	}
}
