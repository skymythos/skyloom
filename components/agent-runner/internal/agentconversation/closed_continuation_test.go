package agentconversation

import (
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

func closedDiscussionFixture(t *testing.T) (*Store, api.Thread, api.Accept) {
	t.Helper()
	s := openTest(t)
	p := createProjectFixture(t, s, "closed-project")
	c := sessionCreationConversation("closed-discussion", p.ID)
	c.ProjectRole = "discussion"
	if _, err := s.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	th, err := s.Thread(t.Context(), c.WorkspaceID, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	in := threadAcceptance(t, s, th, "source")
	if _, _, err = s.Accept(t.Context(), in, "source"); err != nil {
		t.Fatal(err)
	}
	return s, th, in
}
func closeFixtureThread(t *testing.T, s *Store, th api.Thread) {
	t.Helper()
	current, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	q := api.Request{Operation: "project.thread.archive", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "archive", Value: encode(map[string]any{"archived": true, "expectedRevision": current.Revision})}
	if _, err = s.ThreadOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
}
func TestClosedQueuedUserEditRejected(t *testing.T) {
	t.Parallel()
	s, th, in := closedDiscussionFixture(t)
	closeFixtureThread(t, s, th)
	before, err := s.Detail(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EditQueued(t.Context(), th.WorkspaceID, th.ID, in.Turn.ID, "改写", before.Turns[0].Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("closed edit=%v", err)
	}
	after, err := s.Detail(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(encode(before.Messages)) != string(encode(after.Messages)) || string(encode(before.Turns)) != string(encode(after.Turns)) {
		t.Fatal("rejected edit mutated message or turn")
	}
}
func TestClosedDiscussionConsumesOnlyValidCollaborationBatch(t *testing.T) {
	t.Parallel()
	s, th, in := closedDiscussionFixture(t)
	finishInboxTurn(t, s, in)
	inboxMember(t, s, in, "member", "ready")
	closeFixtureThread(t, s, th)
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 {
		t.Fatalf("batch=%+v %v", batches, err)
	}
	next := inboxAcceptance(batches[0])
	next.Conversation = in.Conversation
	forged := next
	forged.CollaborationBatchID = "foreign"
	if _, _, err = s.Accept(t.Context(), forged, "forged"); !errors.Is(err, ErrConflict) {
		t.Fatalf("foreign batch=%v", err)
	}
	if _, _, err = s.Accept(t.Context(), next, "valid-batch"); err != nil {
		t.Fatalf("valid closed batch=%v", err)
	}
}
func TestClosedMemberContinuationKeepsInvocationIdentity(t *testing.T) {
	t.Parallel()
	s, th, in := closedDiscussionFixture(t)
	member := map[string]any{"id": "member", "workspaceId": th.WorkspaceID, "conversationId": th.ID, "userId": "owner", "status": "working", "revision": 1, "lastInvocationId": "invocation", "_invocationTurnId": in.Turn.ID}
	if _, err := s.db.Exec("INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,'member',1,?)", "member", th.ID, encode(member)); err != nil {
		t.Fatal(err)
	}
	closeFixtureThread(t, s, th)
	member["revision"] = 2
	event := encode(map[string]string{"id": "event", "conversationId": th.ID, "actorUserId": "owner"})
	q := api.Collaboration{ID: "member", Revision: 1, Value: encode(member), Event: event}
	if _, err := s.Collaboration(t.Context(), th.WorkspaceID, th.ID, "members.update", q); err != nil {
		t.Fatalf("same invocation=%v", err)
	}
	member["lastInvocationId"] = "new-invocation"
	member["revision"] = 3
	q.Revision = 2
	q.Value = encode(member)
	if _, err := s.Collaboration(t.Context(), th.WorkspaceID, th.ID, "members.update", q); !errors.Is(err, ErrConflict) {
		t.Fatalf("new invocation=%v", err)
	}
}

// 拒绝路径不能借关闭状态创建成员、换调用、恢复已结束调用或指向未知来源。
func TestClosedMemberContinuationRejectsUnprovenOrigins(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, status, invocation, source string
		exists                           bool
	}{
		{"missing-member", "working", "invocation", "source", false},
		{"missing-invocation", "working", "", "source", true},
		{"terminal-member", "ready", "invocation", "source", true},
		{"missing-source", "working", "invocation", "", true},
		{"unknown-source", "working", "invocation", "unknown", true},
		{"canceled-source", "working", "invocation", "canceled", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, th, in := closedDiscussionFixture(t)
			closeFixtureThread(t, s, th)
			source := tc.source
			if source == "source" {
				source = in.Turn.ID
			}
			if source == "canceled" {
				source = in.Turn.ID
				if _, err := s.db.Exec("UPDATE turns SET status='canceled',document=json_set(document,'$.status','canceled') WHERE id=?", source); err != nil {
					t.Fatal(err)
				}
			}
			member := memberDocument{ID: "member", WorkspaceID: th.WorkspaceID, ConversationID: th.ID, UserID: "owner", Status: tc.status, Revision: 1, LastInvocationID: tc.invocation, InvocationTurnID: source}
			if tc.name == "unknown-source" {
				member.LastInvocationTurnID = member.InvocationTurnID
				member.InvocationTurnID = ""
			}
			if tc.exists {
				if _, err := s.db.Exec("INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,'member',1,?)", member.ID, th.ID, encode(member)); err != nil {
					t.Fatal(err)
				}
			}
			member.Status = "working"
			member.Revision = 2
			tx, err := s.db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			err = s.authorizeMemberThread(t.Context(), tx, "member", member)
			if err == nil {
				t.Fatal("unproven continuation accepted")
			}
		})
	}
}
func TestInvalidConversationProjectRolesAndMainPrepareReplay(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "role-project")
	invalid := sessionCreationConversation("bad", p.ID)
	invalid.ProjectRole = "other"
	if _, err := s.Prepare(t.Context(), invalid); !errors.Is(err, ErrInvalid) {
		t.Fatalf("prepare invalid role=%v", err)
	}
	in := fixture("bad")
	in.Conversation = invalid
	if _, _, err := s.Accept(t.Context(), in, "bad"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accept invalid role=%v", err)
	}
	main := sessionCreationConversation("main", p.ID)
	preparedMain, err := s.Prepare(t.Context(), main)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prepare(t.Context(), main); err != nil {
		t.Fatalf("main prepare replay=%v", err)
	}
	mainWithRole := main
	mainWithRole.ProjectRole = "main"
	replayedWithRole, err := s.Prepare(t.Context(), mainWithRole)
	if err != nil || replayedWithRole.ID != preparedMain.ID || replayedWithRole.ProjectRole != "" {
		t.Fatalf("main prepare replay with role=%+v %v", replayedWithRole, err)
	}
	in = fixture("unbound")
	in.Conversation.ProjectRole = "discussion"
	if _, _, err := s.Accept(t.Context(), in, "unbound"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbound discussion=%v", err)
	}
}
