package application

import (
	"bytes"
	"encoding/json"
	"errors"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type builtinConsumerFixture struct {
	owner         identity.Principal
	catalog       *assets.Service
	environments  *environmentconfig.Service
	resolved      assets.ResolvedCapability
	gatewayCalls  chan api.BindingRequest
	gatewayOrigin string
}

func newBuiltinConsumerFixture(t *testing.T) builtinConsumerFixture {
	t.Helper()
	const token = "builtin-consumer-management-token-32-chars"
	const lease = "Bearer builtin-consumer-lease"
	var origin string
	seen := make(chan api.BindingRequest, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/bindings" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var request api.BindingRequest
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		seen <- request
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.Prepared{
			ConnectionID: strings.Repeat("a", 64), URL: origin + "/mcp/" + strings.Repeat("a", 64),
			Headers: map[string]string{"Authorization": lease}, AuthStatus: "not_required",
		})
	}))
	t.Cleanup(server.Close)
	origin = strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	t.Setenv("FUSION_MCP_GATEWAY_URL", origin)
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", token)
	owner := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	catalog, err := assets.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	definitions := officialMCPs()
	if err := catalog.SetBuiltinMCPs(definitions); err != nil {
		t.Fatal(err)
	}
	openBuiltinPoliciesForTest(t, catalog)
	resolved, err := catalog.ResolveCapability(t.Context(), owner, "ws", automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: definitions[0].ID, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	environments, err := environmentconfig.New(sandboxprofiletest.NewMemoryRepository(), cipher, appenv.ArtifactAuthorizer{Agents: catalog})
	if err != nil {
		t.Fatal(err)
	}
	environments.SetMCPAssetPolicyReader(catalog)
	if err := environments.SetMCPTemplateSource(appenv.MarketplaceMCPTemplateSource{Assets: catalog}); err != nil {
		t.Fatal(err)
	}
	if err := environments.SetCapabilityResolver(appenv.EnvironmentCapabilityResolver{Assets: catalog}); err != nil {
		t.Fatal(err)
	}
	client, err := mcpgateway.New(origin, token)
	if err != nil {
		t.Fatal(err)
	}
	environments.SetMCPGateway(client)
	return builtinConsumerFixture{owner: owner, catalog: catalog, environments: environments, resolved: resolved, gatewayCalls: seen, gatewayOrigin: origin}
}

func (f builtinConsumerFixture) selection() *artifactruntime.Selection {
	return &artifactruntime.Selection{EnvironmentID: artifactruntime.DefaultEnvironmentID, Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: f.resolved.Ref.AssetID, Version: "1.0.0", TemplateVersion: "1.0.0"}}}
}

func assertBuiltinGatewayBinding(t *testing.T, request api.BindingRequest, fixture builtinConsumerFixture) {
	t.Helper()
	if request.OwnerUserID != fixture.owner.SubjectID || request.WorkspaceID != "ws" || request.EnvironmentID != artifactruntime.DefaultEnvironmentID || request.AssetID != fixture.resolved.Ref.AssetID || request.Version != "1.0.0" {
		t.Fatalf("wrong builtin identity: %+v", request)
	}
	source := request.Source
	if source.Type != "remote_mcp" || source.URL != "https://mcp.context7.com/mcp" || len(source.Headers) != 0 || source.Auth.Type != "none" || source.Auth.OAuth != nil || source.Document != "" || source.Command != "" || source.Transport != "streamable-http" || len(source.AllowedTools) == 0 {
		t.Fatalf("official preset source was changed: %+v", source)
	}
}

func TestBuiltinMCPEnvironmentAndChatReceiveOnlyGatewayLease(t *testing.T) {
	f := newBuiltinConsumerFixture(t)
	selection := f.selection()
	payload, err := f.environments.ResolveRuntime(t.Context(), f.owner, "ws", "message", selection)
	if err != nil || len(payload.Configurations) != 1 || !payload.Configurations[0].MCPGateway {
		t.Fatalf("runtime payload=%+v err=%v", payload, err)
	}
	assertBuiltinGatewayBinding(t, <-f.gatewayCalls, f)
	raw := payload.Configurations[0].Content
	if bytes.Contains(raw, []byte("https://mcp.context7.com/mcp")) || !bytes.Contains(raw, []byte("builtin-consumer-lease")) {
		t.Fatalf("runtime payload leaked upstream URL or lost lease: %s", raw)
	}
	servers, err := (chatMCPResolver{configurations: f.environments}).ResolveSelectedMCP(t.Context(), f.owner, "ws", "message-chat", selection)
	if err != nil || len(servers) != 1 || !strings.HasPrefix(servers[0].URL, f.gatewayOrigin+"/mcp/") || len(servers[0].Headers) != 1 || servers[0].Headers[0].Value != "Bearer builtin-consumer-lease" {
		t.Fatalf("chat MCP=%+v err=%v", servers, err)
	}
	assertBuiltinGatewayBinding(t, <-f.gatewayCalls, f)
}

