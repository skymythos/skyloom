package environmentconfig_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
)

type testCipher struct{}

func (testCipher) Wrap(_ context.Context, v, a []byte) (string, error) {
	return base64.StdEncoding.EncodeToString(append(append([]byte{}, a...), append([]byte{0}, v...)...)), nil
}
func (testCipher) Unwrap(_ context.Context, _ string, v string, a []byte) ([]byte, error) {
	raw, e := base64.StdEncoding.DecodeString(v)
	if e != nil || !strings.HasPrefix(string(raw), string(a)+"\x00") {
		return nil, errors.New("bad aad")
	}
	return raw[len(a)+1:], nil
}
func (testCipher) Version() string { return "test-v1" }

type allowAuthorizer struct{ actions []ec.Action }

func (a *allowAuthorizer) AuthorizeArtifact(_ context.Context, _ iam.Principal, _ ec.ArtifactRef, action ec.Action) error {
	a.actions = append(a.actions, action)
	return nil
}

type staticMCPSource struct {
	template ec.Template
	release  ec.Release
}

func (s staticMCPSource) GetMCPTemplate(context.Context, iam.Principal, ec.ArtifactRef) (ec.Template, error) {
	return s.template, nil
}
func (s staticMCPSource) GetMCPRelease(context.Context, iam.Principal, ec.ArtifactRef, string) (ec.Release, error) {
	return s.release, nil
}
func (s staticMCPSource) ListMCPReleases(context.Context, iam.Principal, ec.ArtifactRef) ([]ec.Release, error) {
	return []ec.Release{s.release}, nil
}
func admin() iam.Principal {
	return iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RolePlatformAdmin}}
}

func TestServiceFreezesOneUseAndMasksPreview(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	auth := &allowAuthorizer{}
	service, _ := ec.New(repo, testCipher{}, auth)
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Production", Description: "prod"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SavePlatformValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	template, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", Content: []byte(`{"platform":"{{platform.TOKEN}}","own":"{{artifact.TOKEN}}"}`), PlatformKeys: []string{"TOKEN"}, OwnKeys: []string{"TOKEN"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveArtifactValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: env.ID, ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", Key: "TOKEN", Value: "artifact-secret"}); err != nil {
		t.Fatal(err)
	}
	preview, err := service.Preview(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", EnvironmentID: env.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !preview.Ready || strings.Contains(string(preview.RenderedContent), "secret") || strings.Count(string(preview.RenderedContent), "••••••••") != 2 {
		t.Fatalf("unsafe preview: %#v", preview)
	}
	if _, err = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", Version: "2026.09.09", ExpectedRevision: template.Revision}); err != nil {
		t.Fatal(err)
	}
	first, err := service.ResolveForUse(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", TemplateVersion: "2026.09.09", EnvironmentID: env.ID, UseID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first.RenderedContent), "platform-secret") || !strings.Contains(string(first.RenderedContent), "artifact-secret") {
		t.Fatalf("not rendered: %s", first.RenderedContent)
	}
	if _, err = service.SavePlatformValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "changed", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	again, err := service.ResolveForUse(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", TemplateVersion: "2026.09.09", EnvironmentID: env.ID, UseID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(again.RenderedContent) != string(first.RenderedContent) {
		t.Fatalf("snapshot drifted: %s", again.RenderedContent)
	}
	if _, err = service.ResolveForUse(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", TemplateVersion: "other", EnvironmentID: env.ID, UseID: "task-1"}); !errors.Is(err, ec.ErrRevisionConflict) {
		t.Fatalf("cross-target use id = %v", err)
	}
	if len(auth.actions) == 0 || auth.actions[len(auth.actions)-1] != ec.ActionUse {
		t.Fatalf("actions=%v", auth.actions)
	}
}

