package capabilityprovisioner

import (
	"errors"
	"reflect"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// builtinMarketplaceFixture 使用真实只读目录解析官方远程预设 UUID 与版本，沿用 Flow 的三阶段夹具。
func builtinMarketplaceFixture(t *testing.T) (*Provisioner, Request) {
	t.Helper()
	source := &api.Source{Type: "remote_mcp", URL: "https://tickets.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	p, request := builtinMarketplaceFixtureWithSource(t, source)
	catalog := p.marketplace.(*assetlibrary.Service)
	if _, err := catalog.SaveBuiltinMCPPolicy(t.Context(), platformAdmin(), assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: marketplaceMCPID, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return p, request
}

func builtinMarketplaceFixtureWithSource(t *testing.T, source *api.Source) (*Provisioner, Request) {
	t.Helper()
	p, _, request := marketplaceFixture(t)
	catalog, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetBuiltinMCPs([]assetlibrary.BuiltinMCPDefinition{{
		ID: marketplaceMCPID, Name: "official-tickets", DisplayName: "official-tickets",
		Releases: []assetlibrary.BuiltinMCPRelease{{Version: "1.0.0", Description: "Read tickets", AllowedTools: []string{"tickets_read__v1"}, Source: source}},
	}}); err != nil {
		t.Fatal(err)
	}
	p.UseMarketplace(catalog, "https://gateway.example")
	return p, request
}

func TestBuiltinMCPFlowProvisionerUsesRealCatalogAndGatewayLock(t *testing.T) {
	p, request := builtinMarketplaceFixture(t)
	result, err := p.Prepare(t.Context(), platformAdmin(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := sandbox.ValidateCapabilityLock(result.Lock); err == nil {
		t.Fatal("unprepared official MCP lock is executable")
	}
	if len(result.Lock.RemoteMCP) != 1 {
		t.Fatalf("remote MCP count=%d", len(result.Lock.RemoteMCP))
	}
	remote := result.Lock.RemoteMCP[0]
	if !remote.MCPGateway || remote.URL != "" || remote.ID != marketplaceMCPID || remote.ServerName != "official-tickets" || remote.Version != "1.0.0" || remote.Transport != "streamable-http" || remote.EgressProxyURL != "" || len(remote.CredentialHeaders) != 0 || len(result.MCPSecrets[remote.ID]) != 0 {
		t.Fatalf("official MCP escaped Gateway: %+v", remote)
	}
	profiles := result.Lock.StageProfiles
	if len(profiles) != 3 || !reflect.DeepEqual(profiles[0].MCP, []string{marketplaceMCPID}) || len(profiles[1].MCP) != 0 || !reflect.DeepEqual(profiles[2].MCP, profiles[0].MCP) {
		t.Fatalf("stage profiles=%+v", profiles)
	}
	resolved, err := p.marketplaceMCP(t.Context(), platformAdmin(), request.WorkspaceID, marketplaceMCPID, "1.0.0")
	if err != nil || resolved.MCP.Source.Type != "remote_mcp" || resolved.MCP.Source.URL != "https://tickets.example.test/mcp" {
		t.Fatalf("official source=%+v err=%v", resolved.MCP, err)
	}
}

func TestBuiltinMCPFlowRejectsRevokedEnterprisePolicy(t *testing.T) {
	source := &api.Source{Type: "remote_mcp", URL: "https://tickets.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	p, request := builtinMarketplaceFixtureWithSource(t, source)
	catalog := p.marketplace.(*assetlibrary.Service)
	if _, err := catalog.SaveBuiltinMCPPolicy(t.Context(), platformAdmin(), assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: marketplaceMCPID, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Prepare(t.Context(), platformAdmin(), request); err != nil {
		t.Fatalf("Prepare with enabled remote policy = %v", err)
	}
	if _, err := catalog.SaveBuiltinMCPPolicy(t.Context(), platformAdmin(), assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: marketplaceMCPID, Enabled: false, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Prepare(t.Context(), platformAdmin(), request); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("Prepare after policy revocation = %v, want forbidden", err)
	}
}

func TestBuiltinMCPFlowRequiresSelectionExactVersionAndGateway(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Provisioner, *Request)
		want   error
	}{
		{"environment", func(_ *Provisioner, r *Request) { r.ArtifactConfiguration = nil }, ErrCapabilityGap},
		{"version", func(_ *Provisioner, r *Request) { r.ArtifactConfiguration.Artifacts[0].Version = "2.0.0" }, ErrCapabilityGap},
		{"gateway", func(p *Provisioner, _ *Request) { p.gatewayURL = "" }, ErrInvalidConfig},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, request := builtinMarketplaceFixture(t)
			test.change(p, &request)
			if _, err := p.Prepare(t.Context(), platformAdmin(), request); !errors.Is(err, test.want) {
				t.Fatalf("Prepare error=%v want=%v", err, test.want)
			}
		})
	}
}
