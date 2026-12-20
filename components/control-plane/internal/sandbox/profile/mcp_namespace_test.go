package environmentconfig_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type namespaceMCPSource struct{ content map[string]json.RawMessage }

func (s namespaceMCPSource) GetMCPTemplate(_ context.Context, _ iam.Principal, ref ec.ArtifactRef) (ec.Template, error) {
	raw, ok := s.content[ref.ID]
	if !ok {
		return ec.Template{}, ec.ErrNotFound
	}
	return ec.Template{Artifact: ref, Content: raw}, nil
}
func (s namespaceMCPSource) GetMCPRelease(ctx context.Context, p iam.Principal, ref ec.ArtifactRef, version string) (ec.Release, error) {
	template, err := s.GetMCPTemplate(ctx, p, ref)
	return ec.Release{Artifact: ref, Content: template.Content, Version: version}, err
}
func (s namespaceMCPSource) ListMCPReleases(ctx context.Context, p iam.Principal, ref ec.ArtifactRef) ([]ec.Release, error) {
	release, err := s.GetMCPRelease(ctx, p, ref, ref.Version)
	return []ec.Release{release}, err
}
func TestNamespaceConflictRefusesEnvironmentAndRuntimeEvenWithConfiguredValue(t *testing.T) {
	service, repo := variableService(t)
	p := admin()
	ids := []string{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"}
	source := namespaceMCPSource{content: map[string]json.RawMessage{ids[0]: json.RawMessage(`{"mcpServers":{"weather":{"url":"https://mcp.example.test","auth":{"type":"query"},"parameterBindings":{"query":{"key":{"kind":"envRef","key":"WEATHER_API_KEY"}}}}}}`), ids[1]: json.RawMessage(`{"mcpServers":{"weather-api":{"url":"https://mcp.example.test","auth":{"type":"query"},"parameterBindings":{"query":{"key":{"kind":"envRef","key":"WEATHER_API_KEY"}}}}}}`)}}
	if err := service.SetMCPTemplateSource(source); err != nil {
		t.Fatal(err)
	}
	catalog := &stubCatalog{known: map[string]ec.ResolvedCapability{}}
	capabilities := []ec.Capability{}
	refs := []automation.CapabilityRef{}
	selected := []artifactruntime.Binding{}
	for i, id := range ids {
		ref := automation.CapabilityRef{Kind: "mcp", AssetID: id, Version: "1.0.0"}
		refs = append(refs, ref)
		catalog.known[ref.String()] = ec.ResolvedCapability{Name: []string{"weather", "weather-api"}[i], Digest: strings.Repeat("a", 64)}
		capabilities = append(capabilities, ec.Capability{Kind: "mcp", Ref: ref.String()})
		selected = append(selected, artifactruntime.Binding{Kind: "mcp", ID: id, Version: "1.0.0", TemplateVersion: "1.0.0"})
	}
	if err := service.SetCapabilityResolver(catalog); err != nil {
		t.Fatal(err)
	}
	_, err := service.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Conflict", WorkspaceID: "ws", Capabilities: capabilities}})
	var conflict *api.EnvironmentKeyConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("environment admitted conflicting MCP definitions: %v", err)
	}
	// Simulate an upgraded environment whose assets were created in separate scopes.
	env, err := repo.SaveEnvironment(t.Context(), ec.Environment{ID: "old-env", Name: "Old", WorkspaceID: "ws", Revision: 1, Capabilities: capabilities, CapabilitiesConfigured: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	saveVariable(t, service, p, env.ID, "WEATHER_API_KEY", literal("configured"), true, 0)
	if err = service.ValidateMCPNamespace(t.Context(), p, "ws", refs[:1]); err != nil {
		t.Fatalf("one selected MCP rejected: %v", err)
	}
	_, err = service.ResolveRuntime(t.Context(), p, "ws", "namespace-conflict", &artifactruntime.Selection{EnvironmentID: env.ID, Artifacts: selected})
	if !errors.As(err, &conflict) {
		t.Fatalf("configured value bypassed runtime collision: %v", err)
	}
	refs[1].Kind = "skill"
	if err = service.ValidateMCPNamespace(t.Context(), p, "ws", refs); err != nil {
		t.Fatalf("Skill explicit sharing was blocked: %v", err)
	}
}