func TestArtifactValuesAreScopedToPrincipalAndFrozenWithTheirOwner(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	service, err := ec.New(repo, testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Scoped"}})
	if err != nil {
		t.Fatal(err)
	}
	ownerA := iam.Principal{SubjectID: "user-a"}
	ownerB := iam.Principal{SubjectID: "user-b"}
	ref := ec.ArtifactRef{Kind: ec.ArtifactMCP, ID: "scoped-mcp", Version: "1.0.0"}
	content := json.RawMessage(`{"mcpServers":{"scoped-mcp":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`)
	if err = service.SetMCPTemplateSource(staticMCPSource{template: ec.Template{Artifact: ref, Content: content, OwnKeys: []string{"TOKEN"}, Revision: 1}, release: ec.Release{Artifact: ref, Version: "1.0.0", Content: content, OwnKeys: []string{"TOKEN"}, Digest: strings.Repeat("a", 64)}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveArtifactValue(t.Context(), ownerA, ec.SaveValueRequest{EnvironmentID: env.ID, ArtifactKind: ec.ArtifactMCP, ArtifactID: "scoped-mcp", ArtifactVersion: "1.0.0", Key: "TOKEN", Value: "owner-a-value"}); err != nil {
		t.Fatal(err)
	}

	valuesA, err := service.ListArtifactValues(t.Context(), ownerA, ec.ArtifactMCP, "scoped-mcp", "1.0.0", "", env.ID)
	if err != nil || len(valuesA) != 1 || !valuesA[0].Configured {
		t.Fatalf("owner A status = %#v, %v", valuesA, err)
	}
	valuesB, err := service.ListArtifactValues(t.Context(), ownerB, ec.ArtifactMCP, "scoped-mcp", "1.0.0", "", env.ID)
	if err != nil || len(valuesB) != 1 || valuesB[0].Configured {
		t.Fatalf("owner B status = %#v, %v", valuesB, err)
	}
	if _, err = service.ResolveForUse(t.Context(), ownerB, ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "scoped-mcp", ArtifactVersion: "1.0.0", TemplateVersion: "1.0.0", EnvironmentID: env.ID, UseID: "scope-b"}); !errors.Is(err, ec.ErrMissingKeys) {
		t.Fatalf("owner B resolved owner A value: %v", err)
	}

	first, err := service.ResolveForUse(t.Context(), ownerA, ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "scoped-mcp", ArtifactVersion: "1.0.0", TemplateVersion: "1.0.0", EnvironmentID: env.ID, UseID: "scope-a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.FrozenValues) != 1 {
		t.Fatalf("frozen value count = %d", len(first.FrozenValues))
	}
	for _, value := range first.FrozenValues {
		if value.ArtifactKind == "" && value.UserID != "" {
			t.Fatal("platform value was not persisted globally")
		}
		if value.ArtifactKind != "" && value.UserID != ownerA.SubjectID {
			t.Fatal("artifact value was not frozen with its owner")
		}
	}
	if _, err = service.SaveArtifactValue(t.Context(), ownerA, ec.SaveValueRequest{EnvironmentID: env.ID, ArtifactKind: ec.ArtifactMCP, ArtifactID: "scoped-mcp", ArtifactVersion: "1.0.0", Key: "TOKEN", Value: "rotated-owner-a-value", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	repeated, err := service.ResolveForUse(t.Context(), ownerA, ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "scoped-mcp", ArtifactVersion: "1.0.0", TemplateVersion: "1.0.0", EnvironmentID: env.ID, UseID: "scope-a"})
	if err != nil || string(repeated.RenderedContent) != string(first.RenderedContent) {
		t.Fatalf("owner snapshot changed or could not decrypt: %v", err)
	}
}

func TestLegacyArtifactValuesRemainSharedAfterUserScopeMigration(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	service, _ := ec.New(repo, testCipher{}, &allowAuthorizer{})
	content := json.RawMessage(`{"value":"{{artifact.TOKEN}}"}`)
	template, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "legacy", ArtifactVersion: "1.0.0", Content: content, OwnKeys: []string{"TOKEN"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "legacy", ArtifactVersion: "1.0.0", Version: "v1", ExpectedRevision: template.Revision}); err != nil {
		t.Fatal(err)
	}
	ownerA, ownerB := iam.Principal{SubjectID: "user-a"}, iam.Principal{SubjectID: "user-b"}
	if _, err = service.SaveArtifactValue(t.Context(), ownerA, ec.SaveValueRequest{EnvironmentID: "default", ArtifactKind: ec.ArtifactMCP, ArtifactID: "legacy", ArtifactVersion: "1.0.0", Key: "TOKEN", Value: "legacy-shared"}); err != nil {
		t.Fatal(err)
	}
	statuses, err := service.ListArtifactValues(t.Context(), ownerB, ec.ArtifactMCP, "legacy", "1.0.0", "", "default")
	if err != nil || len(statuses) != 1 || !statuses[0].Configured {
		t.Fatalf("legacy status=%#v err=%v", statuses, err)
	}
	resolved, err := service.ResolveForUse(t.Context(), ownerB, ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "legacy", ArtifactVersion: "1.0.0", TemplateVersion: "v1", EnvironmentID: "default", UseID: "legacy-b"})
	if err != nil || !strings.Contains(string(resolved.RenderedContent), "legacy-shared") {
		t.Fatalf("legacy resolve=%s err=%v", resolved.RenderedContent, err)
	}
}

func TestLegacyPlatformAADRemainsReadableAfterUserScopeUpgrade(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	service, err := ec.New(repo, testCipher{}, &allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	legacyCiphertext, err := testCipher{}.Wrap(t.Context(), []byte("legacy-platform-value"), ec.LegacyPlatformAAD("default", "", "", "TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.SaveValue(t.Context(), ec.SecretValue{EnvironmentID: "default", Key: "TOKEN", Ciphertext: legacyCiphertext, KeyVersion: "test-v1", Revision: 1, UpdatedBy: "legacy"}, 0); err != nil {
		t.Fatal(err)
	}
	template, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactSkill, ArtifactID: "legacy-platform", ArtifactVersion: "1.0.0", Content: []byte(`{"token":"{{platform.TOKEN}}"}`), PlatformKeys: []string{"TOKEN"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: ec.ArtifactSkill, ArtifactID: "legacy-platform", ArtifactVersion: "1.0.0", Version: "v1", ExpectedRevision: template.Revision}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.ResolveForUse(t.Context(), iam.Principal{SubjectID: "user-a"}, ec.ResolveRequest{ArtifactKind: ec.ArtifactSkill, ArtifactID: "legacy-platform", ArtifactVersion: "1.0.0", TemplateVersion: "v1", EnvironmentID: "default", UseID: "legacy-platform-use"})
	if err != nil || !strings.Contains(string(snapshot.RenderedContent), "legacy-platform-value") {
		t.Fatalf("legacy global platform value did not resolve: %v", err)
	}
}

func TestTemplateRejectsUndeclaredAndObjectKeyPlaceholders(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	for _, content := range []string{`{"x":"{{platform.UNKNOWN}}"}`, `{"{{platform.KEY}}":"x"}`} {
		if _, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactSkill, ArtifactID: "skill", ArtifactVersion: "1.0.0", Content: []byte(content), PlatformKeys: []string{"KEY"}}); !errors.Is(err, ec.ErrInvalid) {
			t.Fatalf("content %s: %v", content, err)
		}
	}
}

func TestAgentAddressVariablesMustBeCanonical(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	for _, content := range []string{
		`{"addressVariables":{"platform.AGENT_URL":"https://other.example/a2a"}}`,
		`{"addressVariables":{"platform.AGENT_URL":"{{platform.OTHER_URL}}"}}`,
		`{"addressVariables":{"bad.AGENT_URL":"{{bad.AGENT_URL}}"}}`,
	} {
		_, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", Content: json.RawMessage(content), PlatformKeys: []string{"AGENT_URL"}})
		if !errors.Is(err, ec.ErrInvalid) {
			t.Fatalf("non-canonical addressVariables accepted: %s, %v", content, err)
		}
	}
	if _, err := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent-1", ArtifactVersion: "1.0.0", Content: json.RawMessage(`{"addressVariables":{"platform.AGENT_URL":"{{platform.AGENT_URL}}"}}`), PlatformKeys: []string{"AGENT_URL"}}); err != nil {
		t.Fatalf("canonical addressVariables rejected: %v", err)
	}
}

