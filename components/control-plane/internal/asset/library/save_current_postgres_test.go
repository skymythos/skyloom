package assetlibrary_test

import (
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func savedPostgresFixture(t *testing.T) (*assetlibrary.Service, identity.Principal, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, _ := assetlibrary.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	userID, now := uuid.NewString(), time.Now().UTC()
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Saved Author','active','test',$3,$3)`, userID, userID+"@example.test", now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES('saved-workspace','Saved Workspace',false,$1,$2,'test','active',1,$1)`, now, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_memberships(user_id,workspace_id,role,created_at) VALUES($1,'saved-workspace','workspace_admin',$2)`, userID, now); err != nil {
		t.Fatal(err)
	}
	service, _ := assetlibrary.New(repository)
	return service, principal(userID, "saved-workspace", identity.WorkspaceAdmin), pool
}

func TestPostgresCurrentSavePersistsExecutableSnapshotWithContent(t *testing.T) {
	service, owner, _ := savedPostgresFixture(t)
	content := []byte(`{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "saved-tools", DisplayName: "Tools", WorkspaceID: "saved-workspace", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := assetlibrary.GetRepository(service).Get(t.Context(), created.ID)
	if err != nil || loaded.LatestVersion != created.LatestVersion || len(loaded.Releases) != 1 || loaded.TagRevision != 1 {
		t.Fatalf("persisted create = %#v, %v", loaded, err)
	}
	saved, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: loaded.ID, Scope: assetlibrary.ScopeWorkspace, TargetScope: assetlibrary.ScopePublic, Content: content, ExpectedRevision: loaded.Revision})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err = assetlibrary.GetRepository(service).Get(t.Context(), saved.ID)
	if err != nil || loaded.LatestVersion != saved.LatestVersion || len(loaded.Releases) != 2 || loaded.Scope != assetlibrary.ScopePublic {
		t.Fatalf("persisted save = %#v, %v", loaded, err)
	}
}
