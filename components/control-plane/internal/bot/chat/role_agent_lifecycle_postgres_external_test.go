package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 跨 Marketplace、Role Agent 和会话生命周期的集成验证使用外部测试包，
// 避免 Marketplace 的 Workflow 依赖反向导入正在测试的 workspaceagent 包。
func TestPostgresRepositoryRejectsDeleteWhileOptionalRoleAgentIsWorking(t *testing.T) {
	repository, pool, workspaceID, userID := newRoleAgentConversationFixture(t)
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "调用角色代理", IdempotencyKey: "role-agent", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.CancelTurn(t.Context(), userID, workspaceID, accepted.Conversation.ID, accepted.Turn.ID, accepted.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	roleRepository, err := collaboration.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	marketplaceRepository, err := assetlibrary.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = marketplaceRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = roleRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	recommendation := collaboration.Recommendation{ID: uuid.NewString(), ConversationID: accepted.Conversation.ID, WorkspaceID: workspaceID, UserID: userID, Source: collaboration.RecommendationByUser, Reason: "测试", Agent: collaboration.AgentLock{AssetID: "agent-a", ReleaseID: "release-a"}, Status: collaboration.RecommendationPending, Revision: 1, IdempotencyKey: uuid.NewString(), CreatedAt: now, UpdatedAt: now}
	if _, err = roleRepository.CreateRecommendation(t.Context(), recommendation, collaboration.Event{ID: uuid.NewString(), ConversationID: accepted.Conversation.ID, RecommendationID: recommendation.ID, Type: collaboration.EventRecommended, ActorUserID: userID, Data: json.RawMessage(`{}`), OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	session := collaboration.Session{ID: uuid.NewString(), RecommendationID: recommendation.ID, ConversationID: accepted.Conversation.ID, WorkspaceID: workspaceID, UserID: userID, Agent: recommendation.Agent, Status: collaboration.SessionReady, Revision: 1, CreatedAt: now, UpdatedAt: now}
	_, created, err := roleRepository.DecideRecommendation(t.Context(), recommendation.ID, userID, 1, collaboration.RecommendationConfirmed, session, collaboration.Event{ID: uuid.NewString(), ConversationID: accepted.Conversation.ID, RecommendationID: recommendation.ID, SessionID: session.ID, Type: collaboration.EventConfirmed, ActorUserID: userID, Data: json.RawMessage(`{}`), OccurredAt: now})
	if err != nil || created == nil {
		t.Fatalf("created session=%#v err=%v", created, err)
	}
	working := *created
	working.Status, working.Revision, working.UpdatedAt = collaboration.SessionWorking, 2, now.Add(time.Second)
	working, err = roleRepository.UpdateSession(t.Context(), working, 1, collaboration.Event{ID: uuid.NewString(), ConversationID: accepted.Conversation.ID, RecommendationID: recommendation.ID, SessionID: session.ID, Type: collaboration.EventInvocationStarted, ActorUserID: userID, Data: json.RawMessage(`{}`), OccurredAt: working.UpdatedAt})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID); !errors.Is(err, workspaceagent.ErrTurnActive) {
		t.Fatalf("working role agent delete error=%v", err)
	}
	ready := working
	ready.Status, ready.Revision, ready.UpdatedAt = collaboration.SessionReady, 3, now.Add(2*time.Second)
	ready, err = roleRepository.UpdateSession(t.Context(), ready, 2, collaboration.Event{ID: uuid.NewString(), ConversationID: accepted.Conversation.ID, RecommendationID: recommendation.ID, SessionID: session.ID, Type: collaboration.EventInvocationDone, ActorUserID: userID, Data: json.RawMessage(`{}`), OccurredAt: ready.UpdatedAt})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DeleteConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	working = ready
	working.Status, working.Revision, working.UpdatedAt = collaboration.SessionWorking, 4, now.Add(3*time.Second)
	if _, err = roleRepository.UpdateSession(t.Context(), working, 3, collaboration.Event{ID: uuid.NewString(), ConversationID: accepted.Conversation.ID, RecommendationID: recommendation.ID, SessionID: session.ID, Type: collaboration.EventInvocationStarted, ActorUserID: userID, Data: json.RawMessage(`{}`), OccurredAt: working.UpdatedAt}); !errors.Is(err, collaboration.ErrNotFound) {
		t.Fatalf("working after tombstone error=%v", err)
	}
}

func newRoleAgentConversationFixture(t *testing.T) (*workspaceagent.PostgresRepository, *pgxpool.Pool, string, string) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = workspaceschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	repository, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	userID, workspaceID := uuid.NewString(), "workspace-agent-"+uuid.NewString()
	if _, err = pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Agent test','active','test',now(),now())", userID, userID+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),'00000000-0000-4000-8000-000000000001')", workspaceID, workspaceID); err != nil {
		t.Fatal(err)
	}
	return repository, pool, workspaceID, userID
}