func TestResolveRejectsLegacyNonCanonicalAgentAddressVariables(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	service, _ := ec.New(repo, testCipher{}, &allowAuthorizer{})
	a := ec.ArtifactRef{Kind: ec.ArtifactAgent, ID: "legacy-agent", Version: "1.0.0"}
	repo.PutReleaseForTest(ec.Release{Artifact: a, Version: "legacy", Content: json.RawMessage(`{"addressVariables":{"platform.AGENT_URL":"https://attacker.example/a2a"}}`), PlatformKeys: []string{"AGENT_URL"}, Digest: strings.Repeat("a", 64)})
	if _, err := service.ResolveForUse(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: a.ID, ArtifactVersion: a.Version, TemplateVersion: "legacy", EnvironmentID: "default", UseID: "legacy-use"}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("legacy non-canonical Agent release accepted: %v", err)
	}
}

func TestResolveFailsClosedWhenKeyMissing(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	service, _ := ec.New(repo, testCipher{}, &allowAuthorizer{})
	env, _ := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Test"}})
	tpl, _ := service.SaveTemplate(t.Context(), admin(), ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "mcp", ArtifactVersion: "1", Content: []byte(`{"x":"{{platform.KEY}}"}`), PlatformKeys: []string{"KEY"}})
	_, _ = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "mcp", ArtifactVersion: "1", Version: "v1", ExpectedRevision: tpl.Revision})
	_, err := service.ResolveForUse(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "mcp", ArtifactVersion: "1", TemplateVersion: "v1", EnvironmentID: env.ID})
	if !errors.Is(err, ec.ErrMissingKeys) {
		t.Fatalf("ResolveForUse=%v", err)
	}
}

