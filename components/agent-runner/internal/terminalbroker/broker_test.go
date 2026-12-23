package terminalbroker

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/coder/websocket"
)

func TestBrokerReattachesToTheSamePTYAndReplaysUnacknowledgedOutput(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	activity := runtimeactivity.New()
	broker, err := New(Config{
		Context:        t.Context(),
		ReconnectGrace: time.Minute,
		MaxReplayBytes: 64 << 10,
		Activity:       activity,
		Resolve: func(_ context.Context, request *http.Request) (Target, error) {
			if request.Header.Get("X-Forwarded-User") != "user-1" {
				return Target{}, ErrForbidden
			}
			return Target{ID: "workspace-1/task-1/terminal/user-1", UserID: "user-1", Command: Command{Path: executable, Args: []string{"-test.run=TestPTYProcessHelper", "--"}, Env: []string{"FUSION_PTY_HELPER=1"}}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.Close() })
	server := httptest.NewServer(broker.Handler())
	t.Cleanup(server.Close)

	first := dialTerminal(t, server.URL, 0)
	ready := readUntilOutput(t, first, "ready")
	if active, _, snapshotErr := activity.Snapshot(); snapshotErr != nil || !active || !broker.Active() {
		t.Fatalf("attached terminal activity = %v, broker = %v, err = %v", active, broker.Active(), snapshotErr)
	}
	if ready.Seq == 0 {
		t.Fatalf("ready frame sequence = %d", ready.Seq)
	}
	_ = first.Close(websocket.StatusNormalClosure, "reconnect")
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
waitDetached:
	for {
		active, _, _ := activity.Snapshot()
		if !broker.Active() && !active {
			break
		}
		select {
		case <-deadline.C:
			break waitDetached
		case <-ticker.C:
		}
	}
	if broker.Active() {
		t.Fatal("detached terminal remained active")
	}
	broker.mu.Lock()
	retained := len(broker.sessions)
	broker.mu.Unlock()
	if retained != 1 {
		t.Fatalf("detached PTY sessions = %d, want retained session", retained)
	}
	if active, _, snapshotErr := activity.Snapshot(); snapshotErr != nil || active {
		t.Fatalf("detached terminal activity = %v, err = %v", active, snapshotErr)
	}

	second := dialTerminal(t, server.URL, 0)
	replayed := readUntilOutput(t, second, "ready")
	if replayed.Seq != ready.Seq {
		t.Fatalf("replayed sequence = %d, want %d", replayed.Seq, ready.Seq)
	}
	writeFrame(t, second, Frame{Type: FrameInput, Data: base64.StdEncoding.EncodeToString([]byte("hello\n"))})
	echo := readUntilOutput(t, second, "echo:hello")
	writeFrame(t, second, Frame{Type: FrameAck, Seq: echo.Seq})
	writeFrame(t, second, Frame{Type: FrameResize, Cols: 132, Rows: 43})
	writeFrame(t, second, Frame{Type: FrameInput, Data: base64.StdEncoding.EncodeToString([]byte("size\n"))})
	readUntilOutput(t, second, "size:132x43")
	writeFrame(t, second, Frame{Type: FrameInput, Data: base64.StdEncoding.EncodeToString([]byte("exit\n"))})
	for {
		frame := readFrame(t, second)
		if frame.Type == FrameExit {
			if frame.Code != 0 {
				t.Fatalf("exit code = %d", frame.Code)
			}
			break
		}
	}
}

func dialTerminal(t *testing.T, rawURL string, lastSeq uint64) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(rawURL, "http") + "/ws"
	connection, response, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{HTTPHeader: http.Header{"X-Forwarded-User": []string{"user-1"}}, Subprotocols: []string{Subprotocol}})
	if err != nil {
		if response != nil {
			t.Fatalf("dial terminal: %v (HTTP %d)", err, response.StatusCode)
		}
		t.Fatal(err)
	}
	writeFrame(t, connection, Frame{Type: FrameHello, Version: ProtocolVersion, LastSeq: lastSeq, Cols: 80, Rows: 24})
	return connection
}

func writeFrame(t *testing.T, connection *websocket.Conn, frame Frame) {
	t.Helper()
	payload, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	if err = connection.Write(t.Context(), websocket.MessageText, payload); err != nil {
		t.Fatal(err)
	}
}

func readFrame(t *testing.T, connection *websocket.Conn) Frame {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, payload, err := connection.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var frame Frame
	if err = json.Unmarshal(payload, &frame); err != nil {
		t.Fatal(err)
	}
	return frame
}

func readUntilOutput(t *testing.T, connection *websocket.Conn, expected string) Frame {
	t.Helper()
	for {
		frame := readFrame(t, connection)
		if frame.Type == FrameError {
			t.Fatalf("terminal error: %s: %s", frame.ErrorCode, frame.Message)
		}
		if frame.Type != FrameOutput {
			continue
		}
		payload, err := base64.StdEncoding.DecodeString(frame.Data)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(payload), expected) {
			return frame
		}
	}
}

func TestPTYProcessHelper(t *testing.T) {
	if os.Getenv("FUSION_PTY_HELPER") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	fmt.Fprintln(os.Stdout, "ready")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			os.Exit(2)
		}
		switch strings.TrimSpace(line) {
		case "size":
			cols, rows, sizeErr := terminalSize(os.Stdin)
			if sizeErr != nil {
				os.Exit(3)
			}
			fmt.Fprintf(os.Stdout, "size:%dx%d\n", cols, rows)
		case "exit":
			os.Exit(0)
		default:
			fmt.Fprintf(os.Stdout, "echo:%s", line)
		}
	}
}
