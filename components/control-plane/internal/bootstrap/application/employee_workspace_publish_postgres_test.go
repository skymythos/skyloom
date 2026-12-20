package application

import (
	"context"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresWorkspaceAgentPublishesAndHiresWithExecutionWorkspace(t *testing.T) {
	t.Parallel()
	pool, assets, p, ws := workspaceAgentPostgresFixture(t)
	content := []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"workspace-reviewer","avatarPreset":"cloud-violet","version":"1.0.0","instructions":"检查真实产物","roles":[],"capabilityRefs":[]}`)
	created, err := assets.Create(t.Context(), p, assetlibrary.CreateRequest{Kind: assetlibrary.KindAgent, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: ws, Name: "workspace-reviewer", DisplayName: "本人核对员", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	published, err := assets.Publish(t.Context(), p, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "reviewed", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatalf("workspace Agent publication failed: %v", err)
	}
	stored, err := assets.Get(t.Context(), p, created.ID)
	if err != nil || stored.Scope != assetlibrary.ScopeWorkspace || stored.MaintenanceWorkspaceID != ws || len(stored.Releases) != 1 {
		t.Fatalf("workspace authority changed: %+v %v", stored, err)
	}
	r := published.Releases[0]
	if r.Scope != assetlibrary.ScopeWorkspace || r.WorkspaceID != ws {
		t.Fatalf("release scope/workspace: %+v", r)
	}
	parsed, err := assetlibrary.ParseAgentContent(r.Content)
	if err != nil {
		t.Fatal(err)
	}
	roles := &employeeRolesFixture{lock: collaboration.AgentLock{AssetID: created.ID, ReleaseID: r.ID, ReleaseVersion: r.Version, ReleaseDigest: r.Digest, ManagedRole: parsed.ManagedRole}}
	employees := employee.New(employee.Config{Store: employee.NewPostgresStore(pool), Roles: employeeRoleResolver{assets: assets, roles: roles}})
	hired, err := employees.Hire(t.Context(), p, "hire-workspace", employee.HireRequest{TemplateID: created.ID, ExecutionScope: employee.ExecutionScope{WorkspaceID: ws}})
	if err != nil || hired.DisplayName != "本人核对员" || hired.AvatarPreset != "cloud-violet" || hired.CanTrain || !hired.ReadOnly {
		t.Fatalf("hire=%+v %v", hired, err)
	}
}

func workspaceAgentPostgresFixture(t *testing.T) (*pgxpool.Pool, *assetlibrary.Service, identity.Principal, string) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repo, err := assetlibrary.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = repo.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	user, ws := uuid.NewString(), "personal-agent-"+uuid.NewString()
	now := time.Now().UTC()
	if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Author','active','test',$3,$3)`, user, user+"@example.test", now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES($1,'Personal Release',false,$2,$3,'test','active',1,$2)`, ws, now, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), employee.SchemaSQL); err != nil {
		t.Fatal(err)
	}
	p := identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	assets, err := assetlibrary.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err = assets.SetAgentCapabilityValidator(adoptionValidator{}); err != nil {
		t.Fatal(err)
	}
	return pool, assets, p, ws
}

type adoptionValidator struct{}

func (adoptionValidator) ValidateManagedRoleCapabilities(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
	return nil
}
