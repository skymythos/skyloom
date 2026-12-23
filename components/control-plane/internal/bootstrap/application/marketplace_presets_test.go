package application

import (
	"bytes"
	"slices"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestOAuthMCPPresetsUseOfficialReadOnlySourcesAndGateway(t *testing.T) {
	for _, test := range []struct {
		name, endpoint string
		scopes         []string
	}{
		{"linear", "https://mcp.linear.app/mcp/readonly", []string{"read"}},
		{"jira", "https://mcp.atlassian.com/v2/mcp", []string{"read:me", "read:account", "offline_access", "read:jira:agent-interface", "search:jira:agent-interface"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newBuiltinConsumerFixture(t)
			ref := automation.CapabilityRef{Kind: "mcp", AssetID: officialMCPID(test.name), Version: "1.0.0"}
			resolved, err := f.catalog.ResolveCapability(t.Context(), f.owner, "ws", ref)
			if err != nil || resolved.MCP == nil {
				t.Fatal(resolved, err)
			}
			f.resolved = resolved
			source := resolved.MCP.Source
			if source.Type != "remote_mcp" || source.URL != test.endpoint || source.Transport != "streamable-http" || source.Auth.Type != "oauth" || source.Auth.OAuth == nil || source.Auth.OAuth.ClientID != "" || source.Auth.OAuth.ClientSecret != "" || !slices.Equal(source.Auth.OAuth.Scopes, test.scopes) {
				t.Fatalf("unexpected OAuth preset: %+v", source)
			}
			payload, err := f.environments.ResolveRuntime(t.Context(), f.owner, "ws", "oauth-preset-run", f.selection())
			if err != nil || len(payload.Configurations) != 1 || !payload.Configurations[0].MCPGateway {
				t.Fatal(payload, err)
			}
			binding := <-f.gatewayCalls
			if binding.OwnerUserID != f.owner.SubjectID || binding.WorkspaceID != "ws" || binding.AssetID != ref.AssetID || binding.Source.URL != test.endpoint || !slices.Equal(binding.Source.Auth.OAuth.Scopes, test.scopes) {
				t.Fatalf("OAuth preset lost its binding: %+v", binding)
			}
			raw := payload.Configurations[0].Content
			if bytes.Contains(raw, []byte(test.endpoint)) || !bytes.Contains(raw, []byte(f.gatewayOrigin)) {
				t.Fatal("OAuth preset bypassed Gateway")
			}
		})
	}
}

func TestContext7PresetUsesOfficialRemoteToolsWithoutSecrets(t *testing.T) {
	f := newBuiltinConsumerFixture(t)
	ref := automation.CapabilityRef{Kind: "mcp", AssetID: officialMCPID("context7"), Version: "1.0.0"}
	resolved, err := f.catalog.ResolveCapability(t.Context(), f.owner, "ws", ref)
	if err != nil || resolved.MCP == nil {
		t.Fatal(resolved, err)
	}
	f.resolved = resolved
	source := resolved.MCP.Source
	if resolved.Name != "context7" || source.Type != "remote_mcp" || source.URL != "https://mcp.context7.com/mcp" || source.Transport != "streamable-http" || source.Auth.Type != "none" || len(source.Headers) != 0 || !slices.Equal(source.AllowedTools, []string{"resolve-library-id", "query-docs"}) {
		t.Fatalf("unexpected Context7 preset: %+v", source)
	}
	asset, err := f.catalog.Get(t.Context(), f.owner, ref.AssetID)
	if err != nil || !asset.Builtin || asset.Scope != assetlibrary.ScopePublic || asset.LatestVersion != ref.Version || len(asset.Releases) != 1 {
		t.Fatal(asset, err)
	}
	keys, err := assetlibrary.MCPArtifactKeys(asset.Releases[0].Content)
	if err != nil || len(keys) != 0 {
		t.Fatal("keyless preset required credentials", keys, err)
	}
	payload, err := f.environments.ResolveRuntime(t.Context(), f.owner, "ws", "context7-run", f.selection())
	if err != nil || len(payload.Configurations) != 1 || !payload.Configurations[0].MCPGateway {
		t.Fatal(payload, err)
	}
	binding := <-f.gatewayCalls
	if binding.OwnerUserID != f.owner.SubjectID || binding.WorkspaceID != "ws" || binding.AssetID != ref.AssetID || binding.Version != ref.Version || binding.Source.URL != source.URL || !slices.Equal(binding.Source.AllowedTools, source.AllowedTools) {
		t.Fatalf("wrong Gateway binding: %+v", binding)
	}
	raw := payload.Configurations[0].Content
	if bytes.Contains(raw, []byte(source.URL)) || !bytes.Contains(raw, []byte(f.gatewayOrigin)) || !bytes.Contains(raw, []byte("builtin-consumer-lease")) {
		t.Fatalf("runtime bypassed Gateway: %s", raw)
	}
	if err := f.catalog.SetBuiltinMCPs(officialMCPs()); err != nil {
		t.Fatal("preset registration is not idempotent", err)
	}
}

func TestGitHubOAuthPresetRendersPersonalAppOnlyIntoGateway(t *testing.T) {
	f := newBuiltinConsumerFixture(t)
	ref := automation.CapabilityRef{Kind: "mcp", AssetID: officialMCPID("github"), Version: "1.0.0"}
	resolved, err := f.catalog.ResolveCapability(t.Context(), f.owner, "ws", ref)
	if err != nil || resolved.MCP == nil {
		t.Fatal(resolved, err)
	}
	f.resolved = resolved
	if resolved.MCP.Source.URL != "https://api.githubcopilot.com/mcp/readonly" {
		t.Fatal("wrong GitHub endpoint")
	}
	for key, value := range map[string]string{"GITHUB_CLIENT_ID": "personal-app", "GITHUB_CLIENT_SECRET": "personal-secret"} {
		_, err = f.environments.SaveArtifactValue(t.Context(), f.owner, environmentconfig.SaveValueRequest{EnvironmentID: "default", ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: ref.AssetID, ArtifactVersion: ref.Version, Key: key, Value: value})
		if err != nil {
			t.Fatal(err)
		}
	}
	payload, err := f.environments.ResolveRuntime(t.Context(), f.owner, "ws", "github-run", f.selection())
	if err != nil || len(payload.Configurations) != 1 {
		t.Fatal(payload, err)
	}
	binding := <-f.gatewayCalls
	if binding.OwnerUserID != f.owner.SubjectID || binding.WorkspaceID != "ws" || binding.Source.Auth.OAuth.ClientID != "personal-app" || binding.Source.Auth.OAuth.ClientSecret != "personal-secret" {
		t.Fatal("personal OAuth app was not rendered into scoped Gateway binding")
	}
	raw := payload.Configurations[0].Content
	if bytes.Contains(raw, []byte("personal-")) || bytes.Contains(raw, []byte("githubcopilot")) || !bytes.Contains(raw, []byte(f.gatewayOrigin)) {
		t.Fatal("OAuth app leaked into runtime")
	}
}
