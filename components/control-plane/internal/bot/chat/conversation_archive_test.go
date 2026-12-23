package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func seedMemoryConversation(t *testing.T, repo *chattest.MemoryRepository, conv workspaceagent.Conversation, lastText string) {
	t.Helper()
	repo.Mu.Lock()
	defer repo.Mu.Unlock()
	repo.Conversations[conv.ID] = conv
	if lastText != "" {
		msgID := "msg-" + conv.ID
		repo.Messages[msgID] = workspaceagent.Message{
			ID:             msgID,
			ConversationID: conv.ID,
			Role:           "assistant",
			Text:           lastText,
			CreatedAt:      conv.UpdatedAt,
		}
	}
}

func TestServiceArchiveConversationAndListFiltering(t *testing.T) {
	t.Parallel()
	repo := chattest.NewMemoryRepository()
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	seedMemoryConversation(t, repo, workspaceagent.Conversation{
		ID: "qc-1", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "Quick Chat One", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute),
	}, "最后一条消息   摘要")
	seedMemoryConversation(t, repo, workspaceagent.Conversation{
		ID: "qc-2", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "Quick Chat Two", CreatedAt: now.Add(-time.Hour), UpdatedAt: now,
	}, "保持活跃")
	seedMemoryConversation(t, repo, workspaceagent.Conversation{
		ID: "proj-main", UserID: "user-1", WorkspaceID: "w", ProjectID: "proj-1", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "Project Main", CreatedAt: now, UpdatedAt: now,
	}, "")
	seedMemoryConversation(t, repo, workspaceagent.Conversation{
		ID: "assist-1", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAssistantChat,
		Title: "Assistant", CreatedAt: now, UpdatedAt: now,
	}, "")

	svc, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ArchiveConversation(t.Context(), "user-1", "w", "proj-main", true); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("project main archive err=%v want ErrConflict", err)
	}
	if _, err := svc.ArchiveConversation(t.Context(), "user-1", "w", "assist-1", true); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("assistant archive err=%v want ErrConflict", err)
	}

	archived, err := svc.ArchiveConversation(t.Context(), "user-1", "w", "qc-1", true)
	if err != nil {
		t.Fatalf("archive quick chat err=%v", err)
	}
	if !archived.Archived || archived.LastMessagePreview != "最后一条消息 摘要" {
		t.Fatalf("unexpected archived item: %+v", archived)
	}

	active, err := svc.ListPersonalConversations(t.Context(), "user-1", "w", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(active) != 2 {
		t.Fatalf("active list=%+v err=%v", active, err)
	}
	for _, item := range active {
		if item.ID == "qc-1" {
			t.Fatalf("archived conversation leaked into active list: %+v", item)
		}
	}

	archivedPage, err := svc.ListArchivedConversationsPage(t.Context(), "user-1", "w", 1, 20)
	if err != nil || archivedPage.Total != 1 || len(archivedPage.Items) != 1 || archivedPage.Items[0].ID != "qc-1" {
		t.Fatalf("archived page=%+v err=%v", archivedPage, err)
	}

	restored, err := svc.ArchiveConversation(t.Context(), "user-1", "w", "qc-1", false)
	if err != nil || restored.Archived {
		t.Fatalf("restore err=%v item=%+v", err, restored)
	}
	archivedPage, err = svc.ListArchivedConversationsPage(t.Context(), "user-1", "w", 1, 20)
	if err != nil || archivedPage.Total != 0 {
		t.Fatalf("expected 0 archived after restore, got %+v err=%v", archivedPage, err)
	}
}

type archiveLocalTransportFunc func(context.Context, string, api.Request) (api.Response, error)

func (f archiveLocalTransportFunc) CallAgentConversation(ctx context.Context, user string, req api.Request) (api.Response, error) {
	return f(ctx, user, req)
}

