package sandboxcatalog_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresCatalogMigratesOnlyRetiredProtocolLabel(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := sandboxcatalog.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		protocol []string
		upgrade  bool
	}{
		{"retired", []string{"fusion.sandbox/v1"}, true},
		{"current", []string{sandboxcatalog.ProtocolVersion}, false},
		{"unknown", []string{"unsupported/v1"}, false},
		{"mixed", []string{"fusion.sandbox/v1", sandboxcatalog.ProtocolVersion}, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			definition := fixtureDefinition()
			definition.ID = "provider-" + test.name
			definition.ProtocolVersions = test.protocol
			definition.UpdatedBy, definition.UpdatedAt = "admin", time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
			beforeDefinition, saveErr := repository.SaveDefinition(t.Context(), definition, 0)
			if saveErr != nil {
				t.Fatal(saveErr)
			}
			instance := fixtureInstance("instance-" + test.name)
			instance.ProviderID, instance.ProtocolVersions = definition.ID, test.protocol
			instance.Name, instance.Region, instance.CredentialRef = "管理员命名", "existing-region", "existing-reference"
			instance.CPUBudgetMillis, instance.MemoryBudgetMiB = 32123, 4567
			instance.ConnectionTokenCipher, instance.ConnectionStatus = "test-only-ciphertext", sandboxcatalog.ConnectionMounted
			instance.State, instance.Capacity = sandboxcatalog.InstanceDraining, sandboxcatalog.CapacityConstrained
			instance.UpdatedBy, instance.UpdatedAt = definition.UpdatedBy, definition.UpdatedAt
			beforeInstance, saveErr := repository.SaveInstance(t.Context(), instance, 0)
			if saveErr != nil {
				t.Fatal(saveErr)
			}
			for pass := range 2 {
				if err = repository.Migrate(t.Context()); err != nil {
					t.Fatal(err)
				}
				afterDefinition, loadErr := repository.GetDefinition(t.Context(), definition.ID)
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				afterInstance, loadErr := repository.GetInstance(t.Context(), instance.ID)
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				if test.upgrade && pass == 0 {
					beforeDefinition.ProtocolVersions, beforeInstance.ProtocolVersions = []string{sandboxcatalog.ProtocolVersion}, []string{sandboxcatalog.ProtocolVersion}
					beforeDefinition.Revision++
					beforeInstance.Revision++
					beforeDefinition.UpdatedBy, beforeInstance.UpdatedBy = "migration:provider-protocol-v1", "migration:provider-protocol-v1"
					if !afterDefinition.UpdatedAt.After(definition.UpdatedAt) || !afterInstance.UpdatedAt.After(instance.UpdatedAt) {
						t.Fatal("migration did not record update timestamps")
					}
					beforeDefinition.UpdatedAt, beforeInstance.UpdatedAt = afterDefinition.UpdatedAt, afterInstance.UpdatedAt
				}
				if !reflect.DeepEqual(afterDefinition, beforeDefinition) || !reflect.DeepEqual(afterInstance, beforeInstance) {
					t.Fatal("migration changed preserved metadata or was not idempotent")
				}
			}
		})
	}
}

