package agentconversation

import (
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

func TestCoordinatorAcknowledgesExactBatchWithoutCreatingHumanTurn(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("coordinator-inbox")
	if _, _, err := s.Accept(t.Context(), q, "human"); err != nil {
		t.Fatal(err)
	}
	inboxMember(t, s, q, "child", "ready")
	if pending, err := s.HasPendingCollaboration(t.Context(), "workspace", q.Conversation.ID); err != nil || !pending {
		t.Fatalf("busy hidden batch lost pending state: %v %v", pending, err)
	}
	finishInboxTurn(t, s, q)
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 {
		t.Fatalf("pending: %v %v", batches, err)
	}
	b := batches[0]
	ack := api.CollaborationAcknowledgement{BatchID: b.ID, ReceiverID: "role-root", ReceiptIDs: []string{"forged"}}
	if err = s.AcknowledgeCollaboration(t.Context(), "workspace", q.Conversation.ID, ack); !errors.Is(err, ErrConflict) {
		t.Fatalf("forged receipt accepted: %v", err)
	}
	ack.ReceiptIDs[0] = b.Receipts[0].ID
	for range 2 {
		if err = s.AcknowledgeCollaboration(t.Context(), "workspace", q.Conversation.ID, ack); err != nil {
			t.Fatal(err)
		}
	}
	if batches, err = s.PendingCollaboration(t.Context()); err != nil || len(batches) != 0 {
		t.Fatalf("ack replayed: %v %v", batches, err)
	}
	if pending, err := s.HasPendingCollaboration(t.Context(), "workspace", q.Conversation.ID); err != nil || pending {
		t.Fatalf("delivered batch remains pending: %v %v", pending, err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM turns`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("receipt became human turn: %d %v", count, err)
	}
	ack.ReceiverID = "other-root"
	if err = s.AcknowledgeCollaboration(t.Context(), "workspace", q.Conversation.ID, ack); !errors.Is(err, ErrConflict) {
		t.Fatalf("receiver changed: %v", err)
	}
}