func TestApplicationArchiveColdSandboxPreservesArchivedCache(t *testing.T) {
	t.Parallel()
	repo := newColdAwareMemoryRepo()
	repo.setOnline(true)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	seedMemoryConversation(t, repo.MemoryRepository, workspaceagent.Conversation{
		ID: "qc-1", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "归档会话", CreatedAt: now.Add(-time.Hour), UpdatedAt: now,
	}, "冷沙箱缓存摘要")
	seedMemoryConversation(t, repo.MemoryRepository, workspaceagent.Conversation{
		ID: "qc-2", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "活跃会话", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute),
	}, "")

	svc, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-arch", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(svc, contexts, wakeStubModelResolver{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wakeStore := newMemoryWakeStore()
	coordinator := &wakeStubCoordinator{}
	coordinator.setReady(true)
	(*app.WakeStorePtrForTest()) = wakeStore
	(*app.SandboxCoordinatorPtrForTest()) = coordinator
	principal := identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"w"}}

	if _, err := app.ArchiveConversation(t.Context(), principal, workspaceagent.ArchiveConversationRequest{
		WorkspaceID: "w", ConversationID: "qc-1", Archived: true,
	}); err != nil {
		t.Fatalf("app archive err=%v", err)
	}

	// Online active refresh must not wipe the cached archived item.
	active, err := app.ListPersonalConversations(t.Context(), principal, "w", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(active) != 1 || active[0].ID != "qc-2" {
		t.Fatalf("online active=%+v err=%v", active, err)
	}

	// Simulate sandbox going cold (agent server unavailable).
	coordinator.setColdStopped()
	repo.setOnline(false)

	coldActive, err := app.ListPersonalConversations(t.Context(), principal, "w", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(coldActive) != 1 || coldActive[0].ID != "qc-2" {
		t.Fatalf("cold active=%+v err=%v", coldActive, err)
	}

	coldArchived, err := app.ListArchivedConversationsPage(t.Context(), principal, "w", 1, 20)
	if err != nil || coldArchived.Total != 1 || len(coldArchived.Items) != 1 || coldArchived.Items[0].ID != "qc-1" {
		t.Fatalf("cold archived=%+v err=%v", coldArchived, err)
	}
	if coldArchived.Items[0].LastMessagePreview != "冷沙箱缓存摘要" {
		t.Fatalf("cold preview=%q want 冷沙箱缓存摘要", coldArchived.Items[0].LastMessagePreview)
	}
}

func TestLocalRepositoryArchiveCallsRunnerRPC(t *testing.T) {
	t.Parallel()
	var captured api.Request
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		Transport: archiveLocalTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
			if q.Operation == "locate" {
				conv := workspaceagent.Conversation{ID: q.ConversationID, UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession}
				raw, _ := json.Marshal(conv)
				return api.Response{Data: raw}, nil
			}
			captured = q
			conv := workspaceagent.Conversation{
				ID: q.ConversationID, UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
				Archived: true, LastMessagePreview: "preview",
			}
			raw, _ := json.Marshal(conv)
			return api.Response{Data: raw}, nil
		}),
	})

	got, err := repo.ArchiveConversation(t.Context(), "user-1", "w", "qc-local", true, time.Now().UTC())
	if err != nil {
		t.Fatalf("local archive err=%v", err)
	}
	if captured.Operation != "archive" || captured.WorkspaceID != "w" || captured.ConversationID != "qc-local" {
		t.Fatalf("unexpected RPC request: %+v", captured)
	}
	if !got.Archived || got.LastMessagePreview != "preview" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestServiceArchiveForkedQuickChatAndColdCache(t *testing.T) {
	t.Parallel()
	repo := newColdAwareMemoryRepo()
	repo.setOnline(true)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	seedMemoryConversation(t, repo.MemoryRepository, workspaceagent.Conversation{
		ID: "qc-1", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "Quick Chat Parent", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour),
	}, "父消息")
	seedMemoryConversation(t, repo.MemoryRepository, workspaceagent.Conversation{
		ID: "chat-fork-1", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
		ParentConversationID: "qc-1", ParentMessageID: "msg-qc-1",
		Title: "侧聊 · 分叉会话", CreatedAt: now.Add(-time.Hour), UpdatedAt: now,
	}, "分叉缓存摘要")
	seedMemoryConversation(t, repo.MemoryRepository, workspaceagent.Conversation{
		ID: "chat-fork-proj", UserID: "user-1", WorkspaceID: "w", Type: workspaceagent.ConversationTypeAgentSession,
		ProjectID: "proj-1", ProjectRole: "discussion", ParentConversationID: "proj-main",
		Title: "Project Fork", CreatedAt: now, UpdatedAt: now,
	}, "")

	svc, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-fork-arch", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(svc, contexts, wakeStubModelResolver{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wakeStore := newMemoryWakeStore()
	coordinator := &wakeStubCoordinator{}
	coordinator.setReady(true)
	(*app.WakeStorePtrForTest()) = wakeStore
	(*app.SandboxCoordinatorPtrForTest()) = coordinator
	principal := identity.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"w"}}

	if _, err := svc.ArchiveConversation(t.Context(), "user-1", "w", "chat-fork-proj", true); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("project fork archive err=%v want ErrConflict", err)
	}

	archived, err := app.ArchiveConversation(t.Context(), principal, workspaceagent.ArchiveConversationRequest{
		WorkspaceID: "w", ConversationID: "chat-fork-1", Archived: true,
	})
	if err != nil {
		t.Fatalf("archive forked quick chat err=%v", err)
	}
	if !archived.Archived || archived.ParentConversationID != "qc-1" {
		t.Fatalf("unexpected archived forked conversation: %+v", archived)
	}

	active, err := svc.ListPersonalConversations(t.Context(), "user-1", "w", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatalf("list personal err=%v", err)
	}
	for _, item := range active {
		if item.ID == "chat-fork-1" {
			t.Fatalf("archived forked conversation leaked into active list: %+v", item)
		}
	}

	archivedPage, err := svc.ListArchivedConversationsPage(t.Context(), "user-1", "w", 1, 20)
	if err != nil || archivedPage.Total != 1 || len(archivedPage.Items) != 1 || archivedPage.Items[0].ID != "chat-fork-1" {
		t.Fatalf("archived page=%+v err=%v", archivedPage, err)
	}

	// Simulate sandbox going cold: coldArchivedConversationsPage uses isArchivedQuickChatRecord.
	coordinator.setColdStopped()
	repo.setOnline(false)

	coldArchived, err := app.ListArchivedConversationsPage(t.Context(), principal, "w", 1, 20)
	if err != nil || coldArchived.Total != 1 || len(coldArchived.Items) != 1 || coldArchived.Items[0].ID != "chat-fork-1" {
		t.Fatalf("cold archived=%+v err=%v", coldArchived, err)
	}

	// Bring sandbox back online and verify restore works on forked quick chat.
	repo.setOnline(true)
	coordinator.setReady(true)
	restored, err := app.ArchiveConversation(t.Context(), principal, workspaceagent.ArchiveConversationRequest{
		WorkspaceID: "w", ConversationID: "chat-fork-1", Archived: false,
	})
	if err != nil || restored.Archived {
		t.Fatalf("restore forked quick chat err=%v item=%+v", err, restored)
	}
	archivedPage, err = svc.ListArchivedConversationsPage(t.Context(), "user-1", "w", 1, 20)
	if err != nil || archivedPage.Total != 0 {
		t.Fatalf("expected 0 archived after restore, got %+v err=%v", archivedPage, err)
	}
}
