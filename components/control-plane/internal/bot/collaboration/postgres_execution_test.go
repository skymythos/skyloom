package collaboration_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresManagedExecutionSurvivesRepositoryReopen(t *testing.T) {
	dsn := pgtest.Isolated(t)
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	schema := "managed_" + uuid.New().String()[:8]
	if _, err = pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	isolated, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer isolated.Close()
	// Minimal parent contracts isolate the Role repository migration/SQL from
	// unrelated Chat fixtures while retaining its actual foreign keys.
	_, err = isolated.Exec(ctx, `CREATE TABLE users(id uuid PRIMARY KEY); CREATE TABLE workspaces(id text PRIMARY KEY); CREATE TABLE workspace_chat_conversations(id text PRIMARY KEY,user_id uuid,workspace_id text,deleted_at timestamptz); CREATE TABLE workspace_agent_turns(id text PRIMARY KEY); CREATE TABLE marketplace_assets(id uuid PRIMARY KEY);`)
	if err != nil {
		t.Fatal(err)
	}
	repository, _ := collaboration.NewPostgresRepository(isolated)
	if err = repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(ctx); err != nil {
		t.Fatalf("migration is not repeatable: %v", err)
	}
	userID := uuid.NewString()
	if _, err = isolated.Exec(ctx, `INSERT INTO users VALUES($1)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err = isolated.Exec(ctx, `INSERT INTO workspaces VALUES('workspace'); INSERT INTO workspace_agent_turns VALUES('turn')`); err != nil {
		t.Fatal(err)
	}
	if _, err = isolated.Exec(ctx, `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id) VALUES('conversation',$1,'workspace')`, userID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	lock := collaboration.AgentLock{ExecutionKind: assetlibrary.AgentExecutionManagedRole, ReleaseID: "release", ManagedRole: &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Instructions: "Review"}}
	recommendation := collaboration.Recommendation{ID: uuid.NewString(), ConversationID: "conversation", WorkspaceID: "workspace", UserID: userID, Source: "user", Reason: "Review", Agent: lock, Status: collaboration.RecommendationPending, Revision: 1, IdempotencyKey: "join", CreatedAt: now, UpdatedAt: now}
	event := func(kind collaboration.EventType) collaboration.Event {
		return collaboration.Event{ID: uuid.NewString(), ConversationID: "conversation", ActorUserID: userID, Type: kind, Data: json.RawMessage(`{}`), OccurredAt: now}
	}
	if _, err = repository.CreateRecommendation(ctx, recommendation, event(collaboration.EventRecommended)); err != nil {
		t.Fatal(err)
	}
	session := collaboration.Session{ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}, ID: uuid.NewString(), RecommendationID: recommendation.ID, ConversationID: "conversation", WorkspaceID: "workspace", UserID: userID, Agent: lock, Status: collaboration.SessionReady, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if _, _, err = repository.DecideRecommendation(ctx, recommendation.ID, userID, 1, collaboration.RecommendationConfirmed, session, event(collaboration.EventConfirmed)); err != nil {
		t.Fatal(err)
	}
	session.Status, session.Revision, session.LastInvocationID, session.LastInvocationTurnID, session.LastInstruction, session.ExecutionID = collaboration.SessionWorking, 2, "invocation", "turn", "Review current files", "execution"
	if _, err = repository.UpdateSession(ctx, session, 1, event(collaboration.EventInvocationStarted)); err != nil {
		t.Fatal(err)
	}
	reopened, _ := collaboration.NewPostgresRepository(isolated)
	saved, err := reopened.GetSession(ctx, session.ID)
	if err != nil || saved.ExecutionID != "execution" || saved.LastInvocationTurnID != "turn" || saved.LastInstruction != "Review current files" || saved.Agent.ManagedRole == nil || saved.ExecutionBinding == nil || saved.ExecutionBinding.RuntimeID != "codex" {
		t.Fatalf("restored execution = %#v, %v", saved, err)
	}
	saved.Status, saved.Revision, saved.LastOutput = collaboration.SessionReady, 3, "Review complete"
	ui := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`)
	saved.LastContent = chatcontent.FromResult(saved.LastOutput, []contentv1.Artifact{{ToolCallID: "call", Candidate: ui}})
	if _, err = reopened.UpdateSession(ctx, saved, 2, event(collaboration.EventInvocationDone)); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.UpdateSession(ctx, session, 1, event(collaboration.EventInvocationStarted)); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("stale CAS = %v", err)
	}
	state, err := reopened.ListConversation(ctx, userID, "workspace", "conversation")
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].LastOutput != "Review complete" || state.Sessions[0].ExecutionID != "execution" || len(state.Sessions[0].LastContent) != 2 || state.Sessions[0].LastContent[0].ToolCallID != "call" {
		t.Fatalf("terminal read model = %#v, %v", state, err)
	}
	// A second runtime may use the same frozen Hub identity, including after
	// every idempotent startup migration is reapplied.
	recommendation.ID = uuid.NewString()
	recommendation.IdempotencyKey = "join-claude"
	if _, err = repository.CreateRecommendation(ctx, recommendation, event(collaboration.EventRecommended)); err != nil {
		t.Fatal(err)
	}
	second := session
	second.ID = uuid.NewString()
	second.RecommendationID = recommendation.ID
	second.Status = collaboration.SessionReady
	second.ExecutionBinding = &collaboration.ExecutionBinding{RuntimeID: "claude", GatewayID: "gateway", Model: "claude"}
	if _, _, err = repository.DecideRecommendation(ctx, recommendation.ID, userID, 1, collaboration.RecommendationConfirmed, second, event(collaboration.EventConfirmed)); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(ctx); err != nil {
		t.Fatalf("migrate with duplicate Hub identities: %v", err)
	}
	members, err := repository.ListConversation(ctx, userID, "workspace", "conversation")
	if err != nil || len(members.Sessions) != 2 {
		t.Fatalf("members=%d err=%v", len(members.Sessions), err)
	}

}
