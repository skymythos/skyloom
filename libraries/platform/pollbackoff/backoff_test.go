package pollbackoff_test

import (
	"context"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

func TestBackoffExponentialGrowthAndWakeReset(t *testing.T) {
	t.Parallel()

	b := pollbackoff.NewIdle(time.Second)
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second}
	for i, expected := range want {
		if got := b.NextIdle(); got != expected {
			t.Fatalf("step %d: got %v, want %v", i, got, expected)
		}
	}

	wake := make(chan struct{}, 1)
	pollbackoff.Notify(wake)
	woken, done := b.Wait(t.Context(), wake)
	if !woken || done {
		t.Fatalf("expected woken=true done=false, got (%v, %v)", woken, done)
	}
	if b.Current() != time.Second {
		t.Fatalf("expected reset to 1s after wakeup, got %v", b.Current())
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, stopped := b.Wait(ctx, nil); !stopped {
		t.Fatal("expected canceled context to return done=true")
	}
}

func TestSubSecondProductionIntervalScalesToFiveSeconds(t *testing.T) {
	t.Parallel()

	b := pollbackoff.NewIdle(500 * time.Millisecond)
	want := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second}
	for i, expected := range want {
		if got := b.NextIdle(); got != expected {
			t.Fatalf("step %d: got %v, want %v", i, got, expected)
		}
	}
}
