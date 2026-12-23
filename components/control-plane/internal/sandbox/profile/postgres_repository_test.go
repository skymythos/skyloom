package environmentconfig_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type allowArtifacts struct{}

func (allowArtifacts) AuthorizeArtifact(context.Context, iam.Principal, ec.ArtifactRef, ec.Action) error {
	return nil
}

type marketplaceMCPSource struct {
	template ec.Template
	release  ec.Release
}

func (s marketplaceMCPSource) GetMCPTemplate(_ context.Context, _ iam.Principal, ref ec.ArtifactRef) (ec.Template, error) {
	if ref.ID != s.template.Artifact.ID {
		return ec.Template{}, ec.ErrNotFound
	}
	return s.template, nil
}
func (s marketplaceMCPSource) GetMCPRelease(_ context.Context, _ iam.Principal, ref ec.ArtifactRef, _ string) (ec.Release, error) {
	if ref.ID != s.release.Artifact.ID {
		return ec.Release{}, ec.ErrNotFound
	}
	return s.release, nil
}
func (s marketplaceMCPSource) ListMCPReleases(_ context.Context, _ iam.Principal, ref ec.ArtifactRef) ([]ec.Release, error) {
	if ref.ID != s.release.Artifact.ID {
		return nil, ec.ErrNotFound
	}
	return []ec.Release{s.release}, nil
}
func TestPostgresEnvironmentConfigurationLifecycle(t *testing.T) {
	dsn := os.Getenv("FUSION_ENVIRONMENT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FUSION_ENVIRONMENT_TEST_DATABASE_URL to isolated test PostgreSQL")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo, err := ec.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatalf("migration not idempotent: %v", err)
	}
	defaultEnv, err := repo.GetEnvironment(ctx, "default")
	if err != nil || defaultEnv.ID != "default" || defaultEnv.Revision < 1 {
		t.Fatalf("default environment missing after idempotent migration: %#v, %v", defaultEnv, err)
	}
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := ec.New(repo, cipher, allowArtifacts{})
	if err != nil {
		t.Fatal(err)
	}
	p := iam.Principal{SubjectID: "postgres-test", Roles: []iam.Role{iam.RolePlatformAdmin}}
	other := iam.Principal{SubjectID: "postgres-other"}
	assetRef := ec.ArtifactRef{Kind: ec.ArtifactMCP, ID: "marketplace-user-scoped", Version: "1.0.0"}
	assetContent := json.RawMessage(`{"mcpServers":{"marketplace-user-scoped":{"url":"https://mcp.example.test","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`)
	if err = service.SetMCPTemplateSource(marketplaceMCPSource{template: ec.Template{Artifact: assetRef, Content: assetContent, OwnKeys: []string{"TOKEN"}, Revision: 1}, release: ec.Release{Artifact: assetRef, Version: "1.0.0", Content: assetContent, OwnKeys: []string{"TOKEN"}, Digest: strings.Repeat("a", 64)}}); err != nil {
		t.Fatal(err)
	}
	env, err := service.SaveEnvironment(ctx, p, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "integration"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveEnvironment(ctx, p, ec.SaveEnvironmentRequest{Environment: env, ExpectedRevision: env.Revision + 2}); !errors.Is(err, ec.ErrRevisionConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	secret := "private-quote-\"-newline\n-value"
	if _, err = service.SavePlatformValue(ctx, p, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: secret}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SavePlatformValue(ctx, p, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "stale"}); !errors.Is(err, ec.ErrRevisionConflict) {
		t.Fatalf("value CAS: %v", err)
	}
	draft, err := service.SaveTemplate(ctx, p, ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "test-mcp-" + env.ID, ArtifactVersion: "1.0.0", Content: json.RawMessage(`{"token":"{{platform.TOKEN}}","endpoint":"{{artifact.ENDPOINT}}"}`), PlatformKeys: []string{"TOKEN"}, OwnKeys: []string{"ENDPOINT"}})
	if err != nil {
		t.Fatal(err)
	}
	request := ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "test-mcp-" + env.ID, ArtifactVersion: "1.0.0", EnvironmentID: env.ID, TemplateVersion: "1.0.0", UseID: "use-" + env.ID}
	previewRequest := request
	previewRequest.TemplateVersion = "" // Preview the saved draft before its first publication.
	preview, err := service.Preview(ctx, p, previewRequest)
	if err != nil || preview.Ready || len(preview.MissingKeys) != 1 {
		t.Fatalf("missing key preview: %+v %v", preview, err)
	}
	if _, err = service.SaveArtifactValue(ctx, p, ec.SaveValueRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "test-mcp-" + env.ID, ArtifactVersion: "1.0.0", EnvironmentID: env.ID, Key: "ENDPOINT", Value: "https://test.example"}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveArtifactValue(ctx, p, ec.SaveValueRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: assetRef.ID, ArtifactVersion: assetRef.Version, EnvironmentID: env.ID, Key: "TOKEN", Value: "marketplace-owner-secret"}); err != nil {
		t.Fatal(err)
	}
	newValues, err := service.ListArtifactValues(ctx, other, ec.ArtifactMCP, assetRef.ID, assetRef.Version, "", env.ID)
	if err != nil || len(newValues) != 1 || newValues[0].Configured {
		t.Fatalf("another user saw Marketplace MCP value: %#v, %v", newValues, err)
	}
	if _, err = service.ResolveForUse(ctx, other, ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: assetRef.ID, ArtifactVersion: assetRef.Version, TemplateVersion: assetRef.Version, EnvironmentID: env.ID, UseID: "marketplace-other-" + env.ID}); !errors.Is(err, ec.ErrMissingKeys) {
		t.Fatalf("another user resolved Marketplace MCP value: %v", err)
	}
	otherValues, err := service.ListArtifactValues(ctx, other, ec.ArtifactMCP, "test-mcp-"+env.ID, "1.0.0", "", env.ID)
	if err != nil || len(otherValues) != 1 || !otherValues[0].Configured {
		t.Fatalf("legacy shared artifact value disappeared: %#v, %v", otherValues, err)
	}
	publication := ec.PublishRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "test-mcp-" + env.ID, ArtifactVersion: "1.0.0", Version: "1.0.0", ExpectedRevision: draft.Revision}
	if _, err = service.Publish(ctx, p, publication); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Publish(ctx, p, publication); !errors.Is(err, ec.ErrVersionExists) {
		t.Fatalf("release overwritten: %v", err)
	}
	snap, err := service.ResolveForUse(ctx, p, request)
	if err != nil {
		t.Fatal(err)
	}
	var rendered map[string]string
	if json.Unmarshal(snap.RenderedContent, &rendered) != nil || rendered["token"] != secret {
		t.Fatal("runtime render differs from persisted configuration")
	}
	for _, value := range snap.FrozenValues {
		if value.ArtifactKind != "" && value.UserID != "" {
			t.Fatal("legacy artifact snapshot unexpectedly changed ownership")
		}
		if value.ArtifactKind == "" && value.UserID != "" {
			t.Fatal("platform snapshot was not global")
		}
	}
	stored, err := repo.GetSnapshotByUseID(ctx, p.SubjectID, request.UseID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.RenderedContent) > 0 || len(stored.Values) > 0 {
		t.Fatal("plaintext snapshot fields persisted")
	}
	var persisted string
	if err = pool.QueryRow(ctx, `SELECT row_to_json(v)::text FROM environment_config_values v WHERE environment_id=$1 AND key='TOKEN'`, env.ID).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(persisted, "private-quote") {
		t.Fatal("plaintext secret found in SQL")
	}
	if _, err = service.SavePlatformValue(ctx, p, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "TOKEN", Value: "rotated", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	// 重开连接和领域服务后，同次使用仍取历史密文快照。
	pool2, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool2.Close()
	repo2, _ := ec.NewPostgresRepository(pool2)
	service2, _ := ec.New(repo2, cipher, allowArtifacts{})
	repeated, err := service2.ResolveForUse(ctx, p, request)
	if err != nil || repeated.Digest != snap.Digest || string(repeated.RenderedContent) != string(snap.RenderedContent) {
		t.Fatalf("snapshot drift after reopen: %v", err)
	}
	another, err := service2.SaveEnvironment(ctx, p, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "another"}})
	if err != nil {
		t.Fatal(err)
	}
	changed := request
	changed.EnvironmentID = another.ID
	if _, err = service2.ResolveForUse(ctx, p, changed); !errors.Is(err, ec.ErrRevisionConflict) {
		t.Fatalf("use ID crossed target: %v", err)
	}
}

