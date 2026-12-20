package capabilityprovisioner

import (
	"encoding/json"
	"strings"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func resolvedGatewayAsset() ResolvedAsset {
	return ResolvedAsset{Kind: "mcp", ID: marketplaceMCPID, Name: "issues", Version: "1.0.0", Digest: strings.Repeat("a", 64), URL: "http://mcp-gateway.fusion.svc:8093/mcp/" + strings.Repeat("b", 64), Headers: map[string]string{"Authorization": "Bearer gateway-only"}, Required: true, MCPGateway: true}
}

func TestPrepareResolvedGatewayUsesOnlyTrustedBindingAndLease(t *testing.T) {
	p, _ := newProvisioner(t, standardDefinitions())
	p.UseMarketplace(nil, "http://mcp-gateway.fusion.svc:8093")
	asset := resolvedGatewayAsset()
	result, err := p.PrepareResolved("task-gateway-assets", "managed-role", Result{}, []ResolvedAsset{asset})
	if err != nil {
		t.Fatal(err)
	}
	if err = sandbox.ValidateCapabilityLock(result.Lock); err != nil {
		t.Fatal(err)
	}
	remote := result.Lock.RemoteMCP[0]
	if !remote.MCPGateway || remote.URL != asset.URL || remote.EndpointPath != "/mcp" || remote.HealthPath != "/healthz" || remote.EgressProxyURL != "" || remote.EgressProxyTokenEnv != "" || remote.EgressProxyTaskID != "" {
		t.Fatalf("Gateway lowering changed: %#v", remote)
	}
	if len(remote.CredentialHeaders) != 1 || len(result.MCPSecrets[asset.ID]) != 1 || string(result.MCPSecrets[asset.ID][remote.CredentialHeaders["Authorization"]]) != "Bearer gateway-only" {
		t.Fatal("Gateway lease was lost or mixed with source credentials")
	}
	body, _ := json.Marshal(result.Lock)
	if strings.Contains(string(body), "gateway-only") {
		t.Fatal("Gateway lease persisted in lock")
	}
}

func TestPrepareResolvedRejectsForgedGatewayClaims(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Provisioner, *ResolvedAsset)
	}{
		{"unconfigured", func(p *Provisioner, _ *ResolvedAsset) { p.gatewayURL = "" }},
		{"origin", func(_ *Provisioner, a *ResolvedAsset) { a.URL = "https://other.example/mcp/" + strings.Repeat("b", 64) }},
		{"path", func(_ *Provisioner, a *ResolvedAsset) { a.URL = "http://mcp-gateway.fusion.svc:8093/other" }},
		{"short id", func(_ *Provisioner, a *ResolvedAsset) { a.URL = "http://mcp-gateway.fusion.svc:8093/mcp/abc" }},
		{"query", func(_ *Provisioner, a *ResolvedAsset) { a.URL += "?token=x" }},
		{"empty query", func(_ *Provisioner, a *ResolvedAsset) { a.URL += "?" }},
		{"escaped path", func(_ *Provisioner, a *ResolvedAsset) { a.URL = strings.Replace(a.URL, "/mcp/", "/%6dcp/", 1) }},
		{"source header", func(_ *Provisioner, a *ResolvedAsset) { a.Headers["X-Upstream-Token"] = "source-private" }},
		{"missing lease", func(_ *Provisioner, a *ResolvedAsset) { a.Headers = nil }},
		{"bare token", func(_ *Provisioner, a *ResolvedAsset) { a.Headers["Authorization"] = "token" }},
		{"empty bearer", func(_ *Provisioner, a *ResolvedAsset) { a.Headers["Authorization"] = "Bearer " }},
		{"invalid bearer", func(_ *Provisioner, a *ResolvedAsset) { a.Headers["Authorization"] = "Bearer token\x00" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, _ := newProvisioner(t, standardDefinitions())
			p.UseMarketplace(nil, "http://mcp-gateway.fusion.svc:8093")
			asset := resolvedGatewayAsset()
			test.change(p, &asset)
			if _, err := p.PrepareResolved("task-gateway-assets", "managed-role", Result{}, []ResolvedAsset{asset}); err == nil {
				t.Fatal("forged Gateway asset accepted")
			}
		})
	}
}
