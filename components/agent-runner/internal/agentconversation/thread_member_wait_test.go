package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
)

func openWaitTestStore(t *testing.T) (*Store, *Server) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	server := &Server{ctx: t.Context(), store: store, generation: 7, running: map[string]context.CancelFunc{}}
	return store, server
}

func seedExecutionThread(t *testing.T, store *Store, convID, turnID string) (api.Conversation, api.Thread, api.Turn) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC()
	parent := api.Conversation{ID: "parent-conv", UserID: "owner", WorkspaceID: "ws", Type: "agent_session", ProjectID: "proj-1", RuntimeID: "codex", ActionMode: "automatic", CreatedAt: now, UpdatedAt: now}
	conv := api.Conversation{ID: convID, UserID: "owner", WorkspaceID: "ws", Type: "agent_session", ProjectID: "proj-1", ThreadID: convID, ParentConversationID: parent.ID, RuntimeID: "codex", ActionMode: "automatic", CreatedAt: now, UpdatedAt: now}
	th := api.Thread{ID: convID, ProjectID: "proj-1", WorkspaceID: "ws", ParentConversationID: parent.ID, Title: "impl", Kind: "execution", State: api.ThreadActive, NativeLoopAllowed: true, WorkItemID: "work-1", ExecutionGeneration: 2, RequirementsRevision: 3, OperationRevision: 1}
	turn := api.Turn{ID: turnID, ConversationID: convID, WorkspaceID: "ws", UserID: "owner", MessageID: "msg-1", ThreadSourceTurnID: "parent-t1", ThreadSourceMessageID: "parent-m1", WorkItemID: "work-1", ExecutionGeneration: 2, RequirementsRevision: 3, Status: "running", WorkMode: "default", Revision: 1, NextEventSequence: 1, CreatedAt: now, UpdatedAt: now}
	for _, c := range []api.Conversation{parent, conv} {
		if _, err := store.db.ExecContext(ctx, `INSERT OR IGNORE INTO conversations(id,workspace,document) VALUES(?,?,?)`, c.ID, c.WorkspaceID, encode(c)); err != nil {
			t.Fatal(err)
		}
	}
	project := api.Project{ID: "proj-1", UserID: "owner", WorkspaceID: "ws", MainConversationID: parent.ID, Name: "proj"}
	th.Context = api.ProjectContext{Project: project}
	if _, err := store.db.ExecContext(ctx, `INSERT OR IGNORE INTO projects(id,workspace,document) VALUES(?,?,?)`, project.ID, project.WorkspaceID, encode(project)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT OR IGNORE INTO project_threads(id,project,workspace,parent,state,revision,document) VALUES(?,?,?,?,?,?,?)`, th.ID, th.ProjectID, th.WorkspaceID, th.ParentConversationID, th.State, 1, encode(th)); err != nil {
		t.Fatal(err)
	}
	parentTurn := api.Turn{ID: "parent-t1", ConversationID: parent.ID, WorkspaceID: "ws", UserID: "owner", MessageID: "parent-m1", Status: "running", Revision: 1, NextEventSequence: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := store.db.ExecContext(ctx, `INSERT OR IGNORE INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,1)`, parentTurn.ID, parent.ID, encode(parentTurn), parentTurn.Status); err != nil {
		t.Fatal(err)
	}
	msg := api.Message{ID: turn.MessageID, ConversationID: convID, TurnID: turnID, Role: "user", Text: "do work", CreatedAt: now}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,1)`, msg.ID, convID, encode(msg)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,1)`, turn.ID, convID, encode(turn), turn.Status); err != nil {
		t.Fatal(err)
	}
	return conv, th, turn
}

func insertMemberDoc(t *testing.T, store *Store, convID, sessionID, invID, sourceTurnID, status string) {
	t.Helper()
	doc := map[string]any{
		"id": sessionID, "workspaceId": "ws", "conversationId": convID, "userId": "owner",
		"status": status, "revision": 1, "lastInvocationId": invID, "lastInvocationTurnId": sourceTurnID,
		"agent": map[string]string{"displayName": "role-" + sessionID},
	}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,?,1,?)`, sessionID, convID, "member", encode(doc)); err != nil {
		t.Fatal(err)
	}
}

