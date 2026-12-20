package agentsession

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestConversationLockCancellationReleasesRunAdmission(t *testing.T) {
	m := newRunAdmissionManager(t, 1, nil)
	secondResolved := make(chan struct{})
	var resolutions atomic.Int32
	m.cfg.ResolveWorkingDirectory = func(context.Context, string, string) (string, error) {
		if resolutions.Add(1) == 2 {
			close(secondResolved)
		}
		return "", nil
	}
	held, release := make(chan struct{}), make(chan struct{})
	firstDone := make(chan error, 1)
	input := runAdmissionRequest("locked", "first", "one")
	publish := func(api.Event) error { return nil }
	go func() {
		firstDone <- m.RunWithAdmission(t.Context(), "user-1", 7, input, func() (api.RunRequest, error) {
			close(held)
			<-release
			return api.RunRequest{}, errors.New("holder released")
		}, publish)
	}()
	defer func() { close(release); <-firstDone }()
	<-held
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input.TurnID = "second"
	done := make(chan error, 1)
	go func() { done <- m.Run(ctx, "user-1", 7, input, publish) }()
	<-secondResolved
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled queue wait = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled Run still waits for the conversation lock")
	}
	m.mu.Lock()
	remaining := m.conversationRuns[key(input.WorkspaceID, input.ConversationID)]
	m.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("cancelled waiter retained admission: runs=%d", remaining)
	}
}

func TestNativeEventConsumerDoesNotHoldGlobalManagerLock(t *testing.T) {
	t.Parallel()
	m := newRunAdmissionManager(t, 1, nil)
	input := runAdmissionRequest("consumer", "event", "one")
	state := &nativeRunState{input: input, turn: &turn{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, TurnID: input.TurnID}}
	entered, release := make(chan struct{}), make(chan struct{})
	var deliveryErr error
	emit := m.nativeTurnEmitter(state, func(api.Event) error { close(entered); <-release; return nil }, &deliveryErr)
	done := make(chan error, 1)
	go func() { done <- emit(api.Event{Kind: "message", Text: "hello"}) }()
	defer func() { close(release); <-done }()
	<-entered
	active := make(chan struct{})
	go func() { m.Active(); close(active) }()
	select {
	case <-active:
	case <-time.After(2 * time.Second):
		t.Fatal("slow event consumer blocks global activity queries")
	}
}

func TestConcurrentNativeEventsPreserveOrderAndDeliveryErrors(t *testing.T) {
	t.Parallel()
	m := newRunAdmissionManager(t, 1, nil)
	input := runAdmissionRequest("ordered", "event", "one")
	state := &nativeRunState{input: input, turn: &turn{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, TurnID: input.TurnID}}
	const count = 16
	sequences := make(chan uint64, count)
	failure := errors.New("delivery failed")
	var deliveryErr error
	emit := m.nativeTurnEmitter(state, func(event api.Event) error {
		sequences <- event.Sequence
		if event.Sequence == 8 {
			return failure
		}
		return nil
	}, &deliveryErr)
	start, done := make(chan struct{}), make(chan error, count)
	for range count {
		go func() { <-start; done <- emit(api.Event{Kind: "message", Text: "hello"}) }()
	}
	close(start)
	failures := 0
	for range count {
		if err := <-done; err != nil {
			if !errors.Is(err, failure) {
				t.Fatal(err)
			}
			failures++
		}
	}
	for sequence := uint64(1); sequence <= count; sequence++ {
		if got := <-sequences; got != sequence {
			t.Fatalf("delivered sequence=%d, want %d", got, sequence)
		}
	}
	if failures != 1 || !errors.Is(deliveryErr, failure) || len(state.turn.Events) != count {
		t.Fatalf("delivery failure lost: failures=%d error=%v events=%d", failures, deliveryErr, len(state.turn.Events))
	}
}
