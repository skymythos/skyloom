package agentconversation

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func mainInputFixture(t *testing.T, s *Store) (api.Conversation, api.Turn) {
	t.Helper()
	p := createProjectFixture(t, s, "main-input-project")
	c := fixture("main-input").Conversation
	c.ProjectID, c.RuntimeID, c.ProjectRole = p.ID, "pi", "main"
	c.EnvironmentGeneration = 7
	c, err := s.Prepare(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	q := mainInputCandidate(c, "first")
	a, fresh, err := s.AcceptMainInput(t.Context(), q, "first")
	if err != nil || !fresh || a.MainInput != nil {
		t.Fatalf("idle admission: %+v %v %v", a, fresh, err)
	}
	if err = s.Start(t.Context(), c.WorkspaceID, c.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	return c, a.Turn
}

func mainInputCandidate(c api.Conversation, id string) api.Accept {
	q := fixture(id)
	q.Conversation, q.CreateConversation = c, false
	q.Message.ConversationID, q.Turn.ConversationID = c.ID, c.ID
	return q
}

// 执行中连续提交必须只增加消息；不能把 UI 的“发送成功”实现成另一个排队执行。
func TestMainInputPersistsWithoutAnotherExecutionAndReplays(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	q := mainInputCandidate(c, "supplement")
	a, fresh, err := s.AcceptMainInput(t.Context(), q, "supplement")
	if err != nil || fresh || a.MainInput == nil || a.Turn.ID != root.ID {
		t.Fatalf("live admission: %+v %v %v", a, fresh, err)
	}
	if a.MainInput.State != api.MainInputReceived || a.Message.DeliveredAt != nil {
		t.Fatalf("persisted is not consumed: %+v", a)
	}
	replay, fresh, err := s.AcceptMainInput(t.Context(), q, "supplement")
	if err != nil || fresh || replay.Message.ID != a.Message.ID {
		t.Fatalf("replay: %+v %v %v", replay, fresh, err)
	}
	q.Message.Text = "changed content"
	if _, _, err = s.AcceptMainInput(t.Context(), q, "supplement"); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay: %v", err)
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(d.Turns) != 1 || len(d.Messages) != 2 {
		t.Fatalf("duplicate execution/message: %+v %v", d, err)
	}
}

func TestMainInputConsumedProofWinsOverLateCancellation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "supplement"), "supplement")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.updateMainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID, api.MainInputUnknown, ""); err != nil {
		t.Fatal(err)
	}
	if err = s.updateMainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID, api.MainInputCancelled, ""); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, native.Event{Sequence: 1, Kind: "input", InputID: a.MainInput.ID, InputState: api.MainInputDelivered}); err != nil {
		t.Fatal(err)
	}
	if err = s.updateMainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID, api.MainInputCancelled, ""); err != nil {
		t.Fatal(err)
	}
	r, m, _, err := s.mainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID)
	if err != nil || r.State != api.MainInputDelivered || m.DeliveredAt == nil {
		t.Fatalf("consumption proof lost: %+v %+v %v", r, m, err)
	}
	if err = s.AppendNative(t.Context(), c.WorkspaceID, c.ID, root.ID, native.Event{Sequence: 2, Kind: "completed", Text: "response including supplement"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || d.Messages[len(d.Messages)-1].Role != "assistant" {
		t.Fatalf("reply must follow supplement: %+v %v", d.Messages, err)
	}
}

func TestMainInputConcurrentMessagesNeverCreateParallelTurns(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("input-%d", i)
			a, fresh, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, id), id)
			if err == nil && (fresh || a.MainInput == nil) {
				err = fmt.Errorf("extra execution for %s", id)
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(d.Turns) != 1 || len(d.Messages) != 9 {
		t.Fatalf("parallel admission: turns=%d messages=%d %v", len(d.Turns), len(d.Messages), err)
	}
}

func TestMainInputRejectsScopeRuntimeAndChangedConfiguration(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"discussion", "foreign-project", "runtime", "thinking", "skills"} {
		t.Run(mode, func(t *testing.T) {
			s := openTest(t)
			c, _ := mainInputFixture(t, s)
			q := mainInputCandidate(c, "changed")
			switch mode {
			case "discussion":
				q.Conversation.ProjectRole = "discussion"
			case "foreign-project":
				q.Conversation.ProjectID = "another-project"
			case "runtime":
				q.Conversation.RuntimeID = "codex"
			case "thinking":
				q.Turn.Thinking = &native.ThinkingSelection{ConfigID: "thinking_level", Value: "high"}
			case "skills":
				q.Message.SkillReferences = []byte(`[{"id":"new-skill"}]`)
			}
			if _, _, err := s.AcceptMainInput(t.Context(), q, "changed"); err == nil {
				t.Fatal("invalid main input was accepted")
			}
			d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
			if err != nil || len(d.Messages) != 1 || len(d.Turns) != 1 {
				t.Fatalf("rejected input side effects: %+v %v", d, err)
			}
		})
	}
}

func TestMainInputRecoveryPreservesUnknownWithoutReplay(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	for _, id := range []string{"never-attempted", "unknown-delivery"} {
		if _, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, id), id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.updateMainInput(t.Context(), c.WorkspaceID, c.ID, "unknown-delivery-message", api.MainInputUnknown, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverMainInputs(t.Context()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"never-attempted-message": api.MainInputFailed, "unknown-delivery-message": api.MainInputUnknown} {
		r, _, _, err := s.mainInput(t.Context(), c.WorkspaceID, c.ID, id)
		if err != nil || r.State != want {
			t.Fatalf("recovery %s: %+v %v", id, r, err)
		}
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(d.Turns) != 1 {
		t.Fatalf("replayed execution: %+v %v", d, err)
	}
}
