package agentsession

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestExternalJournalDoesNotRetainOrLimitLiveEvents(t *testing.T) {
	t.Parallel()
	m := newRunAdmissionManager(t, 1, nil)
	input := runAdmissionRequest("external", "burst", "one")
	current := &turn{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, TurnID: input.TurnID, ExternalEvents: true}
	state := &nativeRunState{input: input, turn: current}
	var last uint64
	var deliveryErr error
	emit := m.nativeTurnEmitter(state, func(event api.Event) error {
		if event.Sequence != last+1 {
			t.Fatalf("sequence=%d after %d", event.Sequence, last)
		}
		last = event.Sequence
		return nil
	}, &deliveryErr)
	for range maxEventsPerTurn + 1024 {
		if err := emit(api.Event{Kind: "message", Text: "burst"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := emit(api.Event{Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	if last != maxEventsPerTurn+1025 || len(current.Events) != 0 || deliveryErr != nil {
		t.Fatalf("last=%d retained=%d error=%v", last, len(current.Events), deliveryErr)
	}
	if _, err := os.Stat(m.turnEventPath(current)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("duplicate event log exists: %v", err)
	}
}

func TestExternalJournalReplayReadsCommittedHistoryAndPropagatesFailure(t *testing.T) {
	t.Parallel()
	m := newRunAdmissionManager(t, 1, nil)
	input := runAdmissionRequest("external", "replay", "one")
	current := &turn{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, TurnID: input.TurnID, ExternalEvents: true, Status: "completed"}
	m.state.Turns[turnKey(input.WorkspaceID, input.ConversationID, input.TurnID)] = current
	fault := errors.New("history unavailable")
	m.cfg.NativeEventHistory = func(context.Context, string, string, string) ([]api.Event, error) {
		return nil, fault
	}
	m.restoreTurn(current)
	if current.Status != "completed" {
		t.Fatalf("transient failure pruned history: %s", current.Status)
	}
	publish := func(api.Event) error { t.Fatal("published uncommitted history"); return nil }
	if found, err := m.replayExistingTurn(t.Context(), input, publish); !found || err == nil {
		t.Fatalf("found=%t err=%v", found, err)
	}
	m.cfg.NativeEventHistory = func(context.Context, string, string, string) ([]api.Event, error) {
		return []api.Event{{Sequence: 1, Kind: "message", Text: "正文"}, {Sequence: 2, Kind: "completed", Text: "正文"}}, nil
	}
	var received []api.Event
	if found, err := m.replayExistingTurn(t.Context(), input, func(event api.Event) error { received = append(received, event); return nil }); !found || err != nil {
		t.Fatalf("found=%t err=%v", found, err)
	}
	if len(received) != 2 || received[1].Kind != "completed" || len(current.Events) != 0 {
		t.Fatalf("history=%+v retained=%d", received, len(current.Events))
	}
}

func TestExternalJournalConcurrentEmitKeepsOneSequence(t *testing.T) {
	t.Parallel()
	m := newRunAdmissionManager(t, 1, nil)
	current := &turn{ExternalEvents: true}
	var last uint64
	var deliveryErr error
	emit := m.nativeTurnEmitter(&nativeRunState{turn: current}, func(event api.Event) error {
		if event.Sequence != last+1 {
			t.Errorf("sequence=%d after %d", event.Sequence, last)
		}
		last = event.Sequence
		return nil
	}, &deliveryErr)
	var workers sync.WaitGroup
	for range 6 {
		workers.Go(func() {
			for range 1000 {
				if err := emit(api.Event{Kind: "message", Text: "并发通知"}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	workers.Wait()
	if err := emit(api.Event{Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	if last != 6001 || len(current.Events) != 0 || deliveryErr != nil {
		t.Fatalf("last=%d retained=%d err=%v", last, len(current.Events), deliveryErr)
	}
}

func TestExternalJournalRejectsMissingOrDiscontinuousHistory(t *testing.T) {
	t.Parallel()
	m := newRunAdmissionManager(t, 1, nil)
	current := &turn{ExternalEvents: true}
	if err := m.loadExternalTurnEvents(t.Context(), current); err == nil {
		t.Fatal("missing history reader accepted")
	}
	m.cfg.NativeEventHistory = func(context.Context, string, string, string) ([]api.Event, error) {
		return []api.Event{{Sequence: 2, Kind: "completed"}}, nil
	}
	if err := m.loadExternalTurnEvents(t.Context(), current); err == nil || len(current.Events) != 0 {
		t.Fatalf("sequence gap accepted: %+v %v", current.Events, err)
	}
	current.Status = "running"
	m.restoreTurn(current)
	if current.Status != "ambiguous" || len(current.Events) != 0 {
		t.Fatalf("restart fabricated a terminal native frame: %+v", current)
	}
}
