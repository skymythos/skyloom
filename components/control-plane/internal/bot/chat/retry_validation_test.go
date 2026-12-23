package workspaceagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type countingPersonalMemoryService struct {
	calls int
}

func (s *countingPersonalMemoryService) CreateSnapshot(_ context.Context, _ identity.Principal, _ personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error) {
	s.calls++
	return personalmemory.Snapshot{ID: "snap-retry-guard", SHA256: snapshotSHA256}, nil
}

func failNextQueuedTurn(t *testing.T, repo *chattest.MemoryRepository) {
	t.Helper()
	lease, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	lease, _, err = repo.Apply(t.Context(), lease, workspaceagent.Update{
		Disposition:      workspaceagent.Checkpoint,
		ExpectedRevision: lease.Turn.Revision,
		Event:            workspaceagent.Event{Type: workspaceagent.EventTurnRunning},
	})
	if err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if _, _, err = repo.Apply(t.Context(), lease, workspaceagent.Update{
		Disposition:      workspaceagent.Fail,
		ExpectedRevision: lease.Turn.Revision,
		Event:            workspaceagent.Event{Type: workspaceagent.EventTurnFailed},
		FailureCode:      "fixture",
	}); err != nil {
		t.Fatalf("Fail: %v", err)
	}
}

func TestSubmitTurnRejectsStaleRetryBeforeSideEffects(t *testing.T) {
	const ws, user = "ws-retry-guard", "user-retry-guard"
	repo := chattest.NewMemoryRepository()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	memSvc := &countingPersonalMemoryService{}
	contexts, err := workspaceagent.NewContextAssembler(memSvc)
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, wakeStubModelResolver{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	ctx := identity.WithPrincipal(t.Context(), principal)

	first, err := app.SubmitTurn(ctx, principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      ws,
		Text:             "第一次执行",
		IdempotencyKey:   "k-first",
		ConversationType: workspaceagent.ConversationTypeAssistantChat,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 运行中或排队中 Turn 不允许重试，且不能产生新的个人记忆快照。
	beforeCalls := memSvc.calls
	if _, err := app.SubmitTurn(ctx, principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      ws,
		ConversationID:   first.Conversation.ID,
		Text:             "第一次执行",
		RetryTurnID:      first.Turn.ID,
		IdempotencyKey:   "k-retry-queued",
		ConversationType: workspaceagent.ConversationTypeAssistantChat,
	}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("expected ErrConflict retrying queued turn, got %v", err)
	}
	if memSvc.calls != beforeCalls {
		t.Fatalf("expected no CreateSnapshot call on queued retry rejection, got %d vs %d", memSvc.calls, beforeCalls)
	}

	// 通过真实状态机 Claim -> Fail 失败首轮并发送有效重试，再推进第二轮失败后尝试用旧首轮重试。
	failNextQueuedTurn(t, repo)

	second, err := app.SubmitTurn(ctx, principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      ws,
		ConversationID:   first.Conversation.ID,
		Text:             "第一次执行",
		RetryTurnID:      first.Turn.ID,
		IdempotencyKey:   "k-retry-valid",
		ConversationType: workspaceagent.ConversationTypeAssistantChat,
	})
	if err != nil {
		t.Fatalf("valid retry failed: %v", err)
	}
	failNextQueuedTurn(t, repo)

	beforeCalls = memSvc.calls
	if _, err := app.SubmitTurn(ctx, principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      ws,
		ConversationID:   first.Conversation.ID,
		Text:             "第一次执行",
		RetryTurnID:      first.Turn.ID,
		IdempotencyKey:   "k-retry-superseded",
		ConversationType: workspaceagent.ConversationTypeAssistantChat,
	}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("expected ErrConflict retrying superseded failed turn, got %v", err)
	}
	if memSvc.calls != beforeCalls {
		t.Fatalf("expected no CreateSnapshot call on superseded retry rejection, got %d vs %d", memSvc.calls, beforeCalls)
	}

	// 清理上下文后，ContextStartAt 之前的失败 Turn 同样不能再被重试。
	repo.Mu.Lock()
	conv := repo.Conversations[first.Conversation.ID]
	cutoff := first.Message.CreatedAt.Add(time.Second)
	conv.ContextStartAt = &cutoff
	repo.Conversations[first.Conversation.ID] = conv
	repo.Mu.Unlock()

	beforeCalls = memSvc.calls
	if _, err := app.SubmitTurn(ctx, principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      ws,
		ConversationID:   first.Conversation.ID,
		Text:             "第一次执行",
		RetryTurnID:      second.Turn.ID,
		IdempotencyKey:   "k-retry-after-clear",
		ConversationType: workspaceagent.ConversationTypeAssistantChat,
	}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("expected ErrConflict retrying pre-clear turn, got %v", err)
	}
	if memSvc.calls != beforeCalls {
		t.Fatalf("expected no CreateSnapshot call on pre-clear retry rejection, got %d vs %d", memSvc.calls, beforeCalls)
	}
}
