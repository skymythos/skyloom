package workspaceagent_test

import (
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestApplicationImportConversationIdempotencyAuthorizationAndContinuationContext(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	_ = application.SetConversationWorkspace(workspace)
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	req := workspaceagent.ImportConversationRequest{
		WorkspaceID:       "workspace-a",
		Title:             "排查登录 500",
		Source:            "codex",
		ExternalSessionID: "codex-session-1",
		Messages: []workspaceagent.ImportConversationMessage{
			{Role: "user", Text: "排查登录 500 错误", CreatedAt: "2026-12-09T10:00:00Z"},
			{Role: "assistant", Text: "已定位到空指针。", CreatedAt: "2026-12-09T10:00:05Z"},
		},
		IdempotencyKey: "import-key-1",
	}

	first, err := application.ImportConversation(t.Context(), principal, req)
	if err != nil {
		t.Fatalf("ImportConversation failed: %v", err)
	}
	if first.Conversation.Type != workspaceagent.ConversationTypeAgentSession || first.Conversation.RuntimeID != "codex" || first.Conversation.Title != "排查登录 500" || len(first.Messages) != 2 || workspace.prepareCalls != 1 {
		t.Fatalf("unexpected imported detail: %#v prepareCalls=%d", first, workspace.prepareCalls)
	}

	// Idempotent replay returns same conversation without preparing workspace again.
	second, err := application.ImportConversation(t.Context(), principal, req)
	if err != nil || second.Conversation.ID != first.Conversation.ID || workspace.prepareCalls != 1 {
		t.Fatalf("idempotent ImportConversation = %#v, prepareCalls=%d, err=%v", second, workspace.prepareCalls, err)
	}

	// Imported messages must be included in continuation ContextMessages for follow-up turns.
	history, err := workspaceagent.ContextMessages(first, "", true)
	if err != nil || len(history) != 2 || history[0].Role != "user" || history[0].Text != "排查登录 500 错误" || history[1].Role != "assistant" || history[1].Text != "已定位到空指针。" {
		t.Fatalf("continuation ContextMessages = %#v, err=%v", history, err)
	}

	// Unauthorized workspace must return ErrForbidden.
	if _, err = application.ImportConversation(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"other-ws"}}, req); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}

	// Invalid inputs must return ErrInvalid.
	badRole := req
	badRole.IdempotencyKey = "import-bad-role"
	badRole.Messages = []workspaceagent.ImportConversationMessage{{Role: "system", Text: "hack"}}
	if _, err = application.ImportConversation(t.Context(), principal, badRole); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad role, got %v", err)
	}

	emptyMsgs := req
	emptyMsgs.IdempotencyKey = "import-empty"
	emptyMsgs.Messages = nil
	if _, err = application.ImportConversation(t.Context(), principal, emptyMsgs); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty messages, got %v", err)
	}

	oversize := req
	oversize.IdempotencyKey = "import-oversize"
	oversize.Messages = []workspaceagent.ImportConversationMessage{{Role: "user", Text: strings.Repeat("a", (64<<10)+1)}}
	if _, err = application.ImportConversation(t.Context(), principal, oversize); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for oversized message, got %v", err)
	}
}

func TestPGAuthorityImportConversationPersistsAndReplays(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	pgStore := conversationpg.NewMemoryStore(blobs)
	repo := newTestPGAuthorityRepo(t, pgStore, &stubCloudExecutor{})
	turns, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	_ = application.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})

	principal := identity.Principal{SubjectID: "user-pg", WorkspaceIDs: []string{"workspace-pg"}}
	detail, err := application.ImportConversation(t.Context(), principal, workspaceagent.ImportConversationRequest{
		WorkspaceID: "workspace-pg",
		Source:      "claude",
		Messages: []workspaceagent.ImportConversationMessage{
			{Role: "user", Text: "总结架构变更", CreatedAt: "2026-12-09T11:00:00Z"},
			{Role: "assistant", Text: "本次调整了三个模块。", CreatedAt: "2026-12-09T11:00:02Z"},
		},
		IdempotencyKey: "pg-import-1",
	})
	if err != nil {
		t.Fatalf("PG Authority ImportConversation failed: %v", err)
	}
	if detail.Conversation.RuntimeID != "claude" || detail.Conversation.Title != "总结架构变更" || len(detail.Messages) != 2 {
		t.Fatalf("unexpected PG Authority imported detail: %#v", detail)
	}
	history, err := workspaceagent.ContextMessages(detail, "", true)
	if err != nil || len(history) != 2 {
		t.Fatalf("PG Authority ContextMessages = %#v, err=%v", history, err)
	}
}
