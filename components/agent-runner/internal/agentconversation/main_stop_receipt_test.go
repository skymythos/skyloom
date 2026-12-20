package agentconversation

import (
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type mainStopReceiptFixture struct {
	store  *Store
	parent api.Conversation
	source api.Turn
	thread api.Thread
	child  api.Turn
}

func newMainStopReceiptFixture(t *testing.T) mainStopReceiptFixture {
	t.Helper()
	s := openTest(t)
	project, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	q := threadCreateRequest(project, parent, "stop-child")
	q.TurnID = source.ID
	thread := createThreadFixture(t, s, q)
	input := threadAcceptance(t, s, thread, "working")
	input.ThreadSourceTurnID = source.ID
	child, _, err := s.Accept(t.Context(), input, "stop-child-work")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), thread.WorkspaceID, thread.ID, child.Turn.ID); err != nil {
		t.Fatal(err)
	}
	return mainStopReceiptFixture{s, parent, source, thread, child.Turn}
}
func (f mainStopReceiptFixture) stop(t *testing.T, special bool) {
	t.Helper()
	d, err := f.store.Detail(t.Context(), f.parent.WorkspaceID, f.parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	source := d.Turns[0]
	if special {
		_, _, err = f.store.stopMainTurn(t.Context(), f.parent.WorkspaceID, f.parent.ID, source.ID, source.Revision)
	} else {
		_, _, err = f.store.Cancel(t.Context(), f.parent.WorkspaceID, f.parent.ID, source.ID, source.Revision)
	}
	if err != nil {
		t.Fatal(err)
	}
	d, err = f.store.Detail(t.Context(), f.thread.WorkspaceID, f.thread.ID)
	if err != nil || len(d.Turns) != 1 || d.Turns[0].Status != "running" {
		t.Fatalf("stopped main changed child: %+v %v", d, err)
	}
}
func (f mainStopReceiptFixture) completeChild(t *testing.T) []api.CollaborationBatch {
	t.Helper()
	if err := f.store.AppendNative(t.Context(), f.thread.WorkspaceID, f.thread.ID, f.child.ID, native.Event{Sequence: 1, Kind: "completed", Text: "real stored Thread delivery"}); err != nil {
		t.Fatal(err)
	}
	pending, err := f.store.PendingCollaboration(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return pending
}
func TestMainStopPreservesThreadReceiptAndConsumesAuthoritativeBatch(t *testing.T) {
	t.Parallel()
	f := newMainStopReceiptFixture(t)
	f.stop(t, true)
	batches := f.completeChild(t)
	if len(batches) != 1 || len(batches[0].Receipts) != 1 || batches[0].Receipts[0].SourceTurnID != f.source.ID || batches[0].Receipts[0].InvocationID != f.child.ID {
		t.Fatalf("stopped response suppressed Thread delivery: %+v", batches)
	}
	input := inboxAcceptance(batches[0])
	input.Conversation = f.parent
	accepted, fresh, err := f.store.Accept(t.Context(), input, "main-stop-delivery")
	if err != nil || !fresh || accepted.Turn.CollaborationRootTurnID != f.source.ID {
		t.Fatalf("authoritative batch not consumable: %+v %v %v", accepted, fresh, err)
	}
	if accepted.Message.Action != projectThreadCoordinationAction {
		t.Fatalf("Thread continuation became public user reply: %+v", accepted.Message)
	}
	if pending, err := f.store.HasPendingCollaboration(t.Context(), f.parent.WorkspaceID, f.parent.ID); err != nil || pending {
		t.Fatalf("batch not consumed: %v %v", pending, err)
	}
}
func TestMainStopOrdinaryCancellationBarrierStillWins(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"ordinary-cancel", "later-ordinary-barrier"} {
		t.Run(scenario, func(t *testing.T) {
			f := newMainStopReceiptFixture(t)
			f.stop(t, scenario == "later-ordinary-barrier")
			if scenario == "later-ordinary-barrier" {
				next := fixture("later-main")
				next.Conversation, next.CreateConversation = f.parent, false
				next.Message.ConversationID, next.Turn.ConversationID = f.parent.ID, f.parent.ID
				accepted, _, err := f.store.Accept(t.Context(), next, "later-main")
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err = f.store.Cancel(t.Context(), f.parent.WorkspaceID, f.parent.ID, accepted.Turn.ID, accepted.Turn.Revision); err != nil {
					t.Fatal(err)
				}
			}
			if pending := f.completeChild(t); len(pending) != 0 {
				t.Fatalf("ordinary stop barrier bypassed: %+v", pending)
			}
		})
	}
}
func TestMainStopReceiptCannotCrossConversationOrWorkspace(t *testing.T) {
	t.Parallel()
	f := newMainStopReceiptFixture(t)
	f.stop(t, true)
	batches := f.completeChild(t)
	if len(batches) != 1 {
		t.Fatal(batches)
	}
	foreign := f.parent
	foreign.ID = "foreign-discussion"
	foreign.ProjectRole = "discussion"
	foreign, err := f.store.Prepare(t.Context(), foreign)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"conversation", "workspace"} {
		input := inboxAcceptance(batches[0])
		input.Conversation = f.parent
		if scope == "conversation" {
			input.Conversation = foreign
		} else {
			input.Conversation.WorkspaceID = "other-workspace"
		}
		input.Message.ConversationID, input.Turn.ConversationID = input.Conversation.ID, input.Conversation.ID
		input.Turn.WorkspaceID = input.Conversation.WorkspaceID
		if _, _, err = f.store.Accept(t.Context(), input, "foreign-"+scope); err == nil {
			t.Fatalf("cross-%s consumed receipt", scope)
		}
	}
	pending, err := f.store.PendingCollaboration(t.Context())
	if err != nil || len(pending) != 1 || pending[0].ID != batches[0].ID {
		t.Fatalf("foreign attempt changed original batch: %+v %v", pending, err)
	}
}
