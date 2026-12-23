package terminalbroker

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestTransientTerminalIsolatesEnvironmentAndDoesNotReplay(t *testing.T) {
	t.Setenv("FUSION_TERMINAL_FIXTURE_SECRET", "test-ambient-value")
	target := Target{ID: "native", UserID: "user-1", Transient: true, Command: Command{
		Path: "/bin/sh", Args: []string{"-c", `test -z "$FUSION_TERMINAL_FIXTURE_SECRET" || exit 1
printf 'native-ready\n'
while IFS= read -r line; do printf 'result:%s\n' "$line"; done
`},
		Env: []string{"PATH=/usr/bin:/bin"}, IsolatedEnvironment: true,
	}}
	broker, err := New(Config{Context: t.Context(), Resolve: func(context.Context, *http.Request) (Target, error) {
		return target, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = broker.Close() }()
	server := httptest.NewServer(broker.Handler())
	defer server.Close()
	first := dialTerminal(t, server.URL, 10)
	defer func() { _ = first.CloseNow() }()
	readUntilOutput(t, first, "native-ready")

	duplicate := dialTerminal(t, server.URL, 0)
	defer func() { _ = duplicate.CloseNow() }()
	if frame := readFrame(t, duplicate); frame.Type != FrameError {
		t.Fatalf("second connection attached to active terminal: %v", frame.Type)
	}
	writeFrame(t, first, Frame{Type: FrameInput, Data: base64.StdEncoding.EncodeToString([]byte("auth-fixture\n"))})
	readUntilOutput(t, first, "result:auth-fixture")
	broker.mu.Lock()
	active := broker.sessions[target.ID]
	broker.mu.Unlock()
	active.mu.Lock()
	retained := active.replayBytes
	active.mu.Unlock()
	if retained != 0 {
		t.Fatalf("live terminal retained %d bytes for replay", retained)
	}
	_ = first.Close(websocket.StatusNormalClosure, "close native terminal")
	select {
	case <-active.done:
	case <-time.After(5 * time.Second):
		t.Fatal("native terminal kept running after the connection closed")
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
waitReleased:
	for {
		broker.mu.Lock()
		_, occupied := broker.sessions[target.ID]
		broker.mu.Unlock()
		if !occupied {
			break
		}
		select {
		case <-deadline.C:
			break waitReleased
		case <-ticker.C:
		}
	}
	fresh := dialTerminal(t, server.URL, 10)
	defer func() { _ = fresh.CloseNow() }()
	readUntilOutput(t, fresh, "native-ready")
}
