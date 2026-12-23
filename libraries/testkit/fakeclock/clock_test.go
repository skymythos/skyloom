package fakeclock

import (
	"testing"
	"time"
)

func TestFakeClockTimersAndTickers(t *testing.T) {
	start := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	clk := New(start)

	timer := clk.NewTimer(5 * time.Second)
	ticker := clk.NewTicker(2 * time.Second)
	defer ticker.Stop()

	clk.Advance(3 * time.Second)
	select {
	case ts := <-ticker.C():
		if !ts.Equal(start.Add(2 * time.Second)) {
			t.Fatalf("first tick=%v want %v", ts, start.Add(2*time.Second))
		}
	default:
		t.Fatal("expected ticker fire at 2s")
	}
	select {
	case ts := <-timer.C():
		t.Fatalf("timer fired too early at %v", ts)
	default:
	}

	clk.Advance(2 * time.Second)
	select {
	case ts := <-timer.C():
		if !ts.Equal(start.Add(5 * time.Second)) {
			t.Fatalf("timer fire=%v want %v", ts, start.Add(5*time.Second))
		}
	default:
		t.Fatal("expected timer fire at 5s")
	}
}

func TestFakeClockStopAndBlockUntil(t *testing.T) {
	clk := New(time.Time{})
	done := make(chan struct{})
	go func() {
		<-clk.After(10 * time.Millisecond)
		close(done)
	}()
	if !clk.BlockUntil(1, time.Second) {
		t.Fatal("expected waiter registration")
	}
	clk.Advance(10 * time.Millisecond)
	<-done

	tm := clk.NewTimer(time.Second)
	if !tm.Stop() {
		t.Fatal("expected active timer Stop to return true")
	}
	if tm.Stop() {
		t.Fatal("expected repeated Stop to return false")
	}
}
