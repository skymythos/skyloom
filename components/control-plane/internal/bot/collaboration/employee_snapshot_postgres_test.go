package collaboration_test

import (
	"errors"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

func TestPostgresEmployeeSnapshotRestoresOnlyOwnerExecution(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaboration.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `CREATE TABLE users(id uuid PRIMARY KEY); CREATE TABLE workspaces(id text PRIMARY KEY); CREATE TABLE workspace_chat_conversations(id text PRIMARY KEY,user_id uuid,workspace_id text,deleted_at timestamptz); CREATE TABLE workspace_agent_turns(id text PRIMARY KEY); CREATE TABLE marketplace_assets(id uuid PRIMARY KEY);`); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner := "00000000-0000-4000-8000-000000000001"
	if _, err = pool.Exec(t.Context(), `INSERT INTO users VALUES($1);`, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspaces VALUES('ws'); INSERT INTO workspace_chat_conversations(id,user_id,workspace_id) VALUES('conv','00000000-0000-4000-8000-000000000001','ws');`); err != nil {
		t.Fatal(err)
	}
	lock := collaboration.AgentLock{IdentitySource: "employee", AssetID: "employee", ReleaseID: "snapshot-old", WorkspaceID: "ws", ManagedRole: &assetlibrary.ManagedRoleSpec{Instructions: "original"}}
	_, err = repo.CreateRecommendation(t.Context(), collaboration.Recommendation{ID: "00000000-0000-4000-8000-000000000002", UserID: owner, WorkspaceID: "ws", ConversationID: "conv", Source: collaboration.RecommendationByUser, Reason: "Review", Status: collaboration.RecommendationPending, Revision: 1, IdempotencyKey: "snapshot", Agent: lock, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}, collaboration.Event{ID: "00000000-0000-4000-8000-000000000004", ConversationID: "conv", ActorUserID: owner, Type: collaboration.EventRecommended, Data: []byte(`{}`), OccurredAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.FindEmployeeSnapshot(t.Context(), owner, "ws", "employee", "snapshot-old")
	if err != nil || got.ManagedRole.Instructions != "original" {
		t.Fatalf("frozen snapshot: %+v %v", got, err)
	}
	if _, err = repo.FindEmployeeSnapshot(t.Context(), "00000000-0000-4000-8000-000000000003", "ws", "employee", "snapshot-old"); !errors.Is(err, collaboration.ErrNotFound) {
		t.Fatalf("foreign snapshot: %v", err)
	}
	if _, err = repo.FindEmployeeSnapshot(t.Context(), owner, "ws", "employee", "snapshot-new"); !errors.Is(err, collaboration.ErrNotFound) {
		t.Fatalf("missing snapshot: %v", err)
	}
}