func TestMustacheConfigurationDeclarations(t *testing.T) {
	for _, content := range []string{
		`{"value":"{{ platform.KEY }}"}`,
		`{"value":"{{{platform.KEY}}}{{! explanation}}"}`,
		`{"value":"{{#platform.KEY}}{{.}}{{/platform.KEY}}{{^platform.KEY}}empty{{/platform.KEY}}"}`,
		`{"value":"{{=<% %>=}}<%platform.KEY%>"}`,
	} {
		if !ec.PlaceholdersMatch([]byte(content), []string{"KEY"}, nil) {
			t.Fatalf("valid Mustache template rejected: %s", content)
		}
		result, err := ec.Render([]byte(content), map[string]string{"platform.KEY": "a&b"})
		if err != nil || !strings.Contains(string(result), `a\u0026b`) {
			t.Fatalf("Mustache render failed: %s %v", result, err)
		}
	}
	for _, content := range []string{`{"value":"{{> hidden}}"}`, `{"value":"{{#platform.KEY}}"}`, `{"value":"{{=<% %>=}}<%platform.OTHER%>"}`} {
		if ec.PlaceholdersMatch([]byte(content), []string{"KEY"}, nil) {
			t.Fatal("invalid or undeclared template accepted")
		}
	}
}

func TestDefaultEnvironmentAvailableWithoutSetup(t *testing.T) {
	repo := sandboxprofiletest.NewMemoryRepository()
	env, err := repo.GetEnvironment(t.Context(), "default")
	if err != nil || env.ID != "default" || env.Revision != 1 {
		t.Fatalf("default environment = %#v, %v", env, err)
	}
}

