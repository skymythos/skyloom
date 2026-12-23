package agentconversation

import (
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

func queuedAcceptance(t *testing.T, s *Store, id string, first *api.Accept) api.Acceptance {
	t.Helper()
	q := fixture(id)
	if first != nil {
		q.CreateConversation = false
		q.Conversation = first.Conversation
		q.Turn.ConversationID = first.Conversation.ID
		q.Message.ConversationID = first.Conversation.ID
	}
	accepted, _, err := s.Accept(t.Context(), q, id)
	if err != nil {
		t.Fatal(err)
	}
	return accepted
}

func TestSQLiteQueuePauseEditInsertCASAndIsolation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	first := fixture("queue-control")
	a := queuedAcceptance(t, s, first.Conversation.ID, nil)
	b := queuedAcceptance(t, s, "second", &first)
	paused, err := s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "pause", ExpectedQueueRevision: 1})
	if err != nil || !paused.Paused {
		t.Fatal(paused, err)
	}
	if err = s.Start(t.Context(), "workspace", a.Conversation.ID, a.Turn.ID); !errors.Is(err, ErrActive) {
		t.Fatal("paused claim accepted:", err)
	}
	if _, err = s.ControlQueue(t.Context(), "foreign", a.Conversation.ID, api.QueueControl{Action: "resume", ExpectedQueueRevision: paused.Revision}); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign workspace accepted:", err)
	}
	edit, err := s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "begin_edit", TurnID: b.Turn.ID, ExpectedRevision: b.Turn.Revision, ExpectedQueueRevision: paused.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "insert", TurnID: a.Turn.ID, ExpectedRevision: a.Turn.Revision, ExpectedQueueRevision: edit.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatal("insert crossed editor:", err)
	}
	edited, err := s.EditQueued(t.Context(), "workspace", a.Conversation.ID, b.Turn.ID, "edited", b.Turn.Revision)
	if err != nil || string(edited.Model) != string(b.Turn.Model) {
		t.Fatal(edited, err)
	}
	state, err := s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "end_edit", TurnID: b.Turn.ID, ExpectedQueueRevision: edit.Revision})
	if err != nil {
		t.Fatal(err)
	}
	inserted, err := s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "insert", TurnID: b.Turn.ID, ExpectedRevision: edited.Revision, ExpectedQueueRevision: state.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "resume", ExpectedQueueRevision: state.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatal("stale control accepted:", err)
	}
	if _, err = s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "resume", ExpectedQueueRevision: inserted.Revision}); err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), "workspace", a.Conversation.ID, a.Turn.ID); !errors.Is(err, ErrActive) {
		t.Fatal("insert priority ignored:", err)
	}
	if err = s.Start(t.Context(), "workspace", a.Conversation.ID, b.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ControlQueue(t.Context(), "workspace", a.Conversation.ID, api.QueueControl{Action: "begin_edit", TurnID: b.Turn.ID, ExpectedRevision: edited.Revision, ExpectedQueueRevision: inserted.Revision + 1}); !errors.Is(err, ErrConflict) {
		t.Fatal("running prompt edited:", err)
	}
	if err = s.AppendNative(t.Context(), "workspace", a.Conversation.ID, b.Turn.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), "workspace", a.Conversation.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
}
