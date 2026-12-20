package agentconversation

import (
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestQueueControlRejectsUnknownTargetsAndDatabaseFailure(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	a := fixture("queue-boundary")
	if _, _, err := s.Accept(t.Context(), a, "key"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []api.QueueControl{{Action: "unknown", ExpectedQueueRevision: 1}, {Action: "begin_edit", TurnID: a.Turn.ID, ExpectedRevision: 99, ExpectedQueueRevision: 1}, {Action: "insert", TurnID: "foreign", ExpectedRevision: 1, ExpectedQueueRevision: 1}} {
		if _, err := s.ControlQueue(t.Context(), "workspace", "queue-boundary", c); err == nil {
			t.Fatal("invalid control accepted")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ControlQueue(t.Context(), "workspace", "queue-boundary", api.QueueControl{Action: "pause", ExpectedQueueRevision: 1}); err == nil {
		t.Fatal("closed database accepted a control")
	}
}

func TestRestartCannotChangeFrozenModelOrRunAfterShutdown(t *testing.T) {
	t.Parallel()
	store, s, _, q := restartFixture(t)
	changed := q
	changed.TurnID = "foreign"
	if _, err := s.startPending(t.Context(), changed); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	changed = q
	copy := *q.Accept
	copy.Turn.Model = []byte(`{"model":"different"}`)
	changed.Accept = &copy
	if _, err := s.startPending(t.Context(), changed); !errors.Is(err, ErrConflict) {
		t.Fatal("model drift resumed", err)
	}
	changed = q
	changed.ConversationID = "foreign"
	changed.Native = nil
	if _, err := s.startPending(t.Context(), changed); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	s.Close()
	if _, err := s.startPending(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatal("shutdown restarted queue", err)
	}
	if _, err := restartAcceptance(api.Detail{}, q); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), "workspace", "restart")
	if err != nil {
		t.Fatal(err)
	}
	detail.Messages = nil
	if _, err = restartAcceptance(detail, q); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing message restarted", err)
	}
}
