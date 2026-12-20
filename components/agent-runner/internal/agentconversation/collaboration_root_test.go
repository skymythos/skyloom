package agentconversation

import "testing"

func TestCollaborationRootIsDerivedFromReceiptsAndCannotBeSupplied(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("root-origin")
	q.Turn.CollaborationRootTurnID = "forged"
	a, _, err := s.Accept(t.Context(), q, "human")
	if err != nil || a.Turn.CollaborationRootTurnID != "" {
		t.Fatalf("human supplied root: %+v %v", a.Turn, err)
	}
	inboxMember(t, s, q, "member-a", "ready")
	finishInboxTurn(t, s, q)
	b, err := s.PendingCollaboration(t.Context())
	if err != nil || len(b) != 1 {
		t.Fatalf("batch=%v %v", b, err)
	}
	continued := inboxAcceptance(b[0])
	continued.Turn.CollaborationRootTurnID = "forged-again"
	first, _, err := s.Accept(t.Context(), continued, "first-continuation")
	if err != nil || first.Turn.CollaborationRootTurnID != q.Turn.ID {
		t.Fatalf("first root=%+v %v", first.Turn, err)
	}
	inboxMember(t, s, continued, "member-b", "ready")
	finishInboxTurn(t, s, continued)
	b, err = s.PendingCollaboration(t.Context())
	if err != nil || len(b) != 1 {
		t.Fatalf("second batch=%v %v", b, err)
	}
	second, _, err := s.Accept(t.Context(), inboxAcceptance(b[0]), "second-continuation")
	if err != nil || second.Turn.CollaborationRootTurnID != q.Turn.ID {
		t.Fatalf("root reset by second continuation: %+v %v", second.Turn, err)
	}
}
