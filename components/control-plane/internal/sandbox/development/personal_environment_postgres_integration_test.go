package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresPersonalEnvironmentIsUserScopedAndCASProtected(t *testing.T) {
	dsn := pgtest.Isolated(t)

	pool, _, err := identity.OpenPostgres(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	userID := uuid.NewString()
	now := time.Date(2026, time.September, 3, 2, 0, 0, 0, time.UTC)
	if _, err = pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Personal Environment Test','active','not-used',$3,$3)", userID, "personal-environment-"+userID+"@example.com", now); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM user_personal_development_environments WHERE user_id=$1", userID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", userID)
	})

	idleTimeout := int64((2 * time.Hour).Seconds())
	created, err := repository.CreatePersonalEnvironment(t.Context(), PersonalEnvironment{
		ID:                        "devenv-" + uuid.NewString(),
		UserID:                    userID,
		Handle:                    "sandbox-personal-" + userID[:8],
		Name:                      "personal-development",
		Size:                      "standard",
		Image:                     "registry.example/development@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ImageTemplateID:           "development-environment",
		OperatingSystem:           "linux",
		CPUMillis:                 2000,
		MemoryMiB:                 4096,
		CPULimitMillis:            4000,
		MemoryLimitMiB:            16384,
		RuntimeRevision:           "runtime-revision-1",
		TemplateRef:               "development-environment@1",
		ManagedServicesJSON:       testManagedServicesJSON(),
		AgentCLIPlanJSON:          json.RawMessage(`{"codex":{"enabled":true}}`),
		AgentCLIStatusesJSON:      json.RawMessage(`[{"id":"codex","status":"ready"}]`),
		ArtifactConfigurationJSON: json.RawMessage(`{"environmentId":"environment-personal","artifacts":[{"kind":"mcp","id":"scope:workspace:mcp:docs","version":"1.2.3","templateVersion":"v4"},{"kind":"skill","id":"scope:workspace:skill:review","version":"2.0.0","templateVersion":"v1"}]}`),
		WorkspaceReference:        "pvc-personal-" + userID[:8],
		WorkspaceIdentity:         "pvc-uid-personal-" + userID[:8],
		WorkspaceSizeGiB:          50,
		StorageProfile:            "local-path",
		DesiredState:              DesiredRunning,
		ObservedState:             "ready",
		IdleTimeoutSeconds:        &idleTimeout,
		LastActivityAt:            now,
		BackupStatus:              "pending",
		LegacyMigrationStatus:     "not_applicable",
		CreatedAt:                 now,
		UpdatedAt:                 now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Revision != 1 {
		t.Fatalf("created revision = %d, want 1", created.Revision)
	}

	found, err := repository.GetPersonalEnvironment(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	assertPersonalEnvironmentEqual(t, created, found)
	all, err := repository.ListPersonalEnvironments(t.Context())
	if err != nil || len(all) != 1 {
		t.Fatalf("ListPersonalEnvironments() = %#v, %v", all, err)
	}
	assertPersonalEnvironmentEqual(t, created, all[0])

	never := found
	never.DesiredState = DesiredStopped
	never.ObservedState = "suspended"
	never.IdleTimeoutSeconds = nil
	never.LastActivityAt = now.Add(time.Hour)
	never.UpdatedAt = now.Add(time.Hour)
	never.Image = "registry.example/development@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	never.CPULimitMillis = 8000
	never.MemoryLimitMiB = 32768
	never.RuntimeRevision = "runtime-revision-2"
	never.AgentCLIPlanJSON = json.RawMessage(`{"codex":{"enabled":false}}`)
	saved, err := repository.SavePersonalEnvironment(t.Context(), never, found.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 2 || saved.IdleTimeoutSeconds != nil {
		t.Fatalf("saved = %#v, want revision 2 and never idle timeout", saved)
	}
	assertFrozenRuntimeSnapshotEqual(t, found, saved)
	upgrade := saved
	upgrade.Image = "registry.example/development@sha256:" + strings.Repeat("d", 64)
	upgrade.RuntimeRevision = "runtime-revision-3"
	upgrade.TemplateRef = "development-environment@3"
	upgrade.RuntimeUpgradeJSON = json.RawMessage("null")
	upgrade.DesiredState = DesiredRunning
	upgrade.ObservedState = StatusStarting
	upgrade.LastActivityAt = now.Add(90 * time.Minute)
	upgrade.UpdatedAt = now.Add(90 * time.Minute)
	saved, err = repository.SavePersonalEnvironmentRuntimeUpgrade(t.Context(), upgrade, saved.Revision)
	if err != nil || saved.Image != upgrade.Image || saved.RuntimeRevision != upgrade.RuntimeRevision || saved.DesiredState != DesiredRunning || saved.ObservedState != StatusStarting || !saved.LastActivityAt.Equal(upgrade.LastActivityAt) || saved.Revision != 3 {
		t.Fatalf("runtime upgrade save = %#v, %v", saved, err)
	}
	if _, err = repository.SavePersonalEnvironment(t.Context(), never, found.Revision); !errors.Is(err, ErrPersonalEnvironmentRevisionConflict) {
		t.Fatalf("stale save error = %v, want ErrPersonalEnvironmentRevisionConflict", err)
	}

	deletedAt := now.Add(2 * time.Hour)
	softDeleted := saved
	softDeleted.DeletedAt = &deletedAt
	purgeAfter := deletedAt.Add(7 * 24 * time.Hour)
	softDeleted.PurgeAfter = &purgeAfter
	softDeleted.UpdatedAt = deletedAt
	deleted, err := repository.SavePersonalEnvironment(t.Context(), softDeleted, saved.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if deleted.DeletedAt == nil || deleted.PurgeAfter == nil {
		t.Fatalf("soft delete fields = %#v", deleted)
	}

	retained, err := repository.GetPersonalEnvironment(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if retained.DeletedAt == nil || !retained.DeletedAt.Equal(deletedAt) || retained.PurgeAfter == nil || !retained.PurgeAfter.Equal(purgeAfter) {
		t.Fatalf("GetPersonalEnvironment() did not retain deletion state: %#v", retained)
	}
	all, err = repository.ListPersonalEnvironments(t.Context())
	if err != nil || len(all) != 1 || all[0].DeletedAt == nil {
		t.Fatalf("ListPersonalEnvironments() did not retain deletion state: %#v, %v", all, err)
	}
	_, err = repository.CreatePersonalEnvironment(t.Context(), PersonalEnvironment{
		ID:                    "devenv-replacement-" + uuid.NewString(),
		UserID:                userID,
		Handle:                "sandbox-replacement-" + userID[:8],
		Name:                  "replacement",
		Size:                  "standard",
		Image:                 "registry.example/development@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		ImageTemplateID:       "development-environment",
		OperatingSystem:       "linux",
		CPUMillis:             2000,
		MemoryMiB:             4096,
		RuntimeRevision:       "runtime-revision-1",
		TemplateRef:           "development-environment@1",
		ManagedServicesJSON:   testManagedServicesJSON(),
		AgentCLIPlanJSON:      json.RawMessage(`{"codex":{"enabled":true}}`),
		AgentCLIStatusesJSON:  json.RawMessage(`[{"id":"codex","status":"ready"}]`),
		WorkspaceReference:    "pvc-replacement-" + userID[:8],
		WorkspaceIdentity:     "pvc-uid-replacement-" + userID[:8],
		WorkspaceSizeGiB:      50,
		StorageProfile:        "local-path",
		DesiredState:          DesiredRunning,
		ObservedState:         "creating",
		LastActivityAt:        now,
		BackupStatus:          "pending",
		LegacyMigrationStatus: "not_applicable",
		CreatedAt:             now,
		UpdatedAt:             now,
	})
	if !errors.Is(err, ErrPersonalEnvironmentExists) {
		t.Fatalf("create during soft delete error = %v, want ErrPersonalEnvironmentExists", err)
	}
	if err = repository.PurgePersonalEnvironment(t.Context(), userID, deleted.ID, deleted.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.GetPersonalEnvironment(t.Context(), userID); !errors.Is(err, ErrPersonalEnvironmentNotFound) {
		t.Fatalf("GetPersonalEnvironment() after physical purge error = %v", err)
	}
	if _, err = repository.CreatePersonalEnvironment(t.Context(), PersonalEnvironment{
		ID:                    "devenv-replacement-" + uuid.NewString(),
		UserID:                userID,
		Handle:                "sandbox-replacement-" + userID[:8],
		Name:                  "replacement",
		Size:                  "standard",
		Image:                 "registry.example/development@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		ImageTemplateID:       "development-environment",
		OperatingSystem:       "linux",
		CPUMillis:             2000,
		MemoryMiB:             4096,
		RuntimeRevision:       "runtime-revision-1",
		TemplateRef:           "development-environment@1",
		ManagedServicesJSON:   testManagedServicesJSON(),
		AgentCLIPlanJSON:      json.RawMessage(`{"codex":{"enabled":true}}`),
		AgentCLIStatusesJSON:  json.RawMessage(`[{"id":"codex","status":"ready"}]`),
		WorkspaceReference:    "pvc-replacement-" + userID[:8],
		WorkspaceIdentity:     "pvc-uid-replacement-" + userID[:8],
		WorkspaceSizeGiB:      50,
		StorageProfile:        "local-path",
		DesiredState:          DesiredRunning,
		ObservedState:         "creating",
		LastActivityAt:        now,
		BackupStatus:          "pending",
		LegacyMigrationStatus: "not_applicable",
		CreatedAt:             now,
		UpdatedAt:             now,
	}); err != nil {
		t.Fatalf("create after physical purge: %v", err)
	}
}

func TestPostgresPersonalEnvironmentLeaseCountMigrationPreservesAggregate(t *testing.T) {
	dsn := pgtest.Isolated(t)

	pool, _, err := identity.OpenPostgres(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	userID := uuid.NewString()
	now := time.Date(2026, time.September, 12, 2, 0, 0, 0, time.UTC)
	if _, err = pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Lease migration test','active','not-used',$3,$3)", userID, "personal-environment-lease-"+userID+"@example.com", now); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM user_personal_development_environments WHERE user_id=$1", userID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", userID)
	})

	if _, err = pool.Exec(t.Context(), "ALTER TABLE user_personal_development_environments ADD COLUMN lease_count integer NOT NULL DEFAULT 0 CHECK (lease_count >= 0)"); err != nil {
		t.Fatal(err)
	}
	if !personalEnvironmentColumnExists(t, pool, "lease_count") {
		t.Fatal("legacy lease_count column was not created for migration coverage")
	}

	idleTimeout := int64((30 * time.Minute).Seconds())
	created, err := repository.CreatePersonalEnvironment(t.Context(), PersonalEnvironment{
		ID:                    "devenv-lease-" + uuid.NewString(),
		UserID:                userID,
		Handle:                "sandbox-lease-" + userID[:8],
		Name:                  "lease-migration",
		Size:                  "standard",
		Image:                 "registry.example/development@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ImageTemplateID:       "development-environment",
		OperatingSystem:       "linux",
		CPUMillis:             2000,
		MemoryMiB:             4096,
		RuntimeRevision:       "runtime-revision-1",
		TemplateRef:           "development-environment@1",
		ManagedServicesJSON:   testManagedServicesJSON(),
		AgentCLIPlanJSON:      json.RawMessage(`{"codex":{"enabled":true}}`),
		AgentCLIStatusesJSON:  json.RawMessage(`[{"id":"codex","status":"ready"}]`),
		WorkspaceReference:    "pvc-lease-" + userID[:8],
		WorkspaceIdentity:     "pvc-uid-lease-" + userID[:8],
		WorkspaceSizeGiB:      50,
		StorageProfile:        "local-path",
		DesiredState:          DesiredRunning,
		ObservedState:         "ready",
		IdleTimeoutSeconds:    &idleTimeout,
		LastActivityAt:        now,
		BackupStatus:          "pending",
		LegacyMigrationStatus: "not_applicable",
		CreatedAt:             now,
		UpdatedAt:             now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), "UPDATE user_personal_development_environments SET lease_count=3 WHERE id=$1", created.ID); err != nil {
		t.Fatal(err)
	}
	var legacyLeaseCount int
	if err = pool.QueryRow(t.Context(), "SELECT lease_count FROM user_personal_development_environments WHERE id=$1", created.ID).Scan(&legacyLeaseCount); err != nil || legacyLeaseCount != 3 {
		t.Fatalf("legacy lease_count = %d, %v; want 3", legacyLeaseCount, err)
	}

	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if personalEnvironmentColumnExists(t, pool, "lease_count") {
		t.Fatal("lease_count column remains after migration")
	}
	retained, err := repository.GetPersonalEnvironment(t.Context(), userID)
	if err != nil || retained.ID != created.ID || retained.WorkspaceReference != created.WorkspaceReference || retained.WorkspaceIdentity != created.WorkspaceIdentity || retained.WorkspaceSizeGiB != created.WorkspaceSizeGiB {
		t.Fatalf("migration did not retain personal environment and PVC identity: %#v, %v", retained, err)
	}
	retained.DesiredState = DesiredStopped
	retained.ObservedState = "stopped"
	retained.UpdatedAt = now.Add(time.Minute)
	saved, err := repository.SavePersonalEnvironment(t.Context(), retained, retained.Revision)
	if err != nil || saved.Revision != retained.Revision+1 || saved.DesiredState != DesiredStopped || saved.WorkspaceReference != created.WorkspaceReference {
		t.Fatalf("repository CRUD after migration = %#v, %v", saved, err)
	}
}

func personalEnvironmentColumnExists(t *testing.T, pool *pgxpool.Pool, column string) bool {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='user_personal_development_environments' AND column_name=$1)", column).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	return exists
}

func assertPersonalEnvironmentEqual(t *testing.T, want, got PersonalEnvironment) {
	t.Helper()
	if want.ID != got.ID || want.UserID != got.UserID || want.Handle != got.Handle || want.Name != got.Name || want.Size != got.Size || want.Image != got.Image || want.ImageTemplateID != got.ImageTemplateID || want.OperatingSystem != got.OperatingSystem || want.CPUMillis != got.CPUMillis || want.MemoryMiB != got.MemoryMiB || want.CPULimitMillis != got.CPULimitMillis || want.MemoryLimitMiB != got.MemoryLimitMiB || want.RuntimeRevision != got.RuntimeRevision || want.TemplateRef != got.TemplateRef || !jsonEqual(want.ManagedServicesJSON, got.ManagedServicesJSON) || !jsonEqual(want.AgentCLIPlanJSON, got.AgentCLIPlanJSON) || !jsonEqual(want.AgentCLIStatusesJSON, got.AgentCLIStatusesJSON) || !jsonEqual(want.ArtifactConfigurationJSON, got.ArtifactConfigurationJSON) || want.WorkspaceReference != got.WorkspaceReference || want.WorkspaceIdentity != got.WorkspaceIdentity || want.WorkspaceSizeGiB != got.WorkspaceSizeGiB || want.StorageProfile != got.StorageProfile || want.DesiredState != got.DesiredState || want.ObservedState != got.ObservedState || want.Revision != got.Revision || want.BackupStatus != got.BackupStatus || want.LegacyMigrationStatus != got.LegacyMigrationStatus || !want.LastActivityAt.Equal(got.LastActivityAt) || !want.CreatedAt.Equal(got.CreatedAt) || !want.UpdatedAt.Equal(got.UpdatedAt) || !timePointerEqual(want.DeletedAt, got.DeletedAt) || !timePointerEqual(want.PurgeAfter, got.PurgeAfter) || (want.IdleTimeoutSeconds == nil) != (got.IdleTimeoutSeconds == nil) {
		t.Fatalf("PersonalEnvironment mismatch\nwant: %#v\n got: %#v", want, got)
	}
	if want.IdleTimeoutSeconds != nil && *want.IdleTimeoutSeconds != *got.IdleTimeoutSeconds {
		t.Fatalf("idle timeout = %d, want %d", *got.IdleTimeoutSeconds, *want.IdleTimeoutSeconds)
	}
}

func testManagedServicesJSON() json.RawMessage {
	return json.RawMessage(`[{"id":"workspace-api","displayName":"Workspace API","port":8081,"protocol":"http","exposure":"internal","healthProbe":"http","userVisible":true},{"id":"terminal","displayName":"Web Terminal","port":17681,"protocol":"websocket","exposure":"internal","healthProbe":"websocket","userVisible":true}]`)
}

func timePointerEqual(left, right *time.Time) bool {
	return (left == nil && right == nil) || (left != nil && right != nil && left.Equal(*right))
}

func assertFrozenRuntimeSnapshotEqual(t *testing.T, want, got PersonalEnvironment) {
	t.Helper()
	if want.Name != got.Name || want.Size != got.Size || want.Image != got.Image || want.ImageTemplateID != got.ImageTemplateID || want.OperatingSystem != got.OperatingSystem || want.CPUMillis != got.CPUMillis || want.MemoryMiB != got.MemoryMiB || want.CPULimitMillis != got.CPULimitMillis || want.MemoryLimitMiB != got.MemoryLimitMiB || want.RuntimeRevision != got.RuntimeRevision || want.TemplateRef != got.TemplateRef || !jsonEqual(want.AgentCLIPlanJSON, got.AgentCLIPlanJSON) || !jsonEqual(want.AgentCLIStatusesJSON, got.AgentCLIStatusesJSON) || !jsonEqual(want.ArtifactConfigurationJSON, got.ArtifactConfigurationJSON) {
		t.Fatalf("frozen runtime snapshot changed\nwant: %#v\n got: %#v", want, got)
	}
}

func jsonEqual(left, right json.RawMessage) bool {
	var leftValue, rightValue any
	return json.Unmarshal(left, &leftValue) == nil && json.Unmarshal(right, &rightValue) == nil && reflect.DeepEqual(leftValue, rightValue)
}
