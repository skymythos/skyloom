package application

import (
	"context"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type stubMCPPolicyReader map[string]assetlibrary.MCPAssetPolicy

func (s stubMCPPolicyReader) EffectiveMCPAssetPolicy(_ context.Context, assetID string) (assetlibrary.MCPAssetPolicy, error) {
	pol, ok := s[assetID]
	if !ok {
		return assetlibrary.MCPAssetPolicy{}, assetlibrary.ErrNotFound
	}
	return pol, nil
}

func TestChatMCPResolverProjectsAllowAndAskHintsOnly(t *testing.T) {
	t.Parallel()
	r := chatMCPResolver{
		configurations: &composerInstallationResolver{},
		assets: stubMCPPolicyReader{
			"asset": {
				AssetID:       "asset",
				Enabled:       true,
				DefaultPolicy: assetlibrary.MCPToolPolicyAsk,
				ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{
					"search": assetlibrary.MCPToolPolicyAllow,
					"drop":   assetlibrary.MCPToolPolicyDeny,
					"write":  assetlibrary.MCPToolPolicyAsk,
				},
			},
			"disabled-asset": {
				AssetID:       "disabled-asset",
				Enabled:       false,
				DefaultPolicy: assetlibrary.MCPToolPolicyAllow,
				ToolPolicies:  map[string]assetlibrary.MCPToolExecutionPolicy{"ping": assetlibrary.MCPToolPolicyAllow},
			},
		},
	}

	servers, err := r.ResolveSelectedMCP(
		t.Context(),
		iam.Principal{SubjectID: "owner"},
		"ws",
		"message",
		&artifactruntime.Selection{
			EnvironmentID: "dev",
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "asset", Version: "1", TemplateVersion: "1"}},
		},
	)
	if err != nil || len(servers) != 1 {
		t.Fatalf("ResolveSelectedMCP = %+v, err=%v", servers, err)
	}
	srv := servers[0]
	if srv.DefaultToolPolicy != "ask" {
		t.Fatalf("expected DefaultToolPolicy=ask, got %q", srv.DefaultToolPolicy)
	}
	if srv.ToolPolicies["search"] != "allow" || srv.ToolPolicies["write"] != "ask" {
		t.Fatalf("expected allow/ask hints projected, got %#v", srv.ToolPolicies)
	}
	if _, leakedDeny := srv.ToolPolicies["drop"]; leakedDeny {
		t.Fatalf("deny policy should not be projected as permission hint: %#v", srv.ToolPolicies)
	}

	disabledServers, err := r.ResolveSelectedMCP(
		t.Context(),
		iam.Principal{SubjectID: "owner"},
		"ws",
		"message",
		&artifactruntime.Selection{
			EnvironmentID: "dev",
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "disabled-asset", Version: "1", TemplateVersion: "1"}},
		},
	)
	if err != nil || len(disabledServers) != 1 {
		t.Fatalf("ResolveSelectedMCP(disabled) = %+v, err=%v", disabledServers, err)
	}
	if disabledServers[0].DefaultToolPolicy != "" || len(disabledServers[0].ToolPolicies) != 0 {
		t.Fatalf("disabled Marketplace asset should not project allow hints, got %+v", disabledServers[0])
	}
}