type fixedCatalog struct{}

func (fixedCatalog) ResolveCapability(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (ec.ResolvedCapability, error) {
	return ec.ResolvedCapability{Ref: ref, Name: ref.Kind + "-asset", Digest: strings.Repeat(ref.Version[:1], 64)}, nil
}

const (
	pgSkill = "skill/0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.2.0"
	pgMCP   = "mcp/2d8b4e3a-9c6f-4e3d-9b5a-4f7c8d9e0a1b@0.4.1"
)

func TestPostgresEnvironmentCapabilitiesRoundTrip(t *testing.T) {
	dsn := os.Getenv("FUSION_ENVIRONMENT_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = pgtest.Isolated(t)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo, err := ec.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatalf("migration not idempotent: %v", err)
	}
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := ec.New(repo, cipher, allowArtifacts{})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetCapabilityResolver(fixedCatalog{}); err != nil {
		t.Fatal(err)
	}
	p := iam.Principal{SubjectID: "postgres-test", Roles: []iam.Role{iam.RolePlatformAdmin}}
	// Pre-existing rows (default environment) read back with the new columns.
	defaultEnv, err := repo.GetEnvironment(ctx, "default")
	if err != nil || len(defaultEnv.Capabilities) != 0 || defaultEnv.Instructions != "" {
		t.Fatalf("default environment = %#v, %v", defaultEnv, err)
	}
	env, err := service.SaveEnvironment(ctx, p, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "capabilities", Instructions: "回答用中文", Capabilities: []ec.Capability{
		{Kind: ec.CapabilityKindSkill, Ref: pgSkill, WorkspaceID: "ws-1"},
		{Kind: ec.CapabilityKindMCP, Ref: pgMCP},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := service.ResolveEnvironmentCapabilities(ctx, p, env.ID)
	if err != nil || stored.Revision != env.Revision || stored.Instructions != "回答用中文" || len(stored.Capabilities) != 2 {
		t.Fatalf("stored = %#v, %v", stored, err)
	}
	if got := stored.Capabilities[0]; got != (ec.Capability{Kind: "skill", Name: "skill-asset", Ref: pgSkill, Digest: strings.Repeat("1", 64), WorkspaceID: "ws-1"}) {
		t.Fatalf("skill capability = %#v", got)
	}
	if got := stored.Capabilities[1]; got != (ec.Capability{Kind: "mcp", Name: "mcp-asset", Ref: pgMCP, Digest: strings.Repeat("0", 64)}) {
		t.Fatalf("mcp capability = %#v", got)
	}
	listed, err := repo.ListEnvironments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range listed {
		if item.ID == env.ID {
			found = len(item.Capabilities) == 2 && item.Instructions == "回答用中文"
		}
	}
	if !found {
		t.Fatalf("listed environment lost capabilities: %#v", listed)
	}
	updated, err := service.SaveEnvironment(ctx, p, ec.SaveEnvironmentRequest{Environment: ec.Environment{ID: env.ID, Name: "capabilities", Capabilities: []ec.Capability{{Kind: ec.CapabilityKindSkill, Ref: strings.Replace(pgSkill, "1.2.0", "1.3.0", 1), WorkspaceID: "ws-1"}}}, ExpectedRevision: env.Revision})
	if err != nil || updated.Revision != env.Revision+1 {
		t.Fatalf("update = %#v, %v", updated, err)
	}
	reread, err := repo.GetEnvironment(ctx, env.ID)
	if err != nil || len(reread.Capabilities) != 1 || reread.Capabilities[0].Ref != strings.Replace(pgSkill, "1.2.0", "1.3.0", 1) || reread.Instructions != "" {
		t.Fatalf("reread = %#v, %v", reread, err)
	}
	if _, err = service.SaveEnvironment(ctx, p, ec.SaveEnvironmentRequest{Environment: ec.Environment{ID: env.ID, Name: "capabilities"}, ExpectedRevision: env.Revision}); !errors.Is(err, ec.ErrRevisionConflict) {
		t.Fatalf("stale update err = %v", err)
	}
}

// 存量环境移除旧名称型 Skill，保留精确引用和其他配置；迁移可以重复运行。
func TestPostgresMigrationConvertsLegacyEnvironmentCapabilities(t *testing.T) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo, err := ec.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	registryRef := "skill/" + automation.RegistrySkillAssetID("workspace_private:ws:skill:notes") + "@1.0.0"
	legacy := `[{"kind":"skill","name":"notes","ref":"notes@1.0.0","digest":"aa","workspaceId":"ws"},{"kind":"skill","name":"notes","ref":"skill/3004d13d-6dbb-5ba9-aea1-d1b4fd34ccd0@1.0.0","digest":"dd","workspaceId":"ws"},{"kind":"skill","name":"notes","ref":"` + registryRef + `","digest":"ee","workspaceId":"ws"},{"kind":"mcp","name":"Tickets","ref":"2d8b4e3a-9c6f-4e3d-9b5a-4f7c8d9e0a1b@0.4.1","digest":"bb"},{"kind":"mcp","name":"Old","ref":"old-asset@1.0.0","digest":"cc"}]`
	if _, err = pool.Exec(ctx, `INSERT INTO environment_config_environments (id,workspace_id,name,description,instructions,capabilities,revision,created_by,updated_by,created_at,updated_at) VALUES ('legacy','ws','legacy','description','keep instructions',$1::jsonb,3,'u','u',now(),now())`, legacy); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = repo.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	env, err := repo.GetEnvironment(ctx, "legacy")
	if err != nil || env.Revision != 3 || len(env.Capabilities) != 3 || env.Instructions != "keep instructions" || env.Description != "description" {
		t.Fatalf("env = %#v, %v", env, err)
	}
	want := []string{registryRef, pgMCP, "old-asset@1.0.0"}
	for i, capability := range env.Capabilities {
		if capability.Ref != want[i] {
			t.Fatalf("capability %d = %#v", i, capability)
		}
	}
	if env.Capabilities[0].Name != "notes" || env.Capabilities[0].Digest != "ee" || env.Capabilities[0].WorkspaceID != "ws" {
		t.Fatalf("migration lost fields: %#v", env.Capabilities[0])
	}
}
