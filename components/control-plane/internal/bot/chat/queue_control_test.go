package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
	"time"
)

type composerQueueRepository interface {
	workspaceagent.Repository
	ControlQueue(context.Context, string, string, string, api.QueueControl, time.Time) (api.QueueState, error)
}

func TestMemoryComposerQueueControl(t *testing.T) {
	checkComposerQueueControl(t, chattest.NewMemoryRepository(), "ws", "owner")
}
func TestPostgresComposerQueueControl(t *testing.T) {
	r, _, ws, user := newPostgresFixture(t, "composer-control")
	checkComposerQueueControl(t, r, ws, user)
}

func TestApplicationInsertCancelsOnlyExecutingTurnAndKeepsQueuedPayload(t *testing.T) {
	r := chattest.NewMemoryRepository()
	s, _ := workspaceagent.New(r)
	first, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "ws", UserID: "owner", Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "ws", UserID: "owner", ConversationID: first.Conversation.ID, Text: "frozen", IdempotencyKey: "second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	p := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	detail, err := a.ControlQueue(t.Context(), p, workspaceagent.QueueControlRequest{WorkspaceID: "ws", ConversationID: first.Conversation.ID, QueueControl: api.QueueControl{Action: "insert", TurnID: second.Turn.ID, ExpectedRevision: second.Turn.Revision, ExpectedQueueRevision: 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range detail.Turns {
		if turn.ID == first.Turn.ID && turn.Status != workspaceagent.TurnCanceled {
			t.Fatal("running turn retained", turn)
		}
		if turn.ID == second.Turn.ID && (turn.Status != workspaceagent.TurnQueued || turn.Text != "frozen") {
			t.Fatal("inserted message changed", turn)
		}
	}
}
func checkComposerQueueControl(t *testing.T, r composerQueueRepository, ws, user string) {
	t.Helper()
	s, err := workspaceagent.New(r)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "second", ConversationID: first.Conversation.ID, IdempotencyKey: "second", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	control := func(action, id string, revision uint64, expected uint64) (api.QueueState, error) {
		return r.ControlQueue(t.Context(), user, ws, first.Conversation.ID, api.QueueControl{Action: action, TurnID: id, ExpectedRevision: revision, ExpectedQueueRevision: expected}, now)
	}
	if _, err = control("unknown", "", 0, 1); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal("unknown queue operation accepted", err)
	}
	if _, err = control("begin_edit", second.Turn.ID, second.Turn.Revision+1, 1); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatal("stale target edited", err)
	}
	if _, err = control("insert", "00000000-0000-4000-8000-000000000090", 1, 1); err == nil {
		t.Fatal("foreign turn inserted")
	}
	paused, err := control("pause", "", 0, 1)
	if err != nil || !paused.Paused {
		t.Fatal(paused, err)
	}
	if _, err = r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute}); !errors.Is(err, workspaceagent.ErrJobUnavailable) {
		t.Fatal("paused claim accepted:", err)
	}
	if _, err = r.ControlQueue(t.Context(), "00000000-0000-4000-8000-000000000099", ws, first.Conversation.ID, api.QueueControl{Action: "resume", ExpectedQueueRevision: paused.Revision}, now); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatal("foreign user accepted:", err)
	}
	editing, err := control("begin_edit", second.Turn.ID, second.Turn.Revision, paused.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = control("insert", first.Turn.ID, first.Turn.Revision, editing.Revision); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatal("insert crossed editor:", err)
	}
	closed, err := control("end_edit", second.Turn.ID, 0, editing.Revision)
	if err != nil {
		t.Fatal(err)
	}
	priority, err := control("insert", second.Turn.ID, second.Turn.Revision, closed.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = control("resume", "", 0, closed.Revision); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatal("stale control accepted:", err)
	}
	if _, err = control("resume", "", 0, priority.Revision); err != nil {
		t.Fatal(err)
	}
	lease, err := r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil || lease.Turn.ID != second.Turn.ID {
		t.Fatal("insert was not claimed first:", lease.Turn.ID, err)
	}
	if _, err = control("begin_edit", second.Turn.ID, lease.Turn.Revision, priority.Revision+1); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatal("claimed prompt edited:", err)
	}
}
