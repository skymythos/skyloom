package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type threadMainCatalog struct {
	project      api.Project
	thread       api.Thread
	parent       workspaceagent.ConversationDetail
	child        workspaceagent.ConversationDetail
	receipts     *autoReceiptFixture
	accepted     map[string]workspaceagent.Acceptance
	starts       int
	listError    error
	listResponse json.RawMessage
}

func (c *threadMainCatalog) GetConversation(_ context.Context, p identity.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	if p.SubjectID != c.project.UserID || ws != c.project.WorkspaceID {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrForbidden
	}
	if id == c.parent.Conversation.ID {
		return c.parent, nil
	}
	if id == c.child.Conversation.ID {
		return c.child, nil
	}
	return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
}
func (c *threadMainCatalog) GetConversationEvidence(ctx context.Context, p identity.Principal, ws, id string) (workspaceagent.ConversationDetail, error) {
	return c.GetConversation(ctx, p, ws, id)
}
func (c *threadMainCatalog) ListConversations(context.Context, identity.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	return nil, nil
}
func (c *threadMainCatalog) ProjectOperation(_ context.Context, p identity.Principal, q api.Request) (json.RawMessage, error) {
	if p.SubjectID != c.project.UserID || q.WorkspaceID != c.project.WorkspaceID || q.ProjectID != c.project.ID {
		return nil, workspaceagent.ErrForbidden
	}
	switch q.Operation {
	case "project.get":
		return json.Marshal(c.project)
	case "project.thread.get":
		if q.ConversationID == c.thread.ID {
			return json.Marshal(c.thread)
		}
	case "project.thread.list":
		if c.listError != nil {
			return nil, c.listError
		}
		if c.listResponse != nil {
			return c.listResponse, nil
		}
		return json.Marshal([]api.Thread{c.thread})
	}
	return nil, workspaceagent.ErrNotFound
}
func (c *threadMainCatalog) FindTurnAcceptance(_ context.Context, _ identity.Principal, _, key string) (workspaceagent.Acceptance, error) {
	if result, ok := c.accepted[key]; ok {
		return result, nil
	}
	return workspaceagent.Acceptance{}, workspaceagent.ErrNotFound
}
func (c *threadMainCatalog) SubmitCollaborationBatch(_ context.Context, p identity.Principal, b api.CollaborationBatch, key string) (workspaceagent.Acceptance, error) {
	if result, ok := c.accepted[key]; ok {
		return result, nil
	}
	c.starts++
	turn := workspaceagent.Turn{ID: workspaceagent.StableTurnID(p.SubjectID, b.WorkspaceID, key, workspaceagent.ConversationTypeAgentSession), ConversationID: b.ConversationID, WorkspaceID: b.WorkspaceID, UserID: p.SubjectID, Status: workspaceagent.TurnQueued}
	result := workspaceagent.Acceptance{Conversation: c.parent.Conversation, Turn: turn}
	c.accepted[key] = result
	c.parent.Turns = append(c.parent.Turns, turn)
	c.receipts.batches = nil
	c.receipts.pending = false
	return result, nil
}
func (c *threadMainCatalog) CancelTurn(context.Context, identity.Principal, workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error) {
	return workspaceagent.Turn{}, workspaceagent.Event{}, workspaceagent.ErrInvalid
}

type threadMainTarget struct{ owner string }

func (t threadMainTarget) ResolveExecutionTarget(context.Context, identity.Principal, string, string) (collaboration.ExecutionTarget, error) {
	return collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetCloud, OwnerID: t.owner, EnvironmentID: "thread-fixture-env", Generation: 7}, nil
}

