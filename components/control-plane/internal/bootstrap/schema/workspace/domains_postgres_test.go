package workspaceschema_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
	"github.com/jackc/pgx/v5/pgxpool"
)

const userA = "00000000-0000-4000-8000-000000000101"
const userB = "00000000-0000-4000-8000-000000000102"
const workspaceID = "workspace-domain-split"

func domainPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = workspaceschema.Migrate(t.Context(), pool); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{userA, userB} {
		if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Domain test','active','fixture',now(),now())`, id, id+"@example.test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,'Domain split',false,now(),now(),'00000000-0000-4000-8000-000000000001')`, workspaceID); err != nil {
		t.Fatal(err)
	}
	return pool
}

func scalar(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var value int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

// 混合schema仍按原顺序建立，领域分离后每个写入+审计的回滚边界必须保持完整。
func TestDomainWritesAndAuditRemainAtomic(t *testing.T) {
	pool := domainPool(t)
	models, err := modelpolicy.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	connectors, err := connectordefinition.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	policy := modelpolicy.ModelPolicy{WorkspaceID: workspaceID, ModelKey: "gateway:good", Enabled: true, UpdatedBy: userA, UpdatedAt: now}
	saved, err := models.SaveModelPolicy(t.Context(), policy, 0)
	if err != nil || saved.Revision != 1 {
		t.Fatalf("model create=%#v,%v", saved, err)
	}
	if _, err = models.SaveModelPolicy(t.Context(), policy, 9); !errors.Is(err, modelpolicy.ErrConflict) {
		t.Fatalf("model stale CAS=%v", err)
	}
	if scalar(t, pool, `SELECT count(*) FROM workspace_governance_audit WHERE resource_kind='model-policy'`) != 1 {
		t.Fatal("stale model CAS wrote audit")
	}
	purpose := modelpolicy.ModelPurposeSelection{WorkspaceID: workspaceID, Purpose: modelpolicy.ModelPurposeWorkspaceAgent, ModelKey: policy.ModelKey, UpdatedBy: userA, UpdatedAt: now}
	if _, err = models.SelectModelPurpose(t.Context(), purpose, 0); err != nil {
		t.Fatal(err)
	}
	connector := connectordefinition.ConnectorDefinition{WorkspaceID: workspaceID, ID: "keep", Name: "Private", Category: "identity", Custom: true, Exposed: false, UpdatedBy: userA, UpdatedAt: now}
	if _, err = connectors.SaveConnectorDefinition(t.Context(), connector, 0); err != nil {
		t.Fatal(err)
	}
	if values, err := connectors.ListConnectorDefinitions(t.Context(), workspaceID, false); err != nil || len(values) != 0 {
		t.Fatalf("hidden definitions=%#v,%v", values, err)
	}
	if values, err := connectors.ListConnectorDefinitions(t.Context(), workspaceID, true); err != nil || len(values) != 1 {
		t.Fatalf("admin definitions=%#v,%v", values, err)
	}
	// 故障发生于业务写入之后的审计INSERT，不能留下部分提交。
	if _, err = pool.Exec(t.Context(), `ALTER TABLE workspace_governance_audit ADD CONSTRAINT reject_domain_test_audit CHECK(resource_id <> 'reject' AND NOT(resource_kind='model-purpose' AND revision=2) AND NOT(resource_id='keep' AND action='delete'))`); err != nil {
		t.Fatal(err)
	}
	policy.ModelKey = "reject"
	if _, err = models.SaveModelPolicy(t.Context(), policy, 0); err == nil {
		t.Fatal("expected model audit failure")
	}
	connector.ID = "reject"
	if _, err = connectors.SaveConnectorDefinition(t.Context(), connector, 0); err == nil {
		t.Fatal("expected connector audit failure")
	}
	purpose.ModelKey = "gateway:other"
	if _, err = models.SelectModelPurpose(t.Context(), purpose, 1); err == nil {
		t.Fatal("expected purpose audit failure")
	}
	if err = connectors.DeleteConnectorDefinition(t.Context(), workspaceID, "keep", 1, userA, now); err == nil {
		t.Fatal("expected delete audit failure")
	}
	if scalar(t, pool, `SELECT count(*) FROM workspace_model_policies WHERE model_key='reject'`) != 0 {
		t.Fatal("model survived failed audit")
	}
	if scalar(t, pool, `SELECT count(*) FROM workspace_connector_definitions WHERE id='reject'`) != 0 {
		t.Fatal("connector survived failed audit")
	}
	if scalar(t, pool, `SELECT count(*) FROM workspace_connector_definitions WHERE id='keep'`) != 1 {
		t.Fatal("delete survived failed audit")
	}
	selected, err := models.GetModelPurposeSelection(t.Context(), workspaceID, modelpolicy.ModelPurposeWorkspaceAgent)
	if err != nil || selected == nil || selected.Revision != 1 || selected.ModelKey != "gateway:good" {
		t.Fatalf("purpose partially committed=%#v,%v", selected, err)
	}
}

func TestUserStateKeepsIndependentUserOwnership(t *testing.T) {
	pool := domainPool(t)
	state, err := userstate.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	value := userstate.ResourceState{UserID: userA, WorkspaceID: workspaceID, Kind: "flow", ResourceID: "flow-a", Favorite: true, UpdatedAt: now}
	if saved, err := state.SaveResourceState(t.Context(), value, 0); err != nil || saved.Revision != 1 {
		t.Fatalf("resource=%#v,%v", saved, err)
	}
	if _, err = state.SaveResourceState(t.Context(), value, 4); !errors.Is(err, userstate.ErrConflict) {
		t.Fatalf("resource CAS=%v", err)
	}
	for id, owner := range map[string]string{"notification-a": userA, "notification-b": userB} {
		if err = state.SaveNotification(t.Context(), userstate.Notification{ID: id, UserID: owner, WorkspaceID: workspaceID, Kind: "task", Title: "Done", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err = state.MarkNotificationsRead(t.Context(), userA, workspaceID, []string{"notification-a", "notification-b"}, now); err != nil {
		t.Fatal(err)
	}
	if scalar(t, pool, `SELECT count(*) FROM workspace_notifications WHERE user_id=$1 AND read_at IS NOT NULL`, userB) != 0 {
		t.Fatal("other user's notification was marked read")
	}
	if _, err = state.GetResourceState(context.Background(), userB, workspaceID, "flow", "flow-a"); !errors.Is(err, userstate.ErrNotFound) {
		t.Fatalf("cross-user resource=%v", err)
	}
}
