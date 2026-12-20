package assetlibrary_test

import (
	"context"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresCLIPackagePublishesAndResolves(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), pgtest.Isolated(t))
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
	userID, workspaceID, now := uuid.NewString(), "package-test-"+uuid.NewString(), time.Now().UTC()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Package Author','active','test',$3,$3)`, []any{userID, userID + "@example.test", now}},
		{`INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES($1,'Package Test',false,$2,$3,'test','active',1,$2)`, []any{workspaceID, now, identity.DefaultOrganizationID}},
	} {
		if _, err = pool.Exec(t.Context(), statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	service, _ := assetlibrary.New(repository)
	_ = service.SetPackageStore(&memoryBlobs{})
	admin := identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}, Memberships: []identity.Membership{{UserID: userID, WorkspaceID: workspaceID, OrganizationID: identity.DefaultOrganizationID, Role: identity.WorkspaceAdmin}}}
	created, err := service.Create(t.Context(), admin, assetlibrary.CreateRequest{Kind: assetlibrary.KindCLI, Name: "e2e-count", DisplayName: "Count", Content: []byte(`{}`), Scope: assetlibrary.ScopeWorkspace, WorkspaceID: workspaceID})
	if err != nil {
		t.Fatal(err)
	}
	uploaded, err := service.UploadPackage(t.Context(), admin, assetlibrary.UploadPackageRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Archive: cliZIP(t, "any"), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(t.Context(), admin, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "first", ExpectedRevision: uploaded.Revision})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := service.ResolveCapability(t.Context(), admin, workspaceID, automation.CapabilityRef{Kind: automation.CapabilityCLI, AssetID: created.ID, Version: "1.0.0"})
	if err != nil || resolved.Digest != published.Releases[0].Digest || resolved.Platform != "any" || resolved.Name != "e2e-count" {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
}
