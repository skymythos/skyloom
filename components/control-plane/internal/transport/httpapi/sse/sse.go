// Package sse provides the protocol mechanics for one-way HTTP event streams.
package sse

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidLastEventID = errors.New("invalid Last-Event-ID")
	ErrInvalidEvent       = errors.New("invalid SSE event")
)

// Event is an already-authorized business event. Domain adapters are
// responsible for selecting its ID, type, resource identity and payload.
type Event struct {
	ID   string
	Type string
	Data any
}

// ParseLastEventID returns the one numeric resume cursor supplied by a client.
// An absent or empty header starts at zero.
func ParseLastEventID(request *http.Request) (uint64, error) {
	if request == nil {
		return 0, ErrInvalidLastEventID
	}
	values := request.Header.Values("Last-Event-ID")
	if len(values) == 0 || values[0] == "" {
		return 0, nil
	}
	if len(values) != 1 || strings.TrimSpace(values[0]) != values[0] {
		return 0, ErrInvalidLastEventID
	}
	value, err := strconv.ParseUint(values[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInvalidLastEventID, err)
	}
	return value, nil
}

// Writer is the narrow SSE output interface used after a domain adapter has
// authenticated, authorized and obtained a replay-and-follow subscription.
type Writer struct {
	writer http.ResponseWriter
}

// Begin sets the SSE response headers and clears the HTTP server write deadline
// so long-running streams are not terminated by WriteTimeout. The first Event
// or Heartbeat commits the response and is flushed immediately.
func Begin(writer http.ResponseWriter) *Writer {
	if err := http.NewResponseController(writer).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		writer.Header().Set("X-SSE-Deadline-Fallback", "1")
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Connection", "keep-alive")
	writer.Header().Set("X-Accel-Buffering", "no")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	return &Writer{writer: writer}
}

// Event writes one JSON payload event and flushes it.
func (writer *Writer) Event(event Event) error {
	if writer == nil || writer.writer == nil || invalidField(event.ID) || invalidField(event.Type) || event.ID == "" || event.Type == "" {
		return ErrInvalidEvent
	}
	payload, err := json.Marshal(event.Data)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidEvent, err)
	}
	if _, err := fmt.Fprintf(writer.writer, "id: %s\nevent: %s\ndata: %s\n\n", event.ID, event.Type, payload); err != nil {
		return err
	}
	return http.NewResponseController(writer.writer).Flush()
}

// Heartbeat keeps an otherwise quiet stream active without adding a business
// event or changing the client resume cursor.
func (writer *Writer) Heartbeat() error {
	if writer == nil || writer.writer == nil {
		return ErrInvalidEvent
	}
	if _, err := fmt.Fprint(writer.writer, ": keep-alive\n\n"); err != nil {
		return err
	}
	return http.NewResponseController(writer.writer).Flush()
}

func invalidField(value string) bool {
	return strings.ContainsAny(value, "\r\n")
}
