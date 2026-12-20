package agentconversation

import (
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

func TestDiscussionFirstSendAndMainBinding(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectKindFixture(t, s, "discussion-project", "repository")
	c := sessionCreationConversation("discussion", p.ID)
	c.ProjectRole = "discussion"
	c.Title = "新会话"
	prepared, err := s.Prepare(t.Context(), c)
	if err != nil || prepared.ID != c.ID || prepared.ThreadID != "" {
		t.Fatalf("prepare=%+v %v", prepared, err)
	}
	if replay, err := s.Prepare(t.Context(), c); err != nil || replay.ID != c.ID {
		t.Fatalf("replay=%+v %v", replay, err)
	}
	changed := c
	changed.ProjectRole = "main"
	if _, err = s.Prepare(t.Context(), changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("role drift=%v", err)
	}
	detail, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(detail.Turns) != 0 || len(detail.Messages) != 0 {
		t.Fatalf("prepare executed work=%+v %v", detail, err)
	}
	th, err := s.Thread(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || th.Kind != "discussion" || th.Source != "user" || th.WorkItemID != "" || th.RootPath != "" || th.ReviewStatus != "" || (th.Overview == nil || th.Overview.ReviewState != "" || th.Overview.LatestDelivery != nil) {
		t.Fatalf("discussion=%+v %v", th, err)
	}
	main, err := s.Prepare(t.Context(), sessionCreationConversation("main", p.ID))
	if err != nil || main.ID == "discussion" {
		t.Fatalf("main=%+v %v", main, err)
	}
	th, err = s.Thread(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || th.ParentConversationID != main.ID {
		t.Fatalf("parent=%+v %v", th, err)
	}
	snapshot, _, err := s.projectThreadSnapshotWithQueued(t.Context(), api.Request{WorkspaceID: c.WorkspaceID, ProjectID: p.ID, ConversationID: main.ID})
	if err != nil || len(snapshot.Threads) != 1 || snapshot.Threads[0].Kind != "discussion" {
		t.Fatalf("snapshot=%+v %v", snapshot, err)
	}
	in := threadAcceptance(t, s, th, "first")
	accepted, _, err := s.Accept(t.Context(), in, "first")
	if err != nil || accepted.Conversation.ID != c.ID || accepted.Conversation.ProjectRole != "discussion" || accepted.Turn.WorkItemID != "" {
		t.Fatalf("accept=%+v %v", accepted, err)
	}
	changedIn := in
	changedIn.Conversation.ProjectRole = "main"
	if _, _, err = s.Accept(t.Context(), changedIn, "first"); !errors.Is(err, ErrConflict) {
		t.Fatalf("replay role drift=%v", err)
	}
	if _, _, err = s.Accept(t.Context(), changedIn, "different-key"); !errors.Is(err, ErrConflict) {
		t.Fatalf("accept role drift=%v", err)
	}
	th, _ = s.Thread(t.Context(), c.WorkspaceID, c.ID)
	if th.Title != in.Message.Text {
		t.Fatalf("title not synchronized: %+v", th)
	}
	if _, err = s.ThreadOperation(t.Context(), api.Request{Operation: "project.thread.cleanup", WorkspaceID: c.WorkspaceID, ProjectID: p.ID, ConversationID: c.ID, IdempotencyKey: "cleanup"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("discussion cleanup=%v", err)
	}
}

func TestClosedThreadContinuesAcceptedTurnAndBlocksUserInput(t *testing.T) {
	t.Parallel()
	for _, discussion := range []bool{false, true} {
		t.Run(map[bool]string{false: "execution", true: "discussion"}[discussion], func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			var th api.Thread
			if discussion {
				c := sessionCreationConversation("discussion", p.ID)
				c.ProjectRole = "discussion"
				if _, err := s.Prepare(t.Context(), c); err != nil {
					t.Fatal(err)
				}
				th, _ = s.Thread(t.Context(), c.WorkspaceID, c.ID)
			} else {
				th = createThreadFixture(t, s, threadCreateRequest(p, parent, "execution"))
			}
			in := threadAcceptance(t, s, th, "queued")
			accepted, _, err := s.Accept(t.Context(), in, "queued")
			if err != nil {
				t.Fatal(err)
			}
			th, _ = s.Thread(t.Context(), th.WorkspaceID, th.ID)
			close := api.Request{Operation: "project.thread.archive", WorkspaceID: th.WorkspaceID, ProjectID: p.ID, ConversationID: th.ID, IdempotencyKey: "close", Value: encode(map[string]any{"archived": true, "expectedRevision": th.Revision})}
			value, err := s.ThreadOperation(t.Context(), close)
			if err != nil {
				t.Fatal(err)
			}
			if !value.(api.Thread).Archived {
				t.Fatal("not closed")
			}
			if err = s.ReadyToStart(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID); err != nil {
				t.Fatal(err)
			}
			if err = s.Start(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID); err != nil {
				t.Fatal(err)
			}
			next := threadAcceptance(t, s, th, "new-user")
			if _, _, err = s.Accept(t.Context(), next, "new-user"); !errors.Is(err, ErrConflict) {
				t.Fatalf("closed user input=%v", err)
			}
			if discussion {
				if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID, native.Event{Sequence: 1, Kind: "input_required", Text: "需要信息"}); err != nil {
					t.Fatal(err)
				}
				waiting, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
				if err != nil || waiting.Overview.ExecutionState != "waiting_input" || waiting.Overview.ReviewState != "" || waiting.Overview.LatestDelivery != nil {
					t.Fatalf("discussion wait=%+v %v", waiting, err)
				}
			}
			sequence := uint64(1)
			if discussion {
				sequence = 2
			}
			if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, accepted.Turn.ID, native.Event{Sequence: sequence, Kind: "completed", Text: "done"}); err != nil {
				t.Fatal(err)
			}
			closed, _ := s.Thread(t.Context(), th.WorkspaceID, th.ID)
			if closed.ActiveTurnCount != 0 || closed.LastTurnStatus != "succeeded" {
				t.Fatalf("closed work lost=%+v", closed)
			}
			reopen := close
			reopen.IdempotencyKey = "reopen"
			reopen.Value = encode(map[string]any{"archived": false, "expectedRevision": closed.Revision})
			if _, err = s.ThreadOperation(t.Context(), reopen); err != nil {
				t.Fatal(err)
			}
			if _, _, err = s.Accept(t.Context(), next, "new-user"); err != nil {
				t.Fatalf("reopen=%v", err)
			}
		})
	}
}

// 升级前仓库组的独立会话成为可管理的讨论，身份与旧 Prepare 输入保持不变。
func TestRepositoryMainPreservesLegacyConversationProjection(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectKindFixture(t, s, "legacy-repository", "repository")
	for _, id := range []string{"old-a", "old-b"} {
		c := sessionCreationConversation(id, p.ID)
		if _, err := s.db.Exec("INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)", c.ID, c.WorkspaceID, encode(c)); err != nil {
			t.Fatal(err)
		}
	}
	main, err := s.Prepare(t.Context(), sessionCreationConversation("main", p.ID))
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ThreadOperation(t.Context(), api.Request{Operation: "project.thread.list", WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
	if err != nil || len(result.([]api.Thread)) != 2 {
		t.Fatalf("legacy list=%+v %v", result, err)
	}
	for _, th := range result.([]api.Thread) {
		if th.Kind != "discussion" || th.ParentConversationID != main.ID || th.RootPath != "" {
			t.Fatalf("legacy projection=%+v", th)
		}
		c := sessionCreationConversation(th.ID, p.ID)
		replay, err := s.Prepare(t.Context(), c)
		if err != nil || replay.ID != c.ID || replay.ProjectRole != "" {
			t.Fatalf("legacy prepare=%+v %v", replay, err)
		}
		withMainRole := c
		withMainRole.ProjectRole = "main"
		if _, err := s.Prepare(t.Context(), withMainRole); !errors.Is(err, ErrConflict) {
			t.Fatalf("legacy non-main prepare with main role=%v, want ErrConflict", err)
		}
	}
}
