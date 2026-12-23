package agentconversation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeWriterTerminalWaitsForDurabilityAndCloseDrains(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	var committed []native.Event
	writer := newNativeEventWriter(t.Context(), func(events []native.Event) error {
		if events[len(events)-1].Kind == "completed" {
			close(entered)
			<-release
		}
		committed = append(committed, events...)
		return nil
	})
	if err := writer.emit(native.Event{Sequence: 1, Kind: "message", Text: "正文"}); err != nil {
		t.Fatal(err)
	}
	terminal := make(chan error, 1)
	go func() { terminal <- writer.emit(native.Event{Sequence: 2, Kind: "completed", Text: "正文"}) }()
	<-entered
	select {
	case err := <-terminal:
		t.Fatalf("terminal acknowledged before commit: %v", err)
	default:
	}
	closed := make(chan error, 1)
	go func() { closed <- writer.close() }()
	close(release)
	if err := <-terminal; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if len(committed) != 2 || committed[1].Kind != "completed" {
		t.Fatalf("not drained: %+v", committed)
	}
	if err := writer.emit(native.Event{Sequence: 3, Kind: "message"}); err == nil {
		t.Fatal("closed writer accepted event")
	}
}

func TestNativeWriterBackpressureCancellationAndAcceptedDrain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var committed int
	writer := newNativeEventWriter(ctx, func(events []native.Event) error {
		once.Do(func() { close(entered); <-release })
		committed += len(events)
		return nil
	})
	if err := writer.emit(native.Event{Sequence: 1, Kind: "message"}); err != nil {
		t.Fatal(err)
	}
	<-entered
	for i := range cap(writer.queue) {
		if err := writer.emit(native.Event{Sequence: uint64(i + 2), Kind: "message"}); err != nil {
			t.Fatal(err)
		}
	}
	blocked := make(chan error, 1)
	go func() { blocked <- writer.emit(native.Event{Sequence: 130, Kind: "message"}) }()
	cancel()
	select {
	case err := <-blocked:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("backpressure canceled: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled sender blocked")
	}
	close(release)
	if err := writer.close(); err != nil {
		t.Fatal(err)
	}
	if committed != 129 {
		t.Fatalf("accepted events lost: %d", committed)
	}
}
