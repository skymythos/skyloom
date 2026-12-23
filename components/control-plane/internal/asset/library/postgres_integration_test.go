package assetlibrary_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresAssetPromotionPersistenceAndCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	identityRepository := identity.NewPostgresRepository(pool)
	if err = identityRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := assetlibrary.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}

	userID := uuid.NewString()
	workspaceID := "marketplace-test-" + uuid.NewString()
	now := time.Now().UTC()
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Marketplace Author','active','test',$3,$3)`, userID, userID+"@example.test", now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES($1,'Marketplace Test',false,$2,$3,'test','active',1,$2)`, workspaceID, now, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_memberships(user_id,workspace_id,role,created_at) VALUES($1,$2,'workspace_admin',$3)`, userID, workspaceID, now); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM marketplace_asset_events WHERE actor_user_id=$1`, userID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM marketplace_asset_aliases WHERE subject_id=$1 OR subject_id=$2`, userID, workspaceID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM marketplace_asset_maintainers WHERE user_id=$1`, userID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM marketplace_asset_releases WHERE published_by=$1`, userID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM marketplace_asset_drafts WHERE updated_by=$1`, userID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM marketplace_assets WHERE author_user_id=$1`, userID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM workspace_memberships WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM workspaces WHERE id=$1`, workspaceID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
	})

	service, _ := assetlibrary.New(repository)
	principal := identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}, Memberships: []identity.Membership{{UserID: userID, WorkspaceID: workspaceID, OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceAdmin}}}
	temporary, err := service.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: workspaceID, Kind: assetlibrary.KindFlow, Name: "postgres-temporary", DisplayName: "Temporary", Content: []byte(`{"value":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteDraft(t.Context(), principal, assetlibrary.LifecycleRequest{AssetID: temporary.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: temporary.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: workspaceID, Kind: assetlibrary.KindFlow, Name: "postgres-temporary", DisplayName: "Temporary Again", Content: []byte(`{"value":2}`)}); err != nil {
		t.Fatalf("recreate deleted name: %v", err)
	}
	agent, err := service.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: workspaceID, Kind: assetlibrary.KindAgent, Name: "postgres-agent", DisplayName: "Postgres Agent", Content: agentCardVersion(t, "1.0.0")})
	if err != nil {
		t.Fatal(err)
	}
	agent, err = service.Publish(t.Context(), principal, assetlibrary.PublishRequest{AssetID: agent.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "A2A release", ExpectedRevision: agent.Revision})
	if err != nil {
		t.Fatal(err)
	}
	loadedAgent, err := repository.Get(t.Context(), agent.ID)
	if err != nil || loadedAgent.Kind != assetlibrary.KindAgent || len(loadedAgent.Releases) != 1 {
		t.Fatalf("loaded Agent asset = %#v, %v", loadedAgent, err)
	}
	created, err := service.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: workspaceID, Kind: assetlibrary.KindFlow, Name: "postgres-flow", DisplayName: "Postgres Flow", Content: flowArtifact("postgres-flow", "1.0.0", true)})
	if err != nil {
		t.Fatal(err)
	}
	promoted, err := service.Publish(t.Context(), principal, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "workspace", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := repository.Get(t.Context(), promoted.ID)
	if err != nil || loaded.Scope != assetlibrary.ScopeWorkspace || loaded.ID != created.ID || loaded.Draft == nil || len(loaded.Releases) != 1 || loaded.Releases[0].Digest == "" {
		t.Fatalf("loaded promoted asset = %#v, %v", loaded, err)
	}
	if _, err = pool.Exec(t.Context(), `DELETE FROM workspaces WHERE id=$1`, workspaceID); err == nil {
		t.Fatal("Workspace deletion unexpectedly bypassed Marketplace asset ownership")
	}

	requests := [][]byte{[]byte(`{"nodes":[{"id":"test"}]}`), []byte(`{"nodes":[{"id":"review"}]}`)}
	results := make(chan error, len(requests))
	var wait sync.WaitGroup
	for _, content := range requests {
		wait.Add(1)
		go func(content []byte) {
			defer wait.Done()
			_, saveErr := service.SaveDraft(context.Background(), principal, assetlibrary.SaveDraftRequest{AssetID: loaded.ID, Scope: assetlibrary.ScopeWorkspace, Content: content, ExpectedRevision: loaded.Revision})
			results <- saveErr
		}(content)
	}
	wait.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for result := range results {
		if result == nil {
			succeeded++
		} else if errors.Is(result, assetlibrary.ErrRevisionConflict) {
			conflicted++
		} else {
			t.Fatalf("concurrent SaveDraft error = %v", result)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("concurrent outcomes succeeded=%d conflicted=%d", succeeded, conflicted)
	}
	current, err := service.Get(t.Context(), principal, loaded.ID)
	if err != nil {
		t.Fatal(err)
	}
	discarded, err := service.DiscardDraft(t.Context(), principal, assetlibrary.LifecycleRequest{AssetID: current.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: current.Revision})
	if err != nil || discarded.HasDraftChanges {
		t.Fatalf("discarded = %#v, %v", discarded, err)
	}
	unpublished, err := service.Unpublish(t.Context(), principal, assetlibrary.LifecycleRequest{AssetID: discarded.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: discarded.Revision})
	if err != nil || unpublished.Status != assetlibrary.StatusUnpublished || len(unpublished.Releases) != 1 {
		t.Fatalf("unpublished = %#v, %v", unpublished, err)
	}
	var authority bool
	if err = pool.QueryRow(t.Context(), `SELECT is_authority FROM marketplace_asset_aliases WHERE asset_id=$1`, unpublished.ID).Scan(&authority); err != nil || authority {
		t.Fatalf("authority = %v, err=%v", authority, err)
	}
	visible, err := service.List(t.Context(), principal, assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: workspaceID})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range visible {
		if item.ID == unpublished.ID {
			t.Fatalf("unpublished asset remained discoverable: %#v", item)
		}
	}
}

func TestPostgresMigrationRewritesLegacyStageKinds(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	identityRepository := identity.NewPostgresRepository(pool)
	if err = identityRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := assetlibrary.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, err = pool.Exec(t.Context(), `
ALTER TABLE marketplace_assets DROP CONSTRAINT marketplace_assets_kind_check;
ALTER TABLE marketplace_assets ADD CONSTRAINT marketplace_assets_kind_check CHECK (kind IN ('flow','stage','skill','mcp','agent'));
ALTER TABLE marketplace_asset_aliases DROP CONSTRAINT marketplace_asset_aliases_kind_check;
ALTER TABLE marketplace_asset_aliases ADD CONSTRAINT marketplace_asset_aliases_kind_check CHECK (kind IN ('flow','stage','skill','mcp','agent'));
`); err != nil {
		t.Fatal(err)
	}
	assetID := uuid.New()
	userID := uuid.NewString()
	workspaceID := "legacy-stage"
	now := time.Now().UTC()
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Legacy Author','active','test',$3,$3)`, userID, userID+"@example.test", now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES($1,'Legacy Stage',false,$2,$3,'test','active',1,$2)`, workspaceID, now, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO marketplace_assets(
id,kind,name,display_name,current_scope,status,author_user_id,origin_workspace_id,maintenance_workspace_id,latest_version,tag_revision,revision,created_at,updated_at
) VALUES($1,'stage','legacy-worknode','Legacy WorkNode','workspace','active',$2,$3,$3,'',0,1,$4,$4)`, assetID, userID, workspaceID, now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO marketplace_asset_aliases(
scope,subject_id,kind,name,asset_id,is_authority,created_at
) VALUES('workspace',$2,'stage','legacy-worknode',$1,true,$3)`, assetID, workspaceID, now); err != nil {
		t.Fatal(err)
	}

	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migration over legacy stage rows: %v", err)
	}
	var assetKind, aliasKind string
	if err = pool.QueryRow(t.Context(), `SELECT kind FROM marketplace_assets WHERE id=$1`, assetID).Scan(&assetKind); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(t.Context(), `SELECT kind FROM marketplace_asset_aliases WHERE asset_id=$1`, assetID).Scan(&aliasKind); err != nil {
		t.Fatal(err)
	}
	if assetKind != string(assetlibrary.KindWorkNode) || aliasKind != string(assetlibrary.KindWorkNode) {
		t.Fatalf("migrated kinds = asset %q, alias %q", assetKind, aliasKind)
	}
}

// 每次启动都重放全部迁移。已有 CLI 资产时再次迁移不能失败。
func TestPostgresMigrationReplaysWithCLIAssets(t *testing.T) {
	fixture := newListFixture(t)
	created := fixture.add(assetlibrary.KindCLI, assetlibrary.ScopeWorkspace, "e2e-count", 0, nil)
	if err := fixture.repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replaying migrations with a CLI asset failed: %v", err)
	}
	if _, err := fixture.repository.Get(t.Context(), created.ID); err != nil {
		t.Fatalf("the CLI asset did not survive migration replay: %v", err)
	}
	if _, err := fixture.repository.Get(t.Context(), "workspace_private:ws:skill:grafana-readonly"); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("non-UUID lookup error = %v, want ErrInvalid", err)
	}
}
