package environmentconfig_test

import (
	"strings"
	"testing"

	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCurrentAgentTemplateIsUsableWithoutPublishAndKeepsFrozenRuns(t *testing.T) {
	assertCurrentAgentTemplate(t, sandboxprofiletest.NewMemoryRepository())
}

func TestPostgresCurrentAgentTemplateKeepsFrozenRuns(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := ec.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertCurrentAgentTemplate(t, repository)
}

func assertCurrentAgentTemplate(t *testing.T, repository ec.Repository) {
	t.Helper()
	service, _ := ec.New(repository, testCipher{}, &allowAuthorizer{})
	environment, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Development"}})
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(`{"label":"first","addressVariables":{"artifact.TOKEN":"{{artifact.TOKEN}}"}}`)
	template, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent", ArtifactVersion: "0.0.0-save.1", Content: content, OwnKeys: []string{"TOKEN"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SaveArtifactValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: environment.ID, ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent", ArtifactVersion: "0.0.0-save.1", Key: "TOKEN", Value: "agent-secret"})
	if err != nil {
		t.Fatal(err)
	}
	request := ec.ResolveRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent", ArtifactVersion: "0.0.0-save.1", TemplateVersion: "current", EnvironmentID: environment.ID, UseID: "first-run"}
	first, err := service.ResolveForUse(t.Context(), admin(), request)
	if err != nil || first.TemplateVersion == "current" || !strings.Contains(string(first.RenderedContent), "agent-secret") {
		t.Fatalf("current saved Agent template unavailable: %#v, %v", first, err)
	}
	request.UseID = "same-template-run"
	reused, err := service.ResolveForUse(t.Context(), admin(), request)
	if err != nil || reused.TemplateVersion != first.TemplateVersion {
		t.Fatalf("current template snapshot is not idempotent: %#v, %v", reused, err)
	}
	changed := []byte(strings.ReplaceAll(string(content), "first", "second"))
	_, err = service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent", ArtifactVersion: "0.0.0-save.1", Content: changed, OwnKeys: []string{"TOKEN"}, ExpectedRevision: template.Revision})
	if err != nil {
		t.Fatal(err)
	}
	request.UseID = "second-run"
	second, err := service.ResolveForUse(t.Context(), admin(), request)
	if err != nil || second.TemplateVersion == first.TemplateVersion || !strings.Contains(string(second.RenderedContent), "second") {
		t.Fatalf("saved Agent template did not update: %#v, %v", second, err)
	}
	request.UseID = "first-run"
	replayed, err := service.ResolveForUse(t.Context(), admin(), request)
	if err != nil || replayed.TemplateVersion != first.TemplateVersion || string(replayed.RenderedContent) != string(first.RenderedContent) {
		t.Fatalf("saved Agent run source drifted: %#v, %v", replayed, err)
	}
}