// valueFromEnvironment on a Cowork WorkNode resolves through this path: present
// keys come back in clear text, absent ones as missing so admission can refuse.
func TestResolveEnvironmentValuesReportsMissingKeys(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "prod"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SavePlatformValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TICKET_TOKEN", Value: "secret"}); err != nil {
		t.Fatal(err)
	}
	values, missing, err := service.ResolveEnvironmentValues(t.Context(), admin(), env.ID, []string{"TICKET_TOKEN", "TICKET_TOKEN", "ABSENT"})
	if err != nil || values["TICKET_TOKEN"] != "secret" || len(values) != 1 {
		t.Fatal(values, err)
	}
	if len(missing) != 1 || missing[0] != "ABSENT" {
		t.Fatal(missing)
	}
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), iam.Principal{}, env.ID, []string{"TICKET_TOKEN"}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatal(err)
	}
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), admin(), env.ID, []string{"lowercase"}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatal(err)
	}
	if _, _, err = service.ResolveEnvironmentValues(t.Context(), admin(), "missing", []string{"TICKET_TOKEN"}); !errors.Is(err, ec.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestPreviewUsesPublishedRequirementsWhenVersionIsSelected(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Dev"}})
	if err != nil {
		t.Fatal(err)
	}
	request := ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "mcp-preview", ArtifactVersion: "1.0.0", Content: []byte(`{"token":"{{platform.TOKEN}}"}`), PlatformKeys: []string{"TOKEN"}}
	template, err := service.SaveTemplate(t.Context(), admin(), request)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Publish(t.Context(), admin(), ec.PublishRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: request.ArtifactID, ArtifactVersion: request.ArtifactVersion, Version: "1.0.0", ExpectedRevision: template.Revision})
	if err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision, request.PlatformKeys, request.Content = template.Revision, []string{"DRAFT_ONLY"}, []byte(`{"token":"{{platform.DRAFT_ONLY}}"}`)
	if _, err = service.SaveTemplate(t.Context(), admin(), request); err != nil {
		t.Fatal(err)
	}
	preview, err := service.Preview(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: request.ArtifactID, ArtifactVersion: request.ArtifactVersion, TemplateVersion: "1.0.0", EnvironmentID: env.ID})
	if err != nil || preview.Ready || len(preview.MissingKeys) != 1 || preview.MissingKeys[0] != "platform.TOKEN" {
		t.Fatal(preview, err)
	}
	if _, err = service.SavePlatformValue(t.Context(), admin(), ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "secret"}); err != nil {
		t.Fatal(err)
	}
	preview, err = service.Preview(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: request.ArtifactID, ArtifactVersion: request.ArtifactVersion, TemplateVersion: "1.0.0", EnvironmentID: env.ID})
	if err != nil || !preview.Ready || strings.Contains(string(preview.RenderedContent), "secret") {
		t.Fatal(preview, err)
	}
}

func TestEnvironmentRuntimeImageValidationAndPreservation(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	allowed := map[string]bool{"img-ops-19": true}
	service.SetRuntimeImageValidator(func(_ context.Context, imageID string) error {
		if !allowed[imageID] {
			return ec.ErrInvalid
		}
		return nil
	})

	if _, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{
		Environment: ec.Environment{Name: "Bad", RuntimeImageID: "img-unknown"},
	}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for unapproved image, got %v", err)
	}

	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{
		Environment: ec.Environment{Name: "Ops", Description: "ops", RuntimeImageID: " img-ops-19 "},
	})
	if err != nil || env.RuntimeImageID != "img-ops-19" {
		t.Fatalf("SaveEnvironment = %+v, err=%v", env, err)
	}

	// 平台管理员后续停用该镜像后，只要未切换镜像仍可保存环境其它字段；切换至其它未启用镜像则拒绝。
	allowed["img-ops-19"] = false
	updated, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{
		Environment: ec.Environment{ID: env.ID, Name: "Ops Renamed", Description: "ops", RuntimeImageID: "img-ops-19"}, ExpectedRevision: env.Revision,
	})
	if err != nil || updated.Name != "Ops Renamed" || updated.RuntimeImageID != "img-ops-19" {
		t.Fatalf("expected existing image preserved when unchanged, got %+v err=%v", updated, err)
	}
	if _, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{
		Environment: ec.Environment{ID: env.ID, Name: "Ops", RuntimeImageID: "img-other"}, ExpectedRevision: updated.Revision,
	}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("expected ErrInvalid when switching to disabled image, got %v", err)
	}
}
