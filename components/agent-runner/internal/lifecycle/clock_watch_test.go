package lifecycle

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type netConn = net.Conn

func TestWatchWallClockJumpDetectsPositiveJumpOnly(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	step := 0
	// Sequence: init (0), normal +5s, negative -5m, positive +3m, normal +5s.
	times := []time.Time{
		base,
		base.Add(5 * time.Second),
		base.Add(5 * time.Second).Add(-5 * time.Minute),
		base.Add(5 * time.Second).Add(-5 * time.Minute).Add(3 * time.Minute),
		base.Add(10 * time.Second).Add(-5 * time.Minute).Add(3 * time.Minute),
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var jumps atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchWallClockJump(ctx, 10*time.Millisecond, 2*time.Minute, func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			idx := step
			if idx >= len(times) {
				cancel()
				return times[len(times)-1]
			}
			step++
			return times[idx]
		}, func() {
			jumps.Add(1)
		})
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not exit")
	}
	if got := jumps.Load(); got != 1 {
		t.Fatalf("jumps = %d, want 1", got)
	}
}

func TestDetectWallClockJumpMonotonicFreeze(t *testing.T) {
	t.Parallel()
	// Simulate Go time.Now() where monotonic elapsed is 5s while wall clock jumped +2m over that 5s tick.
	prevWall := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	currWall := prevWall.Add(2*time.Minute + 5*time.Second)
	prevRaw := prevWall
	currRaw := prevWall.Add(5 * time.Second)
	if !detectWallClockJump(prevRaw, prevWall, currRaw, currWall, 5*time.Second, 2*time.Minute) {
		t.Fatal("expected monotonic freeze + 2m wall jump to be detected")
	}
	// Normal 5s tick with monotonic advancing 5s should not trigger.
	if detectWallClockJump(prevRaw, prevWall, prevRaw.Add(5*time.Second), prevWall.Add(5*time.Second), 5*time.Second, 2*time.Minute) {
		t.Fatal("normal 5s tick triggered wall jump")
	}
}

func TestWallClockJumpHandlerAndPublicWatcherExit(t *testing.T) {
	t.Parallel()
	var closed atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed.Add(1)
		}
	}
	server.Start()
	defer server.Close()

	transport := &http.Transport{}
	client := &http.Client{Transport: transport}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	activity := &stubTouchActivity{}
	WallClockJumpHandler(activity, transport)()
	if activity.touches.Load() != 1 {
		t.Fatalf("touches = %d, want 1", activity.touches.Load())
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for closed.Load() == 0 {
		select {
		case <-deadline.C:
			t.Fatal("expected WallClockJumpHandler to close idle transport connections")
		case <-ticker.C:
		}
	}

	// Public WatchWallClockJump exits promptly on context cancel.
	ctx, cancel := context.WithCancel(t.Context())
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		WatchWallClockJump(ctx, 0, 0, nil)
	}()
	cancel()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("WatchWallClockJump did not stop on cancel")
	}
}
