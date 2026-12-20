package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func runningPostgresEventFixture(t *testing.T) (hostedHistoryFixture, workspaceagent.Lease, workspaceagent.Event) {
	t.Helper()
	f := newHostedHistoryFixture(t, 0)
	lease, err := f.repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "event-order", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, event, err := f.repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	return f, lease, event
}

func waitPostgresEventLock(t *testing.T, ctx context.Context, f hostedHistoryFixture, completed <-chan error, query string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := f.repository.PoolForTest().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE $1)`, query).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case err = <-completed:
			t.Fatalf("writer completed before conversation lock was released: %v", err)
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestPostgresEventCommitOrderKeepsApplyBeforeQueuedAccept(t *testing.T) {
	f, lease, prior := runningPostgresEventFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	guard, err := f.repository.PoolForTest().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Release()
	if _, err = guard.Exec(ctx, `SELECT pg_advisory_lock(166617,501)`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = guard.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(166617,501)`) }()
	_, err = f.repository.PoolForTest().Exec(ctx, `CREATE FUNCTION commit_order_test_barrier() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
   IF NEW.type='turn.running' AND NEW.payload->>'probe'='latecommit' THEN
     PERFORM pg_advisory_xact_lock(166617,501);
   END IF;
   RETURN NEW;
 END $$;
 CREATE TRIGGER commit_order_test_barrier AFTER INSERT ON workspace_agent_events FOR EACH ROW EXECUTE FUNCTION commit_order_test_barrier()`)
	if err != nil {
		t.Fatal(err)
	}
	lowResult, highResult := make(chan error, 1), make(chan error, 1)
	var low workspaceagent.Event
	var high workspaceagent.Acceptance
	go func() {
		var applyErr error
		_, low, applyErr = f.repository.Apply(ctx, lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning, Data: json.RawMessage(`{"probe":"latecommit"}`)}})
		lowResult <- applyErr
	}()
	waitPostgresEventLock(t, ctx, f, lowResult, "INSERT INTO workspace_agent_events%")
	go func() {
		var acceptErr error
		high, acceptErr = f.service.StartTurn(ctx, workspaceagent.StartTurnRequest{UserID: f.user, WorkspaceID: f.workspace, ConversationID: f.accepted.Conversation.ID, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "queue next while running", IdempotencyKey: "event-order-next", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
		highResult <- acceptErr
	}()
	waitPostgresEventLock(t, ctx, f, highResult, "UPDATE workspace_chat_conversations SET action_mode_requested=%")
	page := f.page(t, api.HistoryQuery{})
	if page.History.SnapshotCursor != prior.Cursor {
		t.Fatalf("uncommitted events crossed snapshot: %+v", page.History)
	}
	// 另一个会话仍能提交，不把串行边界扩大到整个 workspace 或全库。
	if _, err = f.service.StartTurn(ctx, workspaceagent.StartTurnRequest{UserID: f.user, WorkspaceID: f.workspace, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "other conversation", IdempotencyKey: "event-order-other", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock}); err != nil {
		t.Fatal(err)
	}
	if _, err = guard.Exec(ctx, `SELECT pg_advisory_unlock(166617,501)`); err != nil {
		t.Fatal(err)
	}
	if err = <-lowResult; err != nil {
		t.Fatal(err)
	}
	if err = <-highResult; err != nil {
		t.Fatal(err)
	}
	if low.Cursor >= high.Events[0].Cursor {
		t.Fatalf("commit reordered low=%d high=%d", low.Cursor, high.Events[0].Cursor)
	}
	events, err := f.repository.ConversationEventsAfterForTest(ctx, f.user, f.workspace, f.accepted.Conversation.ID, prior.Cursor)
	if err != nil || len(events) != 2 || events[0].Cursor != low.Cursor || events[1].Cursor != high.Events[0].Cursor {
		t.Fatalf("SSE lost event: %+v %v", events, err)
	}
	page = f.page(t, api.HistoryQuery{})
	if page.History.SnapshotCursor != high.Events[0].Cursor {
		t.Fatalf("snapshot=%+v", page.History)
	}
	history, err := f.repository.GetConversationEventHistory(ctx, f.user, f.workspace, f.accepted.Conversation.ID, api.EventHistoryQuery{AfterCursor: prior.Cursor, ThroughCursor: page.History.SnapshotCursor})
	if err != nil || len(history.Events) != 2 || history.Events[0].Cursor != low.Cursor || history.Events[1].Cursor != high.Events[0].Cursor {
		t.Fatalf("history lost event: %+v %v", history, err)
	}
}

func TestPostgresEventWritersLockConversationBeforeExecutionRows(t *testing.T) {
	for _, kind := range []string{"apply", "activity", "cancel", "create", "decide", "complete"} {
		t.Run(kind, func(t *testing.T) {
			f, lease, _ := runningPostgresEventFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			proposal := workspaceagent.ActionProposal{ID: "event-order-proposal", ConversationID: f.accepted.Conversation.ID, TurnID: lease.Turn.ID, WorkspaceID: f.workspace, UserID: f.user, Kind: "task.create", Summary: "confirm", Payload: json.RawMessage(`{}`), Status: workspaceagent.ProposalPending, Revision: 1, CreatedAt: time.Now(), UpdatedAt: time.Now()}
			if kind == "decide" || kind == "complete" {
				var err error
				proposal, err = f.repository.CreateProposal(ctx, proposal)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "complete" {
					proposal, _, err = f.repository.DecideProposal(ctx, f.user, f.workspace, proposal.ID, workspaceagent.ProposalApprove, proposal.Revision, "order-approval", time.Now())
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			guard, err := f.repository.PoolForTest().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = guard.Rollback(context.WithoutCancel(ctx)) }()
			if err = workspaceagent.LockPostgresEventConversation(ctx, guard, f.accepted.Conversation.ID); err != nil {
				t.Fatal(err)
			}
			completed := make(chan error, 1)
			go func() {
				var writeErr error
				switch kind {
				case "apply":
					_, _, writeErr = f.repository.Apply(ctx, lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
				case "activity":
					writeErr = f.repository.AppendToolActivity(ctx, lease, workspaceagent.Event{Type: workspaceagent.EventToolActivity, Data: json.RawMessage(`{"callId":"order-call","toolName":"tool","status":"running"}`)})
				case "cancel":
					_, _, writeErr = f.repository.Cancel(ctx, f.user, f.workspace, f.accepted.Conversation.ID, lease.Turn.ID, lease.Turn.Revision, time.Now())
				case "create":
					_, writeErr = f.repository.CreateProposal(ctx, proposal)
				case "decide":
					_, _, writeErr = f.repository.DecideProposal(ctx, f.user, f.workspace, proposal.ID, workspaceagent.ProposalApprove, proposal.Revision, "order-approval", time.Now())
				case "complete":
					_, writeErr = f.repository.CompleteProposal(ctx, proposal.ID, "order-approval", workspaceagent.ActionResult{ResourceKind: "task", ResourceID: "created-task"}, time.Now())
				}
				completed <- writeErr
			}()
			waitPostgresEventLock(t, ctx, f, completed, "SELECT id FROM workspace_chat_conversations WHERE id=$1 FOR NO KEY UPDATE%")
			// 等待 Conversation 时不能已持有执行行，避免与已有 conversation→行锁路径成环。
			for _, query := range []string{`SELECT id FROM workspace_agent_turns WHERE id=$1 FOR UPDATE NOWAIT`, `SELECT run_id FROM workspace_agent_turn_jobs WHERE turn_id=$1 FOR UPDATE NOWAIT`, `SELECT id FROM workspace_agent_action_proposals WHERE turn_id=$1 FOR UPDATE NOWAIT`} {
				rows, queryErr := guard.Query(ctx, query, lease.Turn.ID)
				if queryErr != nil {
					t.Fatal(queryErr)
				}
				for rows.Next() {
				}
				rows.Close()
				if queryErr = rows.Err(); queryErr != nil {
					t.Fatal(queryErr)
				}
			}
			if err = guard.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case err = <-completed:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}

func TestPostgresEventConversationWaitCancellationRollsBack(t *testing.T) {
	f, lease, prior := runningPostgresEventFixture(t)
	guard, err := f.repository.PoolForTest().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = guard.Rollback(context.Background()) }()
	if err = workspaceagent.LockPostgresEventConversation(t.Context(), guard, f.accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	completed := make(chan error, 1)
	go func() {
		_, _, applyErr := f.repository.Apply(ctx, lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
		completed <- applyErr
	}()
	waitPostgresEventLock(t, ctx, f, completed, "SELECT id FROM workspace_chat_conversations WHERE id=$1 FOR NO KEY UPDATE%")
	cancel()
	if err = <-completed; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	if err = guard.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	events, err := f.repository.ConversationEventsAfterForTest(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID, prior.Cursor)
	if err != nil || len(events) != 0 {
		t.Fatalf("canceled wait mutated events: %+v %v", events, err)
	}
	if _, _, err = f.repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}}); err != nil {
		t.Fatal(err)
	}
}