func TestBuiltinMCPManagedRoleUsesGatewayLease(t *testing.T) {
	f := newBuiltinConsumerFixture(t)
	blobs := &managedAssetBlobs{values: map[string][]byte{}}
	legacy, err := registry.New(registry.NewMemory(), blobs)
	if err != nil {
		t.Fatal(err)
	}
	p, err := provision.New(provision.Config{
		WorkNodes: worknodes.NewMemory(), Capabilities: legacy, Blobs: blobs,
		TokenKey: bytes.Repeat([]byte("k"), 32), RegistryBaseURL: "https://registry.example", EgressProxyURL: "http://egress.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	p.UseMarketplace(f.catalog, f.gatewayOrigin)
	ref := assets.ManagedCapabilityReference{
		Kind: "mcp", AssetID: f.resolved.Ref.AssetID, Name: f.resolved.Name,
		Version: "1.0.0", Digest: "sha256:" + f.resolved.Digest,
	}
	preparer := managedRoleCapabilityPreparer{provisioner: p, assets: managedRoleAssetDependencies{catalog: f.catalog, configurations: f.environments}}
	result, err := preparer.Prepare(t.Context(), f.owner, managedRolePreparationRequest{
		TaskID: "task-builtin-managed", WorkspaceID: "ws", ReleaseID: "role-release", ReleaseDigest: "role-digest",
		Role: &assets.ManagedRoleSpec{AgentKind: assets.AgentExecutionManagedRole, SchemaVersion: "v1", Instructions: "Use official tools", CapabilityRefs: []assets.ManagedCapabilityReference{ref}},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertBuiltinGatewayBinding(t, <-f.gatewayCalls, f)
	if err := sandbox.ValidateCapabilityLock(result.Lock); err != nil {
		t.Fatal(err)
	}
	if len(result.Lock.RemoteMCP) != 1 || !result.Lock.RemoteMCP[0].MCPGateway || len(result.MCPSecrets[ref.AssetID]) != 1 {
		t.Fatalf("managed Role lost Gateway lease: %+v", result)
	}
	encoded, _ := json.Marshal(result.Lock)
	if bytes.Contains(encoded, []byte("builtin-consumer-lease")) || bytes.Contains(encoded, []byte("https://mcp.context7.com/mcp")) {
		t.Fatalf("managed lock leaked secret or upstream URL: %s", encoded)
	}
	if _, err := prepareManagedRoleEgress(t.Context(), f.owner, managedruntime.StartRequest{}, result, nil, nil, "", "", ownerConnectorLease{}); err != nil {
		t.Fatalf("pure Gateway should need no egress proxy: %v", err)
	}
}

func TestWorkspaceEnvironmentRequiresExplicitRemotePresetListing(t *testing.T) {
	f := newBuiltinConsumerFixture(t)
	env, err := f.environments.SaveEnvironment(t.Context(), f.owner, environmentconfig.SaveEnvironmentRequest{
		Environment: environmentconfig.Environment{WorkspaceID: "ws", Name: "VIP-TEST", Capabilities: []environmentconfig.Capability{}},
	})
	if err != nil || !env.CapabilitiesConfigured {
		t.Fatalf("save workspace env: %+v, %v", env, err)
	}

	context7ID := officialMCPID("context7")
	unlistedRemote := &artifactruntime.Selection{
		EnvironmentID: env.ID,
		Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: context7ID, Version: "1.0.0", TemplateVersion: "1.0.0"}},
	}
	if _, err := f.environments.ResolveRuntime(t.Context(), f.owner, "ws", "use-context7-unlisted", unlistedRemote); !errors.Is(err, environmentconfig.ErrForbidden) {
		t.Fatalf("unlisted official remote preset was not forbidden: %v", err)
	}

	env.Capabilities = []environmentconfig.Capability{{Kind: "mcp", Ref: "mcp/" + context7ID + "@1.0.0"}}
	env, err = f.environments.SaveEnvironment(t.Context(), f.owner, environmentconfig.SaveEnvironmentRequest{Environment: env, ExpectedRevision: env.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if payload, err := f.environments.ResolveRuntime(t.Context(), f.owner, "ws", "use-context7-listed", unlistedRemote); err != nil || len(payload.Configurations) != 1 {
		t.Fatalf("listed remote preset failed: payload=%+v err=%v", payload, err)
	}
	<-f.gatewayCalls
}