func TestPostgresCatalogMigrationCASAndImmutableRelease(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := sandboxcatalog.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}
	suffix := fmt.Sprintf("%x", time.Now().UnixNano())
	workspaceID, providerID, instanceID, templateID := "ws-"+suffix, "provider-"+suffix, "instance-"+suffix, "template-"+suffix
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),$3)", workspaceID, workspaceID, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspace_sandbox_policies WHERE workspace_id=$1", workspaceID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM sandbox_template_releases WHERE id=$1", templateID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM sandbox_provider_instances WHERE id=$1", instanceID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM sandbox_provider_definitions WHERE id=$1", providerID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspaceID)
	})
	now := time.Now().UTC()
	features := []sandboxcatalog.Feature{{Name: "lifecycle", Version: 1}}
	definition, err := repository.SaveDefinition(t.Context(), sandboxcatalog.ProviderDefinition{ID: providerID, Name: "Test", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion}, Features: features, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{"linux/amd64"}, UpdatedBy: "test", UpdatedAt: now}, 0)
	if err != nil || definition.Revision != 1 {
		t.Fatalf("definition=%#v err=%v", definition, err)
	}
	if _, err = repository.SaveDefinition(t.Context(), definition, 0); !errors.Is(err, sandboxcatalog.ErrRevisionConflict) {
		t.Fatalf("stale definition save error=%v", err)
	}
	instance, err := repository.SaveInstance(t.Context(), sandboxcatalog.ProviderInstance{ID: instanceID, Name: "持久名称", ProviderID: providerID, Endpoint: "builtin://test", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion}, Features: features, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{"linux/amd64"}, RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessDirect}, State: sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable, UpdatedBy: "test", UpdatedAt: now}, 0)
	if err != nil || instance.Revision != 1 || instance.Name != "持久名称" || instance.ConnectionStatus != sandboxcatalog.ConnectionUnknown {
		t.Fatalf("instance=%#v err=%v", instance, err)
	}
	if err = repository.UpsertReservation(t.Context(), sandboxcatalog.ResourceReservation{ProviderInstanceID: instanceID, Identity: "env-1", CPUMillis: 500, MemoryMiB: 512, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	reservations, err := repository.ListReservations(t.Context())
	if err != nil || len(reservations) != 1 || reservations[0].Released || reservations[0].CPUMillis != 500 {
		t.Fatalf("reservations=%#v err=%v", reservations, err)
	}
	if err = repository.SetConnectionStatuses(t.Context(), []string{instanceID}); err != nil {
		t.Fatal(err)
	}
	mounted, err := repository.GetInstance(t.Context(), instanceID)
	if err != nil || mounted.ConnectionStatus != sandboxcatalog.ConnectionMounted || mounted.Name != "持久名称" {
		t.Fatalf("mounted instance=%#v err=%v", mounted, err)
	}
	template := sandboxcatalog.TemplateRelease{ID: templateID, Version: "1.0.0", ProviderID: providerID, Artifact: sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: "registry.example/runner", Digest: "sha256:" + repeat("a", 64), Platform: "linux/amd64"}, Platforms: []string{"linux/amd64"}, RequiredFeatures: features, PublishedBy: "test", PublishedAt: now}
	if _, err = repository.PublishTemplate(t.Context(), template); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.PublishTemplate(t.Context(), template); !errors.Is(err, sandboxcatalog.ErrReleaseExists) {
		t.Fatalf("duplicate release error=%v", err)
	}
	policy, err := repository.SavePolicy(t.Context(), sandboxcatalog.WorkspacePolicy{WorkspaceID: workspaceID, AllowedInstances: []string{instanceID}, AllowedTemplates: []sandboxcatalog.TemplateRef{{ID: templateID, Version: "1.0.0"}}, DefaultInstanceID: instanceID, DefaultTemplate: sandboxcatalog.TemplateRef{ID: templateID, Version: "1.0.0"}, RequiredFeatures: features, UpdatedBy: "test", UpdatedAt: now}, 0)
	if err != nil || policy.Revision != 1 {
		t.Fatalf("policy=%#v err=%v", policy, err)
	}
	if _, err = repository.SavePolicy(t.Context(), policy, 0); !errors.Is(err, sandboxcatalog.ErrRevisionConflict) {
		t.Fatalf("stale policy save error=%v", err)
	}
}

func TestPostgresE2BClusterConfigRoundTrip(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := sandboxcatalog.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	features := []sandboxcatalog.Feature{{Name: "bootstrap", Version: 1}, {Name: "lifecycle", Version: 1}, {Name: "runner-access", Version: 1}}
	if _, err = repository.SaveDefinition(t.Context(), sandboxcatalog.ProviderDefinition{
		ID: "e2b", Name: "Standard E2B Sandbox", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion},
		Features: features, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{"linux/amd64"},
		UpdatedBy: "test", UpdatedAt: now,
	}, 0); err != nil {
		t.Fatal(err)
	}
	withCfg := sandboxcatalog.ProviderInstance{
		ID: "e2b-pg-1", Name: "Postgres E2B", ProviderID: "e2b",
		Endpoint: "http://e2b.svc:8080", ProtocolVersions: []string{sandboxcatalog.ProtocolVersion},
		Features: features, ArtifactKinds: []sandboxcatalog.ArtifactKind{sandboxcatalog.ArtifactOCIImage}, Platforms: []string{"linux/amd64"},
		RunnerAccessModes: []sandboxcatalog.RunnerAccessMode{sandboxcatalog.RunnerAccessDirect}, State: sandboxcatalog.InstanceEnabled, Capacity: sandboxcatalog.CapacityAvailable,
		E2BConfig: &sandboxcatalog.E2BClusterConfig{
			SandboxDomain: "pg.e2b.local", DataProxyAddr: "gw.svc:7788", DataScheme: "http",
			DefaultTemplate: "tpl-pg", SupportsPauseResume: true, IsolationRuntime: "firecracker",
		},
		UpdatedBy: "test", UpdatedAt: now,
	}
	if _, err = repository.SaveInstance(t.Context(), withCfg, 0); err != nil {
		t.Fatalf("SaveInstance(withCfg): %v", err)
	}
	withoutCfg := withCfg
	withoutCfg.ID, withoutCfg.E2BConfig = "e2b-pg-2", nil
	if _, err = repository.SaveInstance(t.Context(), withoutCfg, 0); err != nil {
		t.Fatalf("SaveInstance(withoutCfg): %v", err)
	}
	loadedWith, err := repository.GetInstance(t.Context(), "e2b-pg-1")
	if err != nil || !reflect.DeepEqual(loadedWith.E2BConfig, withCfg.E2BConfig) {
		t.Fatalf("loadedWith.E2BConfig = %#v, err=%v", loadedWith.E2BConfig, err)
	}
	loadedWithout, err := repository.GetInstance(t.Context(), "e2b-pg-2")
	if err != nil || loadedWithout.E2BConfig != nil {
		t.Fatalf("loadedWithout.E2BConfig = %#v, err=%v", loadedWithout.E2BConfig, err)
	}
}
