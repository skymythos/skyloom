package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadWorkPagedConversations struct {
	*threadMainCatalog
	slow bool
	seen []string
}

func (c *threadWorkPagedConversations) GetConversation(ctx context.Context, p identity.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	if !strings.HasPrefix(id, "blocked-child-") {
		return c.threadMainCatalog.GetConversation(ctx, p, ws, id)
	}
	c.seen = append(c.seen, id)
	if c.slow {
		c.slow = false
		<-ctx.Done()
		return workspaceagent.ConversationDetail{}, ctx.Err()
	}
	return workspaceagent.ConversationDetail{}, workspaceagent.ErrAgentServerUnavailable
}

func (c *threadWorkPagedConversations) GetConversationEvidence(ctx context.Context, p identity.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	return c.GetConversation(ctx, p, ws, id)
}

func seedThreadWorkPages(t *testing.T, a *roleAutoRuntime, chat *threadMainCatalog, p identity.Principal, original collaborationrun.Root) {
	t.Helper()
	parent := chat.parent
	defer func() { chat.parent = parent }()
	var root collaborationrun.Root
	for i := range collaborationrun.ThreadExecutionBatchSize + 1 {
		if i%original.Limits.MaxConcurrency == 0 {
			conversation, source := fmt.Sprintf("page-main-%03d", i), fmt.Sprintf("page-source-%03d", i)
			chat.parent = parent
			chat.parent.Conversation.ID = conversation
			chat.parent.Turns = append([]workspaceagent.Turn(nil), parent.Turns...)
			chat.parent.Messages = append([]workspaceagent.Message(nil), parent.Messages...)
			chat.parent.Turns[0].ID, chat.parent.Turns[0].ConversationID = source, conversation
			chat.parent.Messages[0].TurnID, chat.parent.Messages[0].ConversationID = source, conversation
			var err error
			root, err = a.service.OpenRoot(t.Context(), p, collaborationrun.OpenRootRequest{Proof: collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: original.WorkspaceID, ConversationID: conversation, TurnID: source}, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: conversation})
			if err != nil {
				t.Fatal(err)
			}
			if err = a.bindNativeTurn(t.Context(), p, root, source); err != nil {
				t.Fatal(err)
			}
		}
		value := collaborationrun.ThreadExecution{ID: fmt.Sprintf("a-pending-%03d", i), RootID: root.ID, OwnerUserID: p.SubjectID, WorkspaceID: root.WorkspaceID, ParentConversationID: root.ConversationID, SourceTurnID: root.SourceTurnID, ConversationID: fmt.Sprintf("blocked-child-%03d", i), TurnID: fmt.Sprintf("child-turn-%03d", i), StartKey: fmt.Sprintf("page-start-%03d", i), RequestDigest: roleAutoDigest(i), Target: collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "thread-fixture-env", Generation: 7}}
		if _, err := a.repo.RegisterThreadExecution(t.Context(), value); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThreadWorkPagedRuntimeDoesNotStarveTailAfterSlowFirstEntry(t *testing.T) {
	t.Parallel()
	a, chat, p, root, _ := newThreadMainFixture(t)
	seedThreadWorkPages(t, a, chat, p, root)
	q := workspaceagent.AcceptRequest{Conversation: chat.child.Conversation, Turn: chat.child.Turns[0]}
	q.Job.IdempotencyKey = "tail"
	_, ticket, err := a.AdmitThreadWork(t.Context(), q, root.SourceTurnID, q.Job.IdempotencyKey)
	if err != nil {
		t.Fatal(err)
	}
	catalog := &threadWorkPagedConversations{threadMainCatalog: chat, slow: true}
	a.conversations = catalog
	a.ack = threadStoppedProofFixture{autoReceiptFixture: &autoReceiptFixture{}, proof: api.TurnStopped{Stopped: true, WorkspaceID: root.WorkspaceID, ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, Status: string(q.Turn.Status), RuntimeGeneration: 7}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = a.reconcileThreadExecutions(ctx); err == nil || a.threadExecutionCursor != "" {
		t.Fatal("canceled scan advanced without an attempt", err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 50*time.Millisecond)
	err = a.reconcileThreadExecutions(ctx)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) || a.threadExecutionCursor != "a-pending-000" || len(catalog.seen) != 1 {
		t.Fatalf("slow cursor=%s seen=%d err=%v", a.threadExecutionCursor, len(catalog.seen), err)
	}
	_ = a.reconcileThreadExecutions(t.Context())
	if a.threadExecutionCursor != "a-pending-100" || len(catalog.seen) != 101 {
		t.Fatalf("page cursor=%s seen=%d", a.threadExecutionCursor, len(catalog.seen))
	}
	if err = a.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	value, err := a.repo.ThreadExecution(t.Context(), ticket.ID)
	if err != nil || value.State != collaborationrun.ThreadTerminal || a.threadExecutionCursor != "" {
		t.Fatal("terminal tail starved", value, a.threadExecutionCursor, err)
	}
	pending, err := a.repo.PendingThreadExecutions(t.Context(), "a-pending-099")
	if err != nil || len(pending) != 1 || pending[0].ID != "a-pending-100" {
		t.Fatal(pending, err)
	}
	current, err := a.repo.GetRoot(t.Context(), pending[0].RootID)
	if err != nil || current.ActiveCount == 0 {
		t.Fatal("unverifiable execution lost its slot", current, err)
	}
}
