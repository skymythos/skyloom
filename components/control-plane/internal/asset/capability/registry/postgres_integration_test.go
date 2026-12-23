package capabilityregistry

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

// This is intentionally opt-in: CI and a developer's unit-test loop do not
// require a database, while the production persistence path is exercised
// unchanged whenever FUSION_TEST_POSTGRES_DSN is supplied.
func TestPostgresRepositoryConcurrentDraftCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	store, err := NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	firstRegistry, err := New(repository, store)
	if err != nil {
		t.Fatal(err)
	}
	secondRegistry, err := New(repository, store)
	if err != nil {
		t.Fatal(err)
	}
	name := "pg-cas-" + strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	admin := platformAdmin()
	initial, err := firstRegistry.SaveDraft(context.Background(), admin, newSkillDraft(ScopePublic, "", name, "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM capability_registry_capabilities WHERE id=$1`, initial.ID)
	})
	requests := []struct {
		registry *Registry
		request  SaveDraftRequest
	}{
		{firstRegistry, newSkillDraft(ScopePublic, "", name, "1.0.0", initial.Draft.Revision)},
		{secondRegistry, newSkillDraft(ScopePublic, "", name, "1.0.0", initial.Draft.Revision)},
	}
	var wait sync.WaitGroup
	results := make(chan error, len(requests))
	for _, candidate := range requests {
		wait.Add(1)
		go func(candidate struct {
			registry *Registry
			request  SaveDraftRequest
		}) {
			defer wait.Done()
			_, err := candidate.registry.SaveDraft(context.Background(), admin, candidate.request)
			results <- err
		}(candidate)
	}
	wait.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if errors.Is(err, ErrRevisionConflict) {
			conflicted++
		} else {
			t.Fatalf("PostgreSQL CAS error = %v", err)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("PostgreSQL CAS outcomes succeeded=%d conflicted=%d", succeeded, conflicted)
	}
	loaded, err := repository.Load(context.Background(), initial.ID)
	if err != nil || loaded.Draft == nil || loaded.Draft.Revision != 2 {
		t.Fatalf("PostgreSQL Load() = %#v, %v", loaded.Draft, err)
	}
}

func TestPostgresRepositoryEnforcesKindNameUniquenessAcrossScopes(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	registry, err := New(repository, mustFileBlobStore(t))
	if err != nil {
		t.Fatal(err)
	}
	name := "pg-name-" + strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM capability_registry_capabilities WHERE name=$1`, name)
	})
	platform := platformAdmin()
	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"engineering"}}
	if _, err := registry.SaveDraft(context.Background(), platform, newSkillDraft(ScopePublic, "", name, "1.0.0", 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveDraft(context.Background(), workspaceAdmin, newSkillDraft(ScopeWorkspace, "engineering", name, "1.0.0", 0)); !errors.Is(err, ErrNameExists) {
		t.Fatalf("workspace Skill duplicate error = %v, want ErrNameExists", err)
	}
	if _, err := registry.SaveDraft(context.Background(), workspaceAdmin, newMCPDraft(ScopeWorkspace, "engineering", name, "1.0.0", 0)); err != nil {
		t.Fatalf("workspace MCP duplicate error = %v, want allowed", err)
	}
	if _, err := registry.SaveDraft(context.Background(), platform, newMCPDraft(ScopePublic, "", name, "1.0.0", 0)); !errors.Is(err, ErrNameExists) {
		t.Fatalf("public MCP duplicate error = %v, want ErrNameExists", err)
	}
}

func mustFileBlobStore(t *testing.T) *FileBlobStore {
	t.Helper()
	store, err := NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestPostgresMigrationRetiresPersonalCapabilityAndReleases(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	_, err = pool.Exec(t.Context(), `CREATE TABLE capability_registry_capabilities (
		id text PRIMARY KEY,
		scope text NOT NULL CHECK (scope IN ('self', 'public', 'workspace_private')),
		workspace_id text NULL,
		kind text NOT NULL CHECK (kind IN ('skill', 'mcp')),
		name text NOT NULL,
		display_name text NOT NULL,
		owner text NOT NULL,
		draft jsonb NULL,
		draft_revision bigint NOT NULL DEFAULT 0,
		tag_revision bigint NOT NULL DEFAULT 0,
		created_at timestamptz NOT NULL DEFAULT now(),
		updated_at timestamptz NOT NULL DEFAULT now(),
		CONSTRAINT capability_registry_scope_workspace CHECK (
			(scope IN ('self','public') AND workspace_id IS NULL) OR
			(scope = 'workspace_private' AND workspace_id IS NOT NULL))
	);
	CREATE UNIQUE INDEX capability_registry_identity ON capability_registry_capabilities (scope, COALESCE(workspace_id, ''), kind, name);
	CREATE UNIQUE INDEX capability_registry_kind_name ON capability_registry_capabilities (kind, name);
	INSERT INTO capability_registry_capabilities(id, scope, kind, name, display_name, owner)
	VALUES ('legacy-skill', 'public', 'skill', 'legacy-skill', 'Legacy Skill', 'Platform'),
		('self:alice:skill:review', 'self', 'skill', 'review', 'Review', 'Alice'),
		('self:alice:skill:previous', 'public', 'skill', 'previous', 'Previously Converted', 'Alice')`)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), capabilityRegistryMigration+`
		INSERT INTO capability_registry_releases (capability_id, version, sha256, manifest_sha256, manifest, size_bytes, published_at)
		VALUES ('self:alice:skill:review','1.0.0','bundle','manifest','{}',10,now());
		INSERT INTO capability_registry_tags (capability_id,name,version)
		VALUES ('self:alice:skill:review','latest','1.0.0');
		INSERT INTO capability_registry_system_skills (capability_id)
		VALUES ('self:alice:skill:previous');
	`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := repository.Migrate(t.Context()); err != nil {
			t.Fatalf("upgrade legacy capability registry: %v", err)
		}
	}
	legacy, err := repository.Load(t.Context(), "legacy-skill")
	if err != nil || legacy.Scope != ScopePublic || legacy.OwnerUserID != "" {
		t.Fatalf("legacy capability after upgrade = %#v, %v", legacy, err)
	}
	for _, id := range []string{"self:alice:skill:review", "self:alice:skill:previous"} {
		if _, err = repository.Load(t.Context(), id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("retired capability %s persisted: %v", id, err)
		}
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO capability_registry_capabilities (id, scope, kind, name, display_name, owner)
		VALUES ('personal', 'self', 'skill', 'review', 'Review', 'Alice')`); err == nil {
		t.Fatal("database accepted retired capability scope")
	}
}
