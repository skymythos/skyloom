package agentconversation

import (
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestCollaborationAcknowledgementUsesExactReceiptSetAndFencesLateAcceptance(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("cancelled-continuation")
	if _, _, err := s.Accept(t.Context(), q, "human"); err != nil {
		t.Fatal(err)
	}
	for _, member := range []string{"first", "second"} {
		inboxMember(t, s, q, member, "ready")
	}
	finishInboxTurn(t, s, q)
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 || len(batches[0].Receipts) != 2 {
		t.Fatalf("missing batch: %+v %v", batches, err)
	}
	b := batches[0]
	ack := api.CollaborationAcknowledgement{BatchID: b.ID, ReceiverID: "cancelled-continuation-registration"}
	for _, ids := range [][]string{{b.Receipts[0].ID}, {b.Receipts[0].ID, b.Receipts[0].ID}, {b.Receipts[0].ID, "foreign"}} {
		ack.ReceiptIDs = ids
		if err = s.AcknowledgeCollaboration(t.Context(), "workspace", q.Conversation.ID, ack); !errors.Is(err, ErrConflict) {
			t.Fatalf("inexact receipt identities accepted: %v", err)
		}
	}
	ack.ReceiptIDs = []string{b.Receipts[1].ID, b.Receipts[0].ID}
	for range 2 {
		if err = s.AcknowledgeCollaboration(t.Context(), "workspace", q.Conversation.ID, ack); err != nil {
			t.Fatalf("same persisted identities could not revoke: %v", err)
		}
	}
	if _, _, err = s.Accept(t.Context(), inboxAcceptance(b), "collaboration-"+b.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("late native acceptance passed the acknowledgement fence: %v", err)
	}
}