func insertPendingReceipt(t *testing.T, store *Store, convID, receiptID, sessionID, invID, sourceTurnID, status string) {
	t.Helper()
	r := api.CollaborationReceipt{ID: receiptID, WorkspaceID: "ws", ConversationID: convID, SessionID: sessionID, InvocationID: invID, SourceTurnID: sourceTurnID, Status: status, Text: "done-" + invID, CreatedAt: time.Now().UTC()}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO collaboration_receipts(id,conversation,document,disposition) VALUES(?,?,?,'pending')`, receiptID, convID, encode(r)); err != nil {
		t.Fatal(err)
	}
}

func TestThreadMemberWaitPreArrivalReceiptAndSingleDelivery(t *testing.T) {
	ctx := t.Context()
	store, server := openWaitTestStore(t)
	_, th, turn := seedExecutionThread(t, store, "thread-pre", "turn-1")
	insertMemberDoc(t, store, th.ID, "mem-a", "inv-a", turn.ID, "ready")
	insertPendingReceipt(t, store, th.ID, "rec-a", "mem-a", "inv-a", turn.ID, "ready")

	wait, ok, err := store.PrepareThreadMemberWait(ctx, "ws", th.ID, turn.ID, "native-1", 1)
	if err != nil || !ok || !wait.Ready || wait.State != "ready" {
		t.Fatalf("PrepareThreadMemberWait = (%+v, %v, %v), want ready", wait, ok, err)
	}
	waitRaw, _ := json.Marshal(wait)
	if err = store.AppendNativeBatch(ctx, "ws", th.ID, turn.ID, []native.Event{{Sequence: 1, Kind: "yielded", Status: "end_turn", Data: waitRaw}}); err != nil {
		t.Fatal(err)
	}
	stopped, err := server.waitStoppedTurn(ctx, api.Request{Operation: api.OperationTurnWaitStopped, WorkspaceID: "ws", ConversationID: th.ID, TurnID: turn.ID})
	if err != nil || !stopped.Stopped || stopped.Status != "yielded" {
		t.Fatalf("waitStoppedTurn = (%+v, %v), want stopped/yielded", stopped, err)
	}
	batches, err := store.PendingCollaboration(ctx)
	if err != nil || len(batches) != 1 || len(batches[0].Receipts) != 1 || batches[0].Receipts[0].ID != "rec-a" {
		t.Fatalf("PendingCollaboration = (%+v, %v), want single rec-a batch", batches, err)
	}
	if _, _, err = store.Accept(ctx, api.Accept{
		Conversation: api.Conversation{ID: th.ID, UserID: "owner", WorkspaceID: "ws", Type: "agent_session", ProjectID: "proj-1", ThreadID: th.ID, ParentConversationID: "parent-conv", RuntimeID: "codex", ActionMode: "automatic"},
		Turn: api.Turn{
			ID: "turn-2", ConversationID: th.ID, WorkspaceID: "ws", UserID: "owner",
			MessageID: "msg-2", Status: "queued", WorkMode: "default", RequestSHA256: digest("resume-key-1"),
		},
		Message:              api.Message{ID: "msg-2", ConversationID: th.ID, TurnID: "turn-2", Role: "system", Action: "collaboration_receipt", Text: batches[0].Prompt()},
		CollaborationBatchID: batches[0].ID,
	}, "resume-key-1"); err != nil {
		t.Fatal(err)
	}
	gotWait, err := store.GetThreadMemberWait(ctx, "ws", th.ID, turn.ID)
	if err != nil || gotWait.State != "resumed" || gotWait.ResumeTurnID != "turn-2" {
		t.Fatalf("GetThreadMemberWait = (%+v, %v), want resumed/turn-2", gotWait, err)
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := store.turn(ctx, tx, "ws", th.ID, "turn-2")
	_ = tx.Rollback()
	if err != nil || resumed.ThreadSourceTurnID != turn.ThreadSourceTurnID || resumed.ExecutionGeneration != th.ExecutionGeneration {
		t.Fatalf("resumed turn = %+v, err=%v", resumed, err)
	}
	afterBatches, err := store.PendingCollaboration(ctx)
	if err != nil || len(afterBatches) != 0 {
		t.Fatalf("receipt redelivered: %+v %v", afterBatches, err)
	}
}

func TestThreadMemberWaitParallelBarrierAndEarlyAttention(t *testing.T) {
	t.Run("waits_for_both_then_batches", func(t *testing.T) {
		ctx := t.Context()
		store, _ := openWaitTestStore(t)
		_, th, turn := seedExecutionThread(t, store, "thread-par", "turn-par")
		insertMemberDoc(t, store, th.ID, "mem-test", "inv-test", turn.ID, "working")
		insertMemberDoc(t, store, th.ID, "mem-rev", "inv-rev", turn.ID, "working")
		if _, ok, err := store.PrepareThreadMemberWait(ctx, "ws", th.ID, turn.ID, "native-1", 1); err != nil || !ok {
			t.Fatalf("PrepareThreadMemberWait = (%v, %v)", ok, err)
		}
		if err := store.AppendNativeBatch(ctx, "ws", th.ID, turn.ID, []native.Event{{Sequence: 1, Kind: "yielded", Status: "end_turn"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(ctx, `UPDATE collaboration SET document=json_set(document,'$.status','ready') WHERE id='mem-test'`); err != nil {
			t.Fatal(err)
		}
		insertPendingReceipt(t, store, th.ID, "rec-test", "mem-test", "inv-test", turn.ID, "ready")
		early, err := store.PendingCollaboration(ctx)
		if err != nil || len(early) != 0 {
			t.Fatalf("early batch exposed while mem-rev still working: %+v %v", early, err)
		}
		if _, err = store.db.ExecContext(ctx, `UPDATE collaboration SET document=json_set(document,'$.status','ready') WHERE id='mem-rev'`); err != nil {
			t.Fatal(err)
		}
		insertPendingReceipt(t, store, th.ID, "rec-rev", "mem-rev", "inv-rev", turn.ID, "ready")
		batches, err := store.PendingCollaboration(ctx)
		if err != nil || len(batches) != 1 || len(batches[0].Receipts) != 2 {
			t.Fatalf("expected merged 2-receipt batch, got %+v %v", batches, err)
		}
	})

	t.Run("early_wake_on_failure", func(t *testing.T) {
		ctx := t.Context()
		store, _ := openWaitTestStore(t)
		_, th, turn := seedExecutionThread(t, store, "thread-fail", "turn-fail")
		insertMemberDoc(t, store, th.ID, "mem-test", "inv-test", turn.ID, "failed")
		insertMemberDoc(t, store, th.ID, "mem-rev", "inv-rev", turn.ID, "working")
		if _, ok, err := store.PrepareThreadMemberWait(ctx, "ws", th.ID, turn.ID, "native-1", 1); err != nil || !ok {
			t.Fatalf("PrepareThreadMemberWait = (%v, %v)", ok, err)
		}
		if err := store.AppendNativeBatch(ctx, "ws", th.ID, turn.ID, []native.Event{{Sequence: 1, Kind: "yielded", Status: "end_turn"}}); err != nil {
			t.Fatal(err)
		}
		insertPendingReceipt(t, store, th.ID, "rec-test", "mem-test", "inv-test", turn.ID, "failed")
		batches, err := store.PendingCollaboration(ctx)
		if err != nil || len(batches) != 1 || len(batches[0].Receipts) != 1 || batches[0].Receipts[0].Status != "failed" {
			t.Fatalf("expected early wake on failed member, got %+v %v", batches, err)
		}
	})
}

func TestThreadMemberWaitOverviewAndNoPrematureDelivery(t *testing.T) {
	ctx := t.Context()
	store, _ := openWaitTestStore(t)
	_, th, turn := seedExecutionThread(t, store, "thread-ov", "turn-ov")
	insertMemberDoc(t, store, th.ID, "mem-1", "inv-1", turn.ID, "working")
	if _, ok, err := store.PrepareThreadMemberWait(ctx, "ws", th.ID, turn.ID, "native-1", 1); err != nil || !ok {
		t.Fatalf("PrepareThreadMemberWait = (%v, %v)", ok, err)
	}
	if err := store.AppendNativeBatch(ctx, "ws", th.ID, turn.ID, []native.Event{{Sequence: 1, Kind: "yielded", Status: "end_turn"}}); err != nil {
		t.Fatal(err)
	}
	var parentReceipts, deliveries int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM collaboration_receipts WHERE conversation='parent-conv'`).Scan(&parentReceipts); err != nil || parentReceipts != 0 {
		t.Fatalf("yielded wrote parent receipt: count=%d err=%v", parentReceipts, err)
	}
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM project_thread_deliveries WHERE thread=?`, th.ID).Scan(&deliveries); err != nil || deliveries != 0 {
		t.Fatalf("yielded wrote delivery: count=%d err=%v", deliveries, err)
	}
	if err := store.projectThreadOverview(ctx, store.db, &th); err != nil {
		t.Fatal(err)
	}
	if th.Overview == nil || th.Overview.BoardColumn != "progress" || (th.Overview.ExecutionState != "waiting_members" && th.Overview.ExecutionState != "running") {
		t.Fatalf("overview = %+v, want progress/(waiting_members|running)", th.Overview)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE collaboration SET document=json_set(document,'$.status','ready') WHERE id='mem-1'`); err != nil {
		t.Fatal(err)
	}
	if err := store.projectThreadOverview(ctx, store.db, &th); err != nil {
		t.Fatal(err)
	}
	if th.Overview == nil || th.Overview.ExecutionState != "waiting_members" || th.Overview.BoardColumn != "progress" {
		t.Fatalf("overview after member ready = %+v, want waiting_members/progress", th.Overview)
	}
	if err := threadRequiredSettled(ctx, store.db, th); !errors.Is(err, ErrActive) {
		t.Fatalf("threadRequiredSettled = %v, want ErrActive", err)
	}
}