func newThreadMainFixture(t *testing.T) (*roleAutoRuntime, *threadMainCatalog, identity.Principal, collaborationrun.Root, api.CollaborationBatch) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, _ := collaborationrun.NewPostgresRepository(pool)
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	authority, principals, _, source, proof := autoAuthorityFixture()
	project := api.Project{ID: "thread-project", UserID: "owner", WorkspaceID: "ws", MainConversationID: "conv", Name: "项目"}
	source.detail.Conversation.ProjectID = project.ID
	source.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	thread := api.Thread{ID: "child-thread", WorkspaceID: "ws", ProjectID: project.ID, ParentConversationID: "conv", State: api.ThreadActive, Context: api.ProjectContext{Project: project}}
	child := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: thread.ID, ThreadID: thread.ID, UserID: "owner", WorkspaceID: "ws", ProjectID: project.ID, ParentConversationID: "conv", Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: "child-turn", ThreadSourceTurnID: "turn", ConversationID: thread.ID, WorkspaceID: "ws", UserID: "owner", Status: workspaceagent.TurnSucceeded}}}
	receipt := api.CollaborationReceipt{Kind: "project_thread", ID: "thread-receipt", WorkspaceID: "ws", ConversationID: "conv", SessionID: thread.ID, InvocationID: "child-turn", SourceTurnID: "turn", Status: "ready", Text: "已提供待验收产物"}
	batch := api.CollaborationBatch{ID: "thread-batch", WorkspaceID: "ws", ConversationID: "conv", Receipts: []api.CollaborationReceipt{receipt}}
	receipts := &autoReceiptFixture{pending: true, batches: []api.CollaborationBatch{batch}}
	chat := &threadMainCatalog{project: project, thread: thread, parent: source.detail, child: child, receipts: receipts, accepted: map[string]workspaceagent.Acceptance{}}
	authority.chat, authority.now = chat, repo.Now
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: authority, Targets: autoRuntimeTarget{}, Checker: authority, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "thread-supervisor-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	a := &roleAutoRuntime{repo: repo, service: service, authority: authority, conversations: chat, ack: receipts, mainTargets: threadMainTarget{owner: principals.principal.SubjectID}}
	if err = a.bindNativeTurn(t.Context(), principals.principal, root, root.SourceTurnID); err != nil {
		t.Fatal(err)
	}
	chat.parent.Turns[0].Status = workspaceagent.TurnSucceeded
	a.ack = threadStoppedProofFixture{autoReceiptFixture: receipts, proof: api.TurnStopped{Stopped: true, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, TurnID: root.SourceTurnID, Status: "succeeded", RuntimeGeneration: 7}}
	batch.Receipts = append([]api.CollaborationReceipt(nil), batch.Receipts...)
	return a, chat, principals.principal, root, batch
}

func TestNativeThreadReceiptContinuesOriginalMainThroughWorkPermit(t *testing.T) {
	t.Parallel()
	a, chat, p, root, batch := newThreadMainFixture(t)
	handled, err := a.HandleBatch(t.Context(), p, batch)
	if err != nil || !handled || chat.starts != 1 {
		t.Fatalf("continued=%v starts=%d %v", handled, chat.starts, err)
	}
	activation, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil || activation.ContinuationID != batch.ID || activation.NativeTurnID == root.SourceTurnID || activation.SessionID != root.CoordinatorSessionID {
		t.Fatalf("activation=%+v %v", activation, err)
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.State != collaborationrun.RootActive || current.ContinuationCount != 1 {
		t.Fatalf("root=%+v %v", current, err)
	}
	if _, err = a.HandleBatch(t.Context(), p, batch); !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) || chat.starts != 1 {
		t.Fatalf("stale replay started main: %v starts=%d", err, chat.starts)
	}
}

func TestNativeThreadPausedAndStoppedWorkCannotWakeMain(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"paused", "stopped"} {
		t.Run(state, func(t *testing.T) {
			a, chat, p, root, batch := newThreadMainFixture(t)
			var err error
			if state == "paused" {
				_, err = a.repo.SetPaused(t.Context(), root.ID, p.SubjectID, root.Revision, true)
			} else {
				_, _, err = a.repo.RequestStop(t.Context(), root.ID, collaborationrun.StopCancel, "owner")
			}
			if err != nil {
				t.Fatal(err)
			}
			handled, err := a.HandleBatch(t.Context(), p, batch)
			if !handled || !errors.Is(err, collaborationrun.ErrRootNotActive) || chat.starts != 0 {
				t.Fatalf("%s woke main: %v %v starts=%d", state, handled, err, chat.starts)
			}
		})
	}
}

func TestNativeThreadRejectsForgedMixedAndForeignSourceReceipts(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"forged", "mixed", "parent", "source", "owner", "project", "child-turn-owner", "source-turn-owner", "context-reset", "child-type"} {
		t.Run(kind, func(t *testing.T) {
			a, chat, p, _, batch := newThreadMainFixture(t)
			switch kind {
			case "forged":
				batch.Receipts[0].Text = "forged receipt"
			case "mixed":
				batch.Receipts = append(batch.Receipts, api.CollaborationReceipt{ID: "member", Kind: ""})
				chat.receipts.batches = []api.CollaborationBatch{batch}
			case "parent":
				chat.thread.ParentConversationID = "another-main"
			case "source":
				chat.child.Turns[0].ThreadSourceTurnID = "another-source"
			case "owner":
				chat.project.UserID = "someone-else"
			case "project":
				chat.child.Conversation.ProjectID = "another-project"
			case "child-turn-owner":
				chat.child.Turns[0].UserID = "someone-else"
			case "source-turn-owner":
				chat.parent.Turns[0].UserID = "someone-else"
			case "child-type":
				chat.child.Conversation.Type = workspaceagent.ConversationTypeAssistantChat
			case "context-reset":
				afterSource := chat.parent.Turns[0].CreatedAt.Add(time.Second)
				chat.parent.Conversation.ContextStartAt = &afterSource
			}
			handled, err := a.HandleBatch(t.Context(), p, batch)
			if !handled || err == nil || chat.starts != 0 {
				t.Fatalf("%s accepted: %v %v starts=%d", kind, handled, err, chat.starts)
			}
		})
	}
}

