package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestPGAuthorityPermissionEventsSyncAwaitingApprovalState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pgStore := conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink())
	repo := newTestPGAuthorityRepo(t, pgStore, &stubCloudExecutor{reply: "ok"})
	now := time.Now().UTC().Truncate(time.Millisecond)

	if _, err := repo.PreparePGConversationForTest(ctx, workspaceagent.Conversation{
		ID: "conv-perm", UserID: "user-1", WorkspaceID: "ws-1", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "Approval Test", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	turnDoc, _ := json.Marshal(workspaceagent.Turn{
		ID: "turn-1", ConversationID: "conv-perm", WorkspaceID: "ws-1", UserID: "user-1",
		Status: workspaceagent.TurnRunning, CreatedAt: now, UpdatedAt: now,
	})
	if err := pgStore.UpsertTurn(ctx, conversationpg.Turn{
		UserID: "user-1", WorkspaceID: "ws-1", ConversationID: "conv-perm",
		ID: "turn-1", Status: "running", Document: turnDoc, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	permData, _ := json.Marshal(agentbotv1.Event{
		Sequence: 1, Kind: "permission",
		Permission: &agentbotv1.Permission{ID: "perm-1", Title: "bash", Options: []agentbotv1.PermissionOption{{ID: "once", Name: "允许一次", Kind: "allow_once"}}},
	})
	if err := repo.AppendLocalEvent(ctx, "user-1", "ws-1", "conv-perm", "turn-1", workspaceagent.Event{Type: workspaceagent.EventAgentACP, Data: permData}); err != nil {
		t.Fatal(err)
	}
	listed, err := repo.ListConversations(ctx, "user-1", "ws-1", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(listed) != 1 || listed[0].ExecutionState != "awaiting_approval" {
		t.Fatalf("after permission event: listed=%+v err=%v", listed, err)
	}

	resolvedData, _ := json.Marshal(agentbotv1.Event{
		Sequence: 2, Kind: "permission_resolved", Permission: &agentbotv1.Permission{ID: "perm-1"},
	})
	if err := repo.AppendLocalEvent(ctx, "user-1", "ws-1", "conv-perm", "turn-1", workspaceagent.Event{Type: workspaceagent.EventAgentACP, Data: resolvedData}); err != nil {
		t.Fatal(err)
	}
	listed, err = repo.ListConversations(ctx, "user-1", "ws-1", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(listed) != 1 || listed[0].ExecutionState != "running" {
		t.Fatalf("after permission_resolved event: listed=%+v err=%v", listed, err)
	}
}
