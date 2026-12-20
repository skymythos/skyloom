package environmentconfig_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestExplicitPersonalDefaultUsesTypedPersonalAndLegacyArtifactValues(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	personal, err := s.PersonalEnvironment(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	saveVariable(t, s, p, personal.ID, "TOOLS_KEY", literal("own-personal"), true, 0)
	saveVariable(t, s, p, "default", "TOOLS_KEY", literal("platform-must-not-fallback"), true, 0)
	raw := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://example.test","auth":{"type":"header"},"headers":{"X-Legacy":"{{artifact.OLD}}"},"parameterBindings":{"headers":{"X-New":{"kind":"envRef","key":"TOOLS_KEY"}}}}}}`)
	if err = s.SetMCPTemplateSource(staticMCPSource{template: ec.Template{Content: raw, OwnKeys: []string{"OLD"}}, release: ec.Release{Version: "1", Content: raw, OwnKeys: []string{"OLD"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveArtifactValue(t.Context(), p, ec.SaveValueRequest{EnvironmentID: "default", ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", Key: "OLD", Value: "legacy-personal"}); err != nil {
		t.Fatal(err)
	}
	request := ec.ResolveRequest{EnvironmentID: "default", ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", TemplateVersion: "1", WorkspaceID: "asset-workspace", UseID: "personal-use"}
	snapshot, err := s.ResolvePersonalForUse(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.EnvironmentID != personal.ID || !strings.Contains(string(snapshot.RenderedContent), "own-personal") || !strings.Contains(string(snapshot.RenderedContent), "legacy-personal") || strings.Contains(string(snapshot.RenderedContent), "must-not-fallback") {
		t.Fatalf("personal binding %s %+v", snapshot.RenderedContent, snapshot)
	}
	bob := iam.Principal{SubjectID: "bob"}
	request.UseID = "bob-use"
	if _, err = s.ResolvePersonalForUse(t.Context(), bob, request); !errors.Is(err, ec.ErrMissingKeys) {
		t.Fatalf("other user fallback %v", err)
	}
	// General resolution uses exactly its selected Environment, even if personal default exists.
	request.UseID = "general-default"
	snapshot, err = s.ResolveForUse(t.Context(), p, request)
	if err != nil || snapshot.EnvironmentID != "default" || !strings.Contains(string(snapshot.RenderedContent), "platform-must-not-fallback") {
		t.Fatalf("generic selection changed %s %v", snapshot.RenderedContent, err)
	}
	selection := &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "tools", Version: "1", TemplateVersion: "1"}}}
	payload, err := s.ResolveRuntime(t.Context(), p, "asset-workspace", "personal-runtime", selection)
	if err != nil || !strings.Contains(string(payload.Configurations[0].Content), "own-personal") {
		t.Fatalf("runtime did not map personal %v %v", payload, err)
	}
}
