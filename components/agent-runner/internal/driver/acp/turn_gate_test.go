package acpdriver

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

type orderedWriter struct {
	mu    sync.Mutex
	lines []string
}

func (w *orderedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lines = append(w.lines, string(bytes.TrimSpace(data)))
	return len(data), nil
}

func (w *orderedWriter) snapshot() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.lines...)
}

func TestTurnGateSendsEarlyStopAfterPromptRequest(t *testing.T) {
	stdin := &orderedWriter{}
	gate := &turnGate{}
	writer := gate.writer(stdin)
	gate.setCancel(func() { _, _ = writer.Write([]byte(`{"jsonrpc":"2.0","method":"session/cancel"}` + "\n")) })

	gate.begin()
	if gate.requestStop() {
		t.Fatal("Stop before the prompt request must wait for the prompt")
	}
	if _, err := writer.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"session/new"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(`{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for len(stdin.snapshot()) < 3 {
		select {
		case <-deadline.C:
			t.Fatalf("pending Stop was not sent after the prompt: %q", stdin.snapshot())
		case <-ticker.C:
		}
	}
	lines := stdin.snapshot()
	if !bytes.Contains([]byte(lines[1]), []byte("session/prompt")) || !bytes.Contains([]byte(lines[2]), []byte("session/cancel")) {
		t.Fatalf("agent stdin order = %q, want prompt before cancel", lines)
	}
	if !gate.requestStop() {
		t.Fatal("Stop after the prompt request must cancel at once")
	}
	gate.end()
	if !gate.requestStop() {
		t.Fatal("Stop between turns must not be kept for the next turn")
	}
}

func TestTurnGateIgnoresPromptTextInOtherMessages(t *testing.T) {
	gate := &turnGate{}
	cancelled := make(chan struct{}, 1)
	gate.setCancel(func() { cancelled <- struct{}{} })
	gate.begin()
	gate.requestStop()
	writer := gate.writer(&orderedWriter{})
	if _, err := writer.Write([]byte(`{"jsonrpc":"2.0","id":3,"result":{"text":"\"session/prompt\""}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
		t.Fatal("a response that quotes session/prompt released the pending Stop")
	case <-time.After(50 * time.Millisecond):
	}
}
