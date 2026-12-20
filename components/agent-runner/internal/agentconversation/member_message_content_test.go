package agentconversation

import (
	"encoding/json"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func updateContentMember(t *testing.T, store *Store, conversation api.Conversation, memberID, turnID, invocation, state, text string, parts []contentv1.Part) {
	t.Helper()
	var raw []byte
	if err := store.db.QueryRowContext(t.Context(), `SELECT document FROM collaboration WHERE kind='member' AND id=?`, memberID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var member map[string]any
	if err := json.Unmarshal(raw, &member); err != nil {
		t.Fatal(err)
	}
	revision := uint64(member["revision"].(float64))
	member["revision"], member["status"] = revision+1, state
	member["_invocationTurnId"], member["lastInvocationId"] = turnID, invocation
	member["lastOutput"], member["lastContent"] = text, parts
	event := map[string]any{"id": memberID + "-" + invocation + "-" + state, "conversationId": conversation.ID, "actorUserId": "owner"}
	if _, err := store.Collaboration(t.Context(), conversation.WorkspaceID, conversation.ID, "members.update", api.Collaboration{ID: memberID, Revision: revision, Value: encode(member), Event: encode(event)}); err != nil {
		t.Fatal(err)
	}
}

func memberContent(toolID, label string) []contentv1.Part {
	var body chatcontent.Composer
	body.Present(toolID, contentCandidate(label))
	return body.Parts()
}

func TestNativeMemberContentFreezesInvocationReceiptAndAuthor(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	first := directRequest("member-a", "content-first")
	if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "content-first", first); err != nil {
		t.Fatal(err)
	}
	updateContentMember(t, s, c, "member-a", first.TurnID, "first", "working", "", nil)
	updateContentMember(t, s, c, "member-a", first.TurnID, "first", "ready", "", memberContent("first-ui", "第一次"))
	reply := storedContentMessage(t, s, first.TurnID+"-reply")
	assertContentKinds(t, reply, "ui")
	if reply.Text != "" || reply.Sender == nil || reply.Sender.SessionID != "member-a" {
		t.Fatalf("UI-only member response lost author: %+v", reply)
	}
	second := directRequest("member-a", "content-second")
	if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "content-second", second); err != nil {
		t.Fatal(err)
	}
	updateContentMember(t, s, c, "member-a", second.TurnID, "second", "working", "", nil)
	updateContentMember(t, s, c, "member-a", second.TurnID, "second", "ready", "", memberContent("second-ui", "第二次"))
	replay, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "content-first", first)
	if err != nil || len(replay.Content) != 1 || replay.Content[0].ToolCallID != "first-ui" || replay.Fresh {
		t.Fatalf("A/B/A replay read the current member's UI: %+v %v", replay, err)
	}
}

func TestNativeMemberContentFinalizationReplacesPreviousBodyOnce(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	request := directRequest("member-a", "final-content")
	if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "final-content", request); err != nil {
		t.Fatal(err)
	}
	updateContentMember(t, s, c, "member-a", request.TurnID, "initial", "working", "", nil)
	updateContentMember(t, s, c, "member-a", request.TurnID, "initial", "ready", "", memberContent("old-ui", "临时"))
	initial := storedContentMessage(t, s, request.TurnID+"-reply")
	updateContentMember(t, s, c, "member-a", request.TurnID, "continuation", "working", "", nil)
	updateContentMember(t, s, c, "member-a", request.TurnID, "continuation", "ready", "", memberContent("final-ui", "最终"))
	finalization := api.CollaborationFinalization{RootID: "content-root", TurnID: request.TurnID, SessionID: "member-a", InvocationID: "continuation"}
	for range 2 {
		if err := s.FinalizeCollaboration(t.Context(), c.WorkspaceID, c.ID, finalization); err != nil {
			t.Fatal(err)
		}
	}
	final := storedContentMessage(t, s, initial.ID)
	if len(final.Content) != 1 || final.Content[0].ToolCallID != "final-ui" || final.ContentRevision != initial.ContentRevision+1 || final.Sender.SessionID != "member-a" {
		t.Fatalf("final body stale or repeated: %+v", final)
	}
}

func TestNativeMemberFailureDoesNotPublishSuccessfulUIParts(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	request := directRequest("member-a", "failed-content")
	if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "failed-content", request); err != nil {
		t.Fatal(err)
	}
	updateContentMember(t, s, c, "member-a", request.TurnID, "failure", "working", "", nil)
	updateContentMember(t, s, c, "member-a", request.TurnID, "failure", "failed", "失败说明", memberContent("private-ui", "不能作成功交付"))
	failed := storedContentMessage(t, s, request.TurnID+"-reply")
	assertContentKinds(t, failed, "text")
	if failed.Text != "失败说明" {
		t.Fatalf("failure explanation lost: %+v", failed)
	}
}

func TestNativeMemberEmptyContentClearsProgressUIAndStaleOutput(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	request := directRequest("member-a", "clear-progress")
	if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "clear-progress", request); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMemberProgress(t.Context(), c.WorkspaceID, c.ID, request.TurnID, "member-a", contentTool(1, "old-ui", "临时UI")); err != nil {
		t.Fatal(err)
	}
	previous := storedContentMessage(t, s, request.TurnID+"-reply")
	updateContentMember(t, s, c, "member-a", request.TurnID, "clear", "working", "", nil)
	updateContentMember(t, s, c, "member-a", request.TurnID, "clear", "ready", "不能保留的旧文字", []contentv1.Part{})
	message := storedContentMessage(t, s, previous.ID)
	if message.Content == nil || len(message.Content) != 0 || message.Text != "" || message.ContentRevision != previous.ContentRevision+1 {
		t.Fatalf("explicit empty result resurrected previous output: %+v", message)
	}
	replay, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "clear-progress", request)
	if err != nil || replay.Content == nil || len(replay.Content) != 0 || replay.Text != "" {
		t.Fatalf("frozen replay did not clear text and UI: %+v %v", replay, err)
	}
	detail, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || detail.Messages[1].Content == nil || len(detail.Messages[1].Content) != 0 {
		t.Fatalf("legacy projection reattached cleared progress UI: %+v %v", detail, err)
	}
}

func TestNativeMemberFinalizationEmptyContentClearsStaleOutput(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	request := directRequest("member-a", "clear-final")
	if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "clear-final", request); err != nil {
		t.Fatal(err)
	}
	updateContentMember(t, s, c, "member-a", request.TurnID, "initial", "working", "", nil)
	updateContentMember(t, s, c, "member-a", request.TurnID, "initial", "ready", "旧文字", memberContent("old-ui", "临时"))
	previous := storedContentMessage(t, s, request.TurnID+"-reply")
	updateContentMember(t, s, c, "member-a", request.TurnID, "continuation", "working", "", nil)
	updateContentMember(t, s, c, "member-a", request.TurnID, "continuation", "ready", "不能保留的旧文字", []contentv1.Part{})
	finalization := api.CollaborationFinalization{RootID: "clear-root", TurnID: request.TurnID, SessionID: "member-a", InvocationID: "continuation"}
	for range 2 {
		if err := s.FinalizeCollaboration(t.Context(), c.WorkspaceID, c.ID, finalization); err != nil {
			t.Fatal(err)
		}
	}
	message := storedContentMessage(t, s, previous.ID)
	if message.Content == nil || len(message.Content) != 0 || message.Text != "" || message.ContentRevision != previous.ContentRevision+1 {
		t.Fatalf("final empty body retained old text or UI: %+v", message)
	}
}
