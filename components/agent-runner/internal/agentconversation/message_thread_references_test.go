package agentconversation

import (
	"encoding/json"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

func referenceParentTurn(t *testing.T, s *Store, parent api.Conversation, id string) api.Acceptance {
	t.Helper()
	in := fixture(id)
	in.Conversation = parent
	in.CreateConversation = false
	in.Message.ConversationID = parent.ID
	in.Turn.ConversationID = parent.ID
	accepted, _, err := s.Accept(t.Context(), in, id)
	if err != nil {
		t.Fatal(err)
	}
	return accepted
}
func messageReferences(t *testing.T, s *Store, parent api.Conversation, id string) []api.MessageThreadReference {
	t.Helper()
	detail, err := s.Detail(t.Context(), parent.WorkspaceID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range detail.Messages {
		if m.ID == id {
			return m.ThreadReferences
		}
	}
	t.Fatalf("message missing: %s", id)
	return nil
}
func TestMessageThreadReferencesPreserveDispatchSourcesAndReuse(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := referenceParentTurn(t, s, parent, "first")
	if err := s.Start(t.Context(), parent.WorkspaceID, parent.ID, source.Turn.ID); err != nil {
		t.Fatal(err)
	}
	q := threadCreateRequest(p, parent, "child-a")
	q.TurnID = source.Turn.ID
	a := createThreadFixture(t, s, q)
	q = threadCreateRequest(p, parent, "child-b")
	q.TurnID = source.Turn.ID
	b := createThreadFixture(t, s, q)
	if err := s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已派发"}); err != nil {
		t.Fatal(err)
	}
	second := referenceParentTurn(t, s, parent, "second")
	if err := s.Start(t.Context(), parent.WorkspaceID, parent.ID, second.Turn.ID); err != nil {
		t.Fatal(err)
	}
	reuse := threadAcceptance(t, s, a, "reuse")
	reuse.ThreadSourceTurnID = second.Turn.ID
	if _, _, err := s.Accept(t.Context(), reuse, "reuse"); err != nil {
		t.Fatal(err)
	}
	closeFixtureThread(t, s, b)
	firstRefs := messageReferences(t, s, parent, source.Message.ID)
	if len(firstRefs) != 2 || firstRefs[0].ConversationID != a.ID || firstRefs[1].ConversationID != b.ID {
		t.Fatalf("first sources=%+v", firstRefs)
	}
	secondRefs := messageReferences(t, s, parent, second.Message.ID)
	if len(secondRefs) != 1 || secondRefs[0].ConversationID != a.ID || secondRefs[0].Relation != "dispatch" || secondRefs[0].ProjectID != p.ID {
		t.Fatalf("reuse source=%+v", secondRefs)
	}
	var persisted []byte
	if err := s.db.QueryRow("SELECT document FROM messages WHERE id=?", source.Message.ID).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	var stored api.Message
	if err := json.Unmarshal(persisted, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.ThreadReferences) != 0 {
		t.Fatal("Detail mutated historical message")
	}
}
func TestMessageThreadReferencesReceiptScopeAndUnlinkedHistory(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := referenceParentTurn(t, s, parent, "receipt")
	a := createThreadFixture(t, s, threadCreateRequest(p, parent, "child-a"))
	b := createThreadFixture(t, s, threadCreateRequest(p, parent, "child-b"))
	other := createProjectFixture(t, s, "other")
	foreign := sessionCreationConversation("foreign-main", other.ID)
	if _, err := s.Prepare(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	f := createThreadFixture(t, s, threadCreateRequest(other, foreign, "foreign-child"))
	refs := []api.CollaborationReceipt{
		{Kind: "project_thread", SessionID: a.ID, WorkspaceID: p.WorkspaceID, ConversationID: parent.ID},
		{Kind: "project_thread", SessionID: b.ID, WorkspaceID: p.WorkspaceID, ConversationID: parent.ID},
		{Kind: "project_thread", SessionID: f.ID, WorkspaceID: p.WorkspaceID, ConversationID: parent.ID},
		{Kind: "member", SessionID: a.ID, WorkspaceID: p.WorkspaceID, ConversationID: parent.ID},
		{Kind: "project_thread", SessionID: a.ID, WorkspaceID: "foreign", ConversationID: parent.ID},
	}
	batch := api.CollaborationBatch{ID: "batch", WorkspaceID: p.WorkspaceID, ConversationID: parent.ID, Receipts: refs}
	if _, err := s.db.Exec("INSERT INTO collaboration_batches(id,conversation,document,turn) VALUES(?,?,?,?)", batch.ID, parent.ID, encode(batch), source.Turn.ID); err != nil {
		t.Fatal(err)
	}
	got := messageReferences(t, s, parent, source.Message.ID)
	if len(got) != 2 || got[0].ConversationID != a.ID || got[1].ConversationID != b.ID || got[0].Relation != "receipt" {
		t.Fatalf("receipt targets=%+v", got)
	}
	old := referenceParentTurn(t, s, parent, "legacy")
	if got = messageReferences(t, s, parent, old.Message.ID); len(got) != 0 {
		t.Fatalf("guessed legacy target=%+v", got)
	}
	detail, err := s.Detail(t.Context(), foreign.WorkspaceID, foreign.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range detail.Messages {
		if len(m.ThreadReferences) != 0 {
			t.Fatalf("foreign references=%+v", m)
		}
	}
}

// 表范围与文档身份都须一致，损坏的引用不能泄露另一用户、项目或父会话。
func TestMessageThreadReferencesRejectMismatchedThreadIdentity(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"id", "workspaceId", "projectId", "parentConversationId", "context.project.userId"} {
		t.Run(field, func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			source := referenceParentTurn(t, s, parent, "source")
			th := createThreadFixture(t, s, threadCreateRequest(p, parent, "child"))
			if _, err := s.db.Exec("UPDATE project_threads SET document=json_set(document,'$.sourceTurnId',?,?,'foreign') WHERE id=?", source.Turn.ID, "$."+field, th.ID); err != nil {
				t.Fatal(err)
			}
			if got := messageReferences(t, s, parent, source.Message.ID); len(got) != 0 {
				t.Fatalf("mismatched %s leaked=%+v", field, got)
			}
		})
	}
}

// 损坏的持久来源返回读取错误，不能伪装成成功空链接。
func TestMessageThreadReferencesRejectCorruptOriginDocuments(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"thread", "turn", "receipt"} {
		t.Run(kind, func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			source := referenceParentTurn(t, s, parent, "source")
			th := createThreadFixture(t, s, threadCreateRequest(p, parent, "child"))
			switch kind {
			case "thread":
				if _, err := s.db.Exec("UPDATE project_threads SET document=json_set(document,'$.sourceTurnId',123) WHERE id=?", th.ID); err != nil {
					t.Fatal(err)
				}
			case "turn":
				in := threadAcceptance(t, s, th, "child-turn")
				accepted, _, err := s.Accept(t.Context(), in, "child-turn")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.db.Exec("UPDATE turns SET document=json_set(document,'$.threadSourceTurnId',123) WHERE id=?", accepted.Turn.ID); err != nil {
					t.Fatal(err)
				}
			case "receipt":
				raw := encode(map[string]any{"id": "batch", "workspaceId": p.WorkspaceID, "conversationId": parent.ID, "receipts": "broken"})
				if _, err := s.db.Exec("INSERT INTO collaboration_batches(id,conversation,document,turn) VALUES(?,?,?,?)", "batch", parent.ID, raw, source.Turn.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Detail(t.Context(), parent.WorkspaceID, parent.ID); err == nil {
				t.Fatal("corrupt origin returned success")
			}
		})
	}
}

func TestMessageThreadReferencesProjectAssistantRepliesAndMainInputs(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	s.SetThreadWorkspace(&threadWorkspaceStub{})
	parent, source := mainInputFixture(t, s)
	p, err := s.project(t.Context(), s.db, parent.WorkspaceID, parent.ProjectID, true)
	if err != nil {
		t.Fatal(err)
	}
	rootCreate := threadCreateRequest(p, parent, "root-child")
	rootCreate.TurnID = source.ID
	rootCreate.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, SourceMessageID: source.MessageID, Title: "根消息子线程", Objective: "目标", Repositories: []string{}})
	thRoot := createThreadFixture(t, s, rootCreate)

	mainIn, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(parent, "supplement"), "supplement")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "message", Text: "根响应"}); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 2, Kind: "input", InputID: mainIn.MainInput.ID, InputState: api.MainInputDelivered}); err != nil {
		t.Fatal(err)
	}
	inputCreate := threadCreateRequest(p, parent, "input-child")
	inputCreate.TurnID = source.ID
	inputCreate.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, SourceMessageID: mainIn.Message.ID, Title: "补充消息子线程", Objective: "目标", Repositories: []string{}})
	thInput := createThreadFixture(t, s, inputCreate)
	inputTurn := threadAcceptance(t, s, thInput, "input-work")
	inputTurn.ThreadSourceTurnID = source.ID
	inputTurn.ThreadSourceMessageID = mainIn.Message.ID
	if _, _, err = s.Accept(t.Context(), inputTurn, "input-work"); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 3, Kind: "completed", Text: "分段回复"}); err != nil {
		t.Fatal(err)
	}

	rootReplyRefs := messageReferences(t, s, parent, source.ID+"-reply")
	if len(rootReplyRefs) != 1 || rootReplyRefs[0].ConversationID != thRoot.ID || rootReplyRefs[0].Relation != "dispatch" {
		t.Fatalf("root assistant reply refs=%+v", rootReplyRefs)
	}
	inputReplyRefs := messageReferences(t, s, parent, nativeSegmentID(source.ID, mainIn.MainInput.ID))
	if len(inputReplyRefs) != 1 || inputReplyRefs[0].ConversationID != thInput.ID || inputReplyRefs[0].Relation != "dispatch" {
		t.Fatalf("main_input_reply refs=%+v", inputReplyRefs)
	}

	finishInboxTurn(t, s, inputTurn)
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 {
		t.Fatalf("batches=%+v err=%v", batches, err)
	}
	coord := inboxAcceptance(batches[0])
	coord.Conversation = parent
	if _, _, err = s.Accept(t.Context(), coord, "coord-summary"); err != nil {
		t.Fatal(err)
	}
	finishInboxTurn(t, s, coord)
	summaryRefs := messageReferences(t, s, parent, coord.Turn.ID+"-reply")
	if len(summaryRefs) != 1 || summaryRefs[0].ConversationID != thInput.ID || summaryRefs[0].Relation != "receipt" {
		t.Fatalf("project_thread_summary refs=%+v", summaryRefs)
	}
}
