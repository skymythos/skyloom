package assetlibrary_test

import (
	"context"
	"errors"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 名称是创建时写入的稳定键：改名会让别名、检索键和既有引用失配，数据库触发器拒绝任何改名；
// 正常保存重复写回同一名称不受影响。
func TestPostgresAssetNameIsImmutable(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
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

	userID, workspaceID := uuid.NewString(), "name-immutable-"+uuid.NewString()
	now := time.Now().UTC()
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Marketplace Author','active','test',$3,$3)`, userID, userID+"@example.test", now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES($1,'Name Immutable',false,$2,$3,'test','active',1,$2)`, workspaceID, now, identity.DefaultOrganizationID); err != nil {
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

	service, err := assetlibrary.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}, Memberships: []identity.Membership{{UserID: userID, WorkspaceID: workspaceID, OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceAdmin}}}
	created, err := service.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: workspaceID, Kind: assetlibrary.KindMCP, Name: "weather-api", DisplayName: "weather-api", Content: []byte(`{"mcpServers":{"weather-api":{"url":"https://weather.example.test/mcp"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	// 正常保存会重复写回同一名称，必须继续成功。
	saved, err := service.SaveDraft(t.Context(), principal, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Content: []byte(`{"mcpServers":{"weather-api":{"url":"https://weather.example.test/v2"}}}`), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatalf("saving without a rename failed: %v", err)
	}

	renamed := saved.Clone()
	renamed.Name = "weather-api-renamed"
	renamed.Revision++
	renamed.UpdatedAt = time.Now().UTC()
	if _, err = repository.Save(t.Context(), renamed, saved.Revision, "asset.renamed"); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("rename through repository = %v, want ErrInvalid", err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE marketplace_assets SET name='direct-rename' WHERE id=$1`, saved.ID); err == nil {
		t.Fatal("direct rename unexpectedly succeeded")
	}
	loaded, err := repository.Get(t.Context(), saved.ID)
	if err != nil || loaded.Name != "weather-api" {
		t.Fatalf("name after rejected rename = %q, err=%v", loaded.Name, err)
	}
}
