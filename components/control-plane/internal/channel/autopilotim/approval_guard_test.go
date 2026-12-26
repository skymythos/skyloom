package autopilotim

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestCheckTextApprovalAuthorityBlocksOtherMemberEvenWithoutMemoryCard(t *testing.T) {
	store := autopilot.NewMemoryStore()
	svc := &autopilot.Service{Store: store}
	b := &Bridge{service: svc, cards: newCardStore()}
	conn := autopilot.IMConnection{ID: "aim-1", WorkspaceID: "ws-1", AgentID: "ma-1", Provider: "feishu"}
	sess := autopilot.Session{
		ID:              "sess-1",
		WorkspaceID:     "ws-1",
		CreatedBy:       "user-origin",
		CallerID:        "user-origin",
		PendingApproval: &managed.ToolApprovalRequest{ApprovalID: "appr-1", ToolName: "lark_im_messages_send"},
	}
	if _, err := store.CreateSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(t.Context(), "ws-1", autopilot.SessionEvent{
		ID: "evt-1", SessionID: "sess-1", Kind: "user.message", ActorID: "user-origin",
	}); err != nil {
		t.Fatal(err)
	}

	otherEv := imgateway.InboundEvent{SenderExternalID: "ou_other", ChatType: imgateway.ChatTypeGroup}
	if b.checkTextApprovalAuthority(t.Context(), conn, sess, nil, otherEv, "user-other") {
		t.Fatal("expected other user text approval to be rejected after memory card loss")
	}
	originEv := imgateway.InboundEvent{SenderExternalID: "ou_origin", ChatType: imgateway.ChatTypeGroup}
	if !b.checkTextApprovalAuthority(t.Context(), conn, sess, nil, originEv, "user-origin") {
		t.Fatal("expected origin user text approval to succeed")
	}

	rec := &cardRecord{ReplyID: "r-1", ConnectionID: "aim-1", SessionID: "sess-1", ApprovalID: "appr-1", OriginOpenID: "ou_origin"}
	if b.checkTextApprovalAuthority(t.Context(), conn, sess, rec, otherEv, "user-origin") {
		t.Fatal("expected mismatched OriginOpenID to be rejected even if actor string matches")
	}
}
