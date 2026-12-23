package safego

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestGroupBoundsConcurrencyRecoversPanicsAndJoinsErrors(t *testing.T) {
	g := NewGroup(context.Background(), 2)
	var inFlight atomic.Int32
	var maxSeen atomic.Int32
	var completed atomic.Int32

	release := make(chan struct{})
	for i := range 4 {
		g.Go("worker", func(context.Context) error {
			cur := inFlight.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			if i == 0 || i == 1 {
				<-release
			}
			inFlight.Add(-1)
			completed.Add(1)
			if i == 2 {
				panic("boom")
			}
			if i == 3 {
				return errors.New("explicit failure")
			}
			return nil
		})
	}
	close(release)
	err := g.Wait()
	if completed.Load() != 4 {
		t.Fatalf("completed=%d want 4", completed.Load())
	}
	if maxSeen.Load() > 2 {
		t.Fatalf("max concurrent=%d exceeded limit 2", maxSeen.Load())
	}
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "explicit failure") {
		t.Fatalf("unexpected joined error: %v", err)
	}
}

func TestGroupRespectsContextCancellationWhileWaitingForSlot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	g := NewGroup(ctx, 1)
	entered := make(chan struct{})
	release := make(chan struct{})

	g.Go("holder", func(context.Context) error {
		close(entered)
		<-release
		return nil
	})
	<-entered

	var ran atomic.Bool
	g.Go("queued", func(context.Context) error {
		ran.Store(true)
		return nil
	})
	cancel()
	close(release)

	err := g.Wait()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if ran.Load() {
		t.Fatal("queued task should not run after context cancellation while waiting for slot")
	}
}

func TestGoContextRecoversPanic(t *testing.T) {
	var wg sync.WaitGroup
	GoContext(&wg, context.Background(), "panic-ctx", func(context.Context) {
		panic("unhandled")
	})
	wg.Wait()
}
