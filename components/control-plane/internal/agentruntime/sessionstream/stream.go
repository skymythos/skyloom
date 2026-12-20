// Package sessionstream reads the NDJSON Event stream of one native Agent
// session Turn. Both native hosts (the owner's development machine and the
// Workspace Cowork Runner) speak contracts/agentbot/v1, so the framing,
// ordering and size rules live here once.
package sessionstream

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

var (
	// ErrInvalidStream reports a malformed, out-of-order, oversized or
	// prematurely ended stream. The caller maps it to its own unavailability.
	ErrInvalidStream = errors.New("agent session event stream is invalid")
)

// Rejection reasons. They are a closed vocabulary with no stream payload in
// them, so a caller may log a StreamError verbatim.
const (
	reasonNoReader      = "no event reader"
	reasonOversize      = "stream exceeds the size limit"
	reasonAfterTerminal = "frame after the terminal event"
	reasonMalformed     = "frame is not a contract event"
	reasonOutOfOrder    = "frame sequence is out of order"
	reasonUnsupported   = "frame violates the event contract"
	reasonReadFailed    = "stream read failed"
	reasonUnterminated  = "stream ended before the terminal event"
)

const (
	maxLineBytes  = 256 << 10
	maxTotalBytes = 32 << 20
)

// StreamError explains one rejection. Sequence is the last accepted sequence
// number, so a caller can log how far the Turn got. Error() contains only the
// fixed reason vocabulary and that number: never a frame, a request body or a
// credential.
type StreamError struct {
	Reason   string
	Sequence uint64
}

func (e *StreamError) Error() string {
	return fmt.Sprintf("%s: %s (reached sequence %d)", ErrInvalidStream.Error(), e.Reason, e.Sequence)
}

func (e *StreamError) Unwrap() error { return ErrInvalidStream }

func reject(reason string, sequence uint64) error {
	return &StreamError{Reason: reason, Sequence: sequence}
}

// Read decodes events until the terminal completed/failed frame. Sequence
// numbers must start at 1 and increase by exactly one; nothing may follow the
// terminal frame; the whole stream is capped at 32 MiB. emit is called for
// every valid event and may stop the read by returning an error, which is
// returned unchanged. A context error takes precedence over a stream error so
// cancellation is reported as such. Every rejection is a *StreamError wrapping
// ErrInvalidStream, so the caller can log the reason and the sequence reached.
func Read(ctx context.Context, body io.Reader, emit func(agentbotv1.Event) error) error {
	if body == nil || emit == nil {
		return reject(reasonNoReader, 0)
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), maxLineBytes)
	var sequence uint64
	var terminal bool
	var total int
	for scanner.Scan() {
		total += len(scanner.Bytes())
		if total > maxTotalBytes {
			return reject(reasonOversize, sequence)
		}
		if terminal {
			return reject(reasonAfterTerminal, sequence)
		}
		var event agentbotv1.Event
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			return reject(reasonMalformed, sequence)
		}
		if event.Sequence != sequence+1 {
			return reject(reasonOutOfOrder, sequence)
		}
		if !ValidEvent(event) {
			return reject(reasonUnsupported, sequence)
		}
		sequence = event.Sequence
		if err := emit(event); err != nil {
			return err
		}
		terminal = event.Kind == "completed" || event.Kind == "failed"
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanner.Err() != nil {
		return reject(reasonReadFailed, sequence)
	}
	if !terminal {
		return reject(reasonUnterminated, sequence)
	}
	return nil
}

// ValidEvent checks one frame against the session contract.
func ValidEvent(event agentbotv1.Event) bool {
	switch event.Kind {
	case "session", "configuration", "usage", "message", "thought", "tool", "plan", "permission", "permission_resolved", "completed", "failed":
	default:
		return false
	}
	if event.Kind == "permission" && (event.Permission == nil || event.Permission.ID == "" || len(event.Permission.Options) == 0) {
		return false
	}
	// A usage frame is a context-occupancy snapshot, not billing and not
	// display text: it must carry a non-negative contextUsage and nothing a
	// Console replay would render.
	if event.Kind == "usage" {
		if !agentbotv1.ValidContextUsage(event.ContextUsage) {
			return false
		}
		if event.Text != "" || event.ToolID != "" || event.Title != "" || event.Status != "" || event.Permission != nil || event.Configuration != nil || event.ErrorCode != "" {
			return false
		}
	}
	if event.Kind == "configuration" {
		if event.Configuration == nil || event.Configuration.CurrentWorkMode == "" || len(event.Configuration.WorkModes) == 0 || len(event.Configuration.WorkModes) > 16 || len(event.Data) != 0 || event.NativeSessionID != "" || event.Text != "" || event.ToolID != "" || event.Title != "" || event.Status != "" || event.Permission != nil || event.ErrorCode != "" || event.InputTokens != 0 || event.OutputTokens != 0 {
			return false
		}
		seen, current := map[string]bool{}, false
		for _, option := range event.Configuration.WorkModes {
			if option.ID != "default" && option.ID != "plan" || seen[option.ID] || strings.TrimSpace(option.Name) == "" || len(option.Name) > 128 {
				return false
			}
			seen[option.ID] = true
			current = current || option.ID == event.Configuration.CurrentWorkMode
		}
		if !current {
			return false
		}
	}
	return event.InputTokens >= 0 && event.OutputTokens >= 0
}
