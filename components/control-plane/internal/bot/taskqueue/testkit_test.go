package taskqueue

import (
	"encoding/json"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type queueFixture struct {
	store   Store
	roots   *collaborationrun.PostgresRepository
	reports nativereport.Postgres
}

func newQueueFixture(t *testing.T) queueFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	taskRepo, err := remotetask.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	reports := nativereport.Postgres{Pool: pool}
	for _, migrate := range []func() error{
		func() error { return identity.NewPostgresRepository(pool).Migrate(t.Context()) },
		func() error { return taskRepo.Migrate(t.Context()) },
		func() error { return roots.Migrate(t.Context()) },
		func() error { return groupchat.Migrate(t.Context(), pool) },
		func() error { return reports.Migrate(t.Context()) },
	} {
		if err = migrate(); err != nil {
			t.Fatal(err)
		}
	}
	f := queueFixture{Store{Pool: pool}, roots, reports}
	f.exec(t, `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES('ws','workspace',false,now(),now(),'00000000-0000-4000-8000-000000000001')`)
	return f
}

func (f queueFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.store.Pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f queueFixture) task(t *testing.T, id, title string, at time.Time, extra map[string]any) {
	t.Helper()
	payload := map[string]any{"taskId": id, "workspaceId": "ws", "sandboxId": "sandbox-" + id, "runtimeGeneration": 1, "activeExecutionGeneration": 1, "request": map[string]any{"title": title}}
	maps.Copy(payload, extra)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	status := "active"
	if payload["lost"] == true {
		status = "lost"
	}
	f.exec(t, `INSERT INTO task_orchestration_records(task_id,workspace_id,sandbox_id,revision,status,runtime_generation,active_execution_generation,payload,created_at) VALUES($1,'ws',$2,1,$3,$4,1,$5,$6)`, id, "sandbox-"+id, status, payload["runtimeGeneration"], raw, at)
}

func (f queueFixture) work(t *testing.T, key, owner, title string, at time.Time) string {
	t.Helper()
	id := f.coordinationRoot(t, key, owner, at)
	if err := f.reports.Title(t.Context(), id, title); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f queueFixture) coordinationRoot(t *testing.T, key, owner string, at time.Time) string {
	t.Helper()
	proof := collaborationrun.RootProof{Source: collaborationrun.SourceWebTurn, OrganizationID: "org", OwnerUserID: owner, WorkspaceID: "ws", ConversationID: "conv-" + key, TurnID: "turn-" + key, MessageID: "message-" + key, RootRequestKey: key, ProofDigest: "proof-" + key, CoordinatorID: "fusion-bot", Project: collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: "conv-" + key}, Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: owner}}
	root, _, err := f.roots.OpenRoot(t.Context(), collaborationrun.OpenRootInput{BudgetMode: collaborationrun.BudgetNone, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: proof.ConversationID, Proof: proof})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE collaboration_roots SET created_at=$2 WHERE id=$1`, root.ID, at)
	return root.ID
}

func (f queueFixture) list(t *testing.T, q Query) Page {
	t.Helper()
	p, err := f.store.List(t.Context(), "owner", q)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func assertIDs(t *testing.T, p Page, total int, ids ...string) {
	t.Helper()
	if p.Total != total || len(p.Items) != len(ids) {
		t.Fatalf("page total=%d len=%d want total=%d ids=%v", p.Total, len(p.Items), total, ids)
	}
	for i, id := range ids {
		if p.Items[i].ID != id {
			t.Fatalf("item %d=%s want %s", i, p.Items[i].ID, id)
		}
	}
}

func taskSnapshot(id, status string, generation int) map[string]any {
	return map[string]any{"taskId": id, "workspaceId": "ws", "title": fmt.Sprintf("Title %s", id), "status": status, "executionGeneration": 1, "runtimeGeneration": generation, "memoryContribution": map[string]any{"status": "private"}}
}