func TestNativeThreadWithoutWorkOnlyReturnsToOrdinaryMainPath(t *testing.T) {
	t.Parallel()
	a, chat, p, _, batch := newThreadMainFixture(t)
	batch.Receipts[0].SourceTurnID = "ordinary-human-turn"
	chat.parent.Turns = append(chat.parent.Turns, workspaceagent.Turn{ID: "ordinary-human-turn", UserID: p.SubjectID, WorkspaceID: batch.WorkspaceID, ConversationID: batch.ConversationID, Status: workspaceagent.TurnSucceeded})
	chat.child.Turns[0].ThreadSourceTurnID = "ordinary-human-turn"
	chat.receipts.batches = []api.CollaborationBatch{batch}
	handled, err := a.HandleBatch(t.Context(), p, batch)
	if handled || err != nil || chat.starts != 0 {
		t.Fatalf("ordinary path hijacked Work: %v %v starts=%d", handled, err, chat.starts)
	}
}

func TestNativeThreadPendingChecksCurrentWorkAndAuthority(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"none-active", "ordinary-source", "completed", "missing-source", "foreign-parent", "bad-list", "list-error", "missing-child", "missing-ack", "ack-error", "receipt-pending"} {
		t.Run(scenario, func(t *testing.T) {
			a, chat, p, root, batch := newThreadMainFixture(t)
			chat.receipts.pending = false
			chat.receipts.batches = nil
			chat.thread.ActiveTurnCount = 1
			chat.child.Turns[0].Status = workspaceagent.TurnQueued
			wantError, wantPending := false, false
			switch scenario {
			case "none-active":
				chat.thread.ActiveTurnCount = 0
			case "ordinary-source":
				chat.child.Turns[0].ThreadSourceTurnID = "ordinary-turn"
			case "completed":
				chat.child.Turns[0].Status = workspaceagent.TurnSucceeded
			case "missing-source":
				chat.child.Turns[0].ThreadSourceTurnID = ""
			case "foreign-parent":
				chat.thread.ParentConversationID, wantError = "another-main", true
			case "bad-list":
				chat.listResponse, wantError = json.RawMessage(`{`), true
			case "list-error":
				chat.listError, wantError = errors.New("list unavailable"), true
			case "missing-child":
				chat.child.Conversation.ID, wantError = "another-thread", true
			case "missing-ack":
				a.ack, wantError = nil, true
			case "ack-error":
				chat.receipts.err, wantError = errors.New("receipts unavailable"), true
			case "receipt-pending":
				chat.receipts.pending, wantPending = true, true
				chat.receipts.batches = []api.CollaborationBatch{batch}
			}
			pending, err := a.pendingNativeThreadWork(t.Context(), p, root, chat.parent.Conversation)
			if (err != nil) != wantError || pending != wantPending {
				t.Fatalf("pending=%v err=%v; want pending=%v error=%v", pending, err, wantPending, wantError)
			}
		})
	}
}

func TestNativeThreadRejectsMixedWorkAndOrdinarySources(t *testing.T) {
	t.Parallel()
	a, chat, p, _, batch := newThreadMainFixture(t)
	source := chat.parent.Turns[0]
	source.ID = "ordinary-main-turn"
	chat.parent.Turns = append(chat.parent.Turns, source)
	child := chat.child.Turns[0]
	child.ID, child.ThreadSourceTurnID = "ordinary-child-turn", source.ID
	chat.child.Turns = append(chat.child.Turns, child)
	receipt := batch.Receipts[0]
	receipt.ID, receipt.InvocationID, receipt.SourceTurnID = "ordinary-receipt", child.ID, source.ID
	batch.Receipts = append(batch.Receipts, receipt)
	chat.receipts.batches = []api.CollaborationBatch{batch}
	if handled, err := a.HandleBatch(t.Context(), p, batch); !handled || !errors.Is(err, collaborationrun.ErrForbidden) || chat.starts != 0 {
		t.Fatalf("mixed sources escaped Work gate: handled=%v starts=%d %v", handled, chat.starts, err)
	}
}

func TestNativeThreadPendingWorkPreventsPrematureMainCompletion(t *testing.T) {
	t.Parallel()
	a, chat, p, root, _ := newThreadMainFixture(t)
	chat.receipts.pending = false
	chat.receipts.batches = nil
	chat.thread.ActiveTurnCount = 1
	chat.child.Turns[0].Status = workspaceagent.TurnRunning
	pending, err := a.pendingNativeThreadWork(t.Context(), p, root, chat.parent.Conversation)
	if err != nil || !pending {
		t.Fatalf("pending=%v %v", pending, err)
	}
	if err = a.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.State != collaborationrun.RootActive {
		t.Fatalf("root finished during child execution: %+v %v", current, err)
	}
}
