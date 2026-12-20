package acpdriver

import (
	"bytes"
	"encoding/json"
	"io"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// turnGate orders Stop after the prompt that it interrupts. An ACP agent
// ignores a session/cancel that arrives before session/prompt, so a Stop that
// races the start of a turn waits until the prompt request is written.
type turnGate struct {
	mu       sync.Mutex
	starting bool
	pending  bool
	cancel   func()
}

// writer returns an agent stdin writer that tells the gate when a prompt
// request is written. The ACP connection writes each message in one call.
func (gate *turnGate) writer(stdin io.Writer) io.Writer {
	return gatedWriter{writer: stdin, gate: gate}
}

func (gate *turnGate) setCancel(cancel func()) {
	gate.mu.Lock()
	gate.cancel = cancel
	gate.mu.Unlock()
}

// begin marks a prompt as started but not yet written.
func (gate *turnGate) begin() {
	gate.mu.Lock()
	gate.starting, gate.pending = true, false
	gate.mu.Unlock()
}

// end clears the state of the finished prompt.
func (gate *turnGate) end() {
	gate.mu.Lock()
	gate.starting, gate.pending = false, false
	gate.mu.Unlock()
}

// requestStop reports whether the caller must send the cancel now. While a
// prompt is not yet written, the gate keeps the Stop and sends the cancel
// after the prompt.
func (gate *turnGate) requestStop() bool {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if gate.starting {
		gate.pending = true
		return false
	}
	return true
}

func (gate *turnGate) promptWritten() {
	gate.mu.Lock()
	pending, cancel := gate.pending, gate.cancel
	gate.starting, gate.pending = false, false
	gate.mu.Unlock()
	if pending && cancel != nil {
		// The connection holds its write lock during this call. The cancel
		// waits for that lock, so the agent receives it after the prompt.
		go safego.Run("acpdriver.turn_gate_cancel", cancel)
	}
}

type gatedWriter struct {
	writer io.Writer
	gate   *turnGate
}

func (w gatedWriter) Write(data []byte) (int, error) {
	written, err := w.writer.Write(data)
	if err == nil && isPromptRequest(data) {
		w.gate.promptWritten()
	}
	return written, err
}

func isPromptRequest(data []byte) bool {
	if !bytes.Contains(data, []byte(`"session/prompt"`)) {
		return false
	}
	var message struct {
		Method string `json:"method"`
	}
	return json.Unmarshal(data, &message) == nil && message.Method == "session/prompt"
}
