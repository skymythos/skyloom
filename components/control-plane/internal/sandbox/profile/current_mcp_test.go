package environmentconfig_test

import (
	"context"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
)

type savedMCPSource struct {
	current  string
	releases map[string]ec.Release
}

func (s *savedMCPSource) GetMCPTemplate(_ context.Context, _ iam.Principal, ref ec.ArtifactRef) (ec.Template, error) {
	r := s.releases[s.current]
	return ec.Template{Artifact: ref, Content: r.Content, OwnKeys: r.OwnKeys, Revision: 1}, nil
}

func (s *savedMCPSource) GetMCPRelease(_ context.Context, _ iam.Principal, ref ec.ArtifactRef, version string) (ec.Release, error) {
	if version == "current" {
		version = s.current
	}
	r, ok := s.releases[version]
	if !ok {
		return ec.Release{}, ec.ErrNotFound
	}
	r.Artifact = ref
	return r, nil
}

func (s *savedMCPSource) ListMCPReleases(ctx context.Context, p iam.Principal, ref ec.ArtifactRef) ([]ec.Release, error) {
	r, err := s.GetMCPRelease(ctx, p, ref, "current")
	return []ec.Release{r}, err
}

func TestCurrentMCPKeepsPersonalValuesAndFreezesExactSavedSource(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Development"}})
	if err != nil {
		t.Fatal(err)
	}
	source := &savedMCPSource{current: "save-1", releases: map[string]ec.Release{
		"save-1": {Version: "save-1", Digest: "first", Content: []byte(`{"mcpServers":{"tools":{"url":"https://first.example.test","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`), OwnKeys: []string{"TOKEN"}},
		"save-2": {Version: "save-2", Digest: "second", Content: []byte(`{"mcpServers":{"tools":{"url":"https://second.example.test","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`), OwnKeys: []string{"TOKEN"}},
	}}
	_ = service.SetMCPTemplateSource(source)
	_, err = service.SaveArtifactValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: env.ID, ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "current", Key: "TOKEN", Value: "personal-secret"})
	if err != nil {
		t.Fatal(err)
	}
	request := ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "current", TemplateVersion: "current", EnvironmentID: env.ID, UseID: "first-run"}
	first, err := service.ResolveForUse(t.Context(), admin(), request)
	if err != nil || first.TemplateVersion != "save-1" {
		t.Fatalf("first source = %#v, %v", first, err)
	}
	source.current = "save-2"
	request.UseID = "second-run"
	second, err := service.ResolveForUse(t.Context(), admin(), request)
	if err != nil || second.TemplateVersion != "save-2" || !strings.Contains(string(second.RenderedContent), "second.example.test") || !strings.Contains(string(second.RenderedContent), "personal-secret") {
		t.Fatalf("credentials did not survive save: %#v, %v", second, err)
	}
	request.UseID = "first-run"
	replayed, err := service.ResolveForUse(t.Context(), admin(), request)
	if err != nil || replayed.TemplateVersion != first.TemplateVersion || string(replayed.RenderedContent) != string(first.RenderedContent) {
		t.Fatalf("old run source drifted: %#v, %v", replayed, err)
	}
}
