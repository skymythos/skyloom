package terminalbroker

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/coder/websocket"
)

type shellRegistrySpy struct {
	*runtimeactivity.Tracker
	mu           sync.Mutex
	registered   []int
	unregistered int
}

func (s *shellRegistrySpy) RegisterInteractiveShell(pid int) func() {
	s.mu.Lock()
	s.registered = append(s.registered, pid)
	s.mu.Unlock()
	base := s.Tracker.RegisterInteractiveShell(pid)
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.unregistered++
			s.mu.Unlock()
			base()
		})
	}
}

func TestBrokerKeepDetachedAliveSurvivesDetachReplaysAndUnregistersShell(t *testing.T) {
	activity := &shellRegistrySpy{Tracker: runtimeactivity.New()}
	broker, err := New(Config{
		Context:           t.Context(),
		ReconnectGrace:    30 * time.Millisecond,
		MaxReplayBytes:    256,
		KeepDetachedAlive: true,
		Activity:          activity,
		Resolve: func(context.Context, *http.Request) (Target, error) {
			return Target{
				ID:     "keepalive-shell",
				UserID: "user-1",
				Command: Command{
					Path: "/bin/sh",
					Args: []string{"-c", `printf 'before-detach\n'; sleep 0.1; printf 'during-detach-1\n'; printf 'during-detach-2\n'; while IFS= read -r line; do if [ "$line" = "quit" ]; then exit 0; fi; printf 'echo:%s\n' "$line"; done`},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.Close() })
	server := httptest.NewServer(broker.Handler())
	t.Cleanup(server.Close)

	first := dialTerminal(t, server.URL, 0)
	ready := readUntilOutput(t, first, "before-detach")
	_ = first.Close(websocket.StatusNormalClosure, "detach")

	// Wait well beyond ReconnectGrace (30ms) while detached output is emitted.
	time.Sleep(180 * time.Millisecond)

	broker.mu.Lock()
	retained := broker.sessions["keepalive-shell"]
	broker.mu.Unlock()
	if retained == nil {
		t.Fatal("KeepDetachedAlive session was killed after ReconnectGrace")
	}
	retained.mu.Lock()
	hasCleanup := retained.cleanup != nil
	retained.mu.Unlock()
	if hasCleanup {
		t.Fatal("KeepDetachedAlive started cleanup timer on detach")
	}

	activity.mu.Lock()
	regCount, unregCount := len(activity.registered), activity.unregistered
	activity.mu.Unlock()
	if regCount != 1 || unregCount != 0 {
		t.Fatalf("shell registration = (%d, %d), want (1, 0)", regCount, unregCount)
	}

	second := dialTerminal(t, server.URL, ready.Seq)
	readUntilOutput(t, second, "during-detach-2")
	writeFrame(t, second, Frame{Type: FrameInput, Data: base64.StdEncoding.EncodeToString([]byte("quit\n"))})
	for {
		frame := readFrame(t, second)
		if frame.Type == FrameExit {
			if frame.Code != 0 {
				t.Fatalf("exit code = %d", frame.Code)
			}
			break
		}
	}
	_ = second.CloseNow()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		activity.mu.Lock()
		doneUnreg := activity.unregistered
		activity.mu.Unlock()
		if doneUnreg == 1 {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("shell was not unregistered after process exit")
		case <-ticker.C:
		}
	}
}

func TestBrokerKeepDetachedAliveStillClosesTransientOnDetach(t *testing.T) {
	activity := &shellRegistrySpy{Tracker: runtimeactivity.New()}
	broker, err := New(Config{
		Context:           t.Context(),
		ReconnectGrace:    time.Minute,
		KeepDetachedAlive: true,
		Activity:          activity,
		Resolve: func(context.Context, *http.Request) (Target, error) {
			return Target{
				ID:        "transient-shell",
				UserID:    "user-1",
				Transient: true,
				Command:   Command{Path: "/bin/sh", Args: []string{"-c", `printf 'transient-ready\n'; sleep 30`}},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.Close() })
	server := httptest.NewServer(broker.Handler())
	t.Cleanup(server.Close)

	conn := dialTerminal(t, server.URL, 0)
	readUntilOutput(t, conn, "transient-ready")
	broker.mu.Lock()
	sess := broker.sessions["transient-shell"]
	broker.mu.Unlock()
	_ = conn.Close(websocket.StatusNormalClosure, "close transient")

	select {
	case <-sess.done:
	case <-time.After(3 * time.Second):
		t.Fatal("transient terminal did not close on detach")
	}
	activity.mu.Lock()
	unreg := activity.unregistered
	activity.mu.Unlock()
	if unreg != 1 {
		t.Fatalf("transient shell unregister count = %d, want 1", unreg)
	}
}
