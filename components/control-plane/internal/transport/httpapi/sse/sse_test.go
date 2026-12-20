package sse

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseLastEventID(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Last-Event-ID", "42")
	value, err := ParseLastEventID(request)
	if err != nil || value != 42 {
		t.Fatalf("value = %d, err = %v", value, err)
	}
	request.Header.Set("Last-Event-ID", "not-a-number")
	if _, err := ParseLastEventID(request); !errors.Is(err, ErrInvalidLastEventID) {
		t.Fatalf("invalid ID error = %v", err)
	}
}

func TestWriterFramesJSONEventAndFlushes(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := Begin(recorder)
	if err := writer.Event(Event{ID: "7", Type: "task.updated", Data: map[string]any{"taskId": "task-1"}}); err != nil {
		t.Fatalf("write event: %v", err)
	}
	if !recorder.Flushed {
		t.Fatal("event was not flushed")
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q", got)
	}
	want := "id: 7\nevent: task.updated\ndata: {\"taskId\":\"task-1\"}\n\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), want)
	}
}

func TestWriterRejectsControlCharactersBeforeWriting(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := Begin(recorder)
	err := writer.Event(Event{ID: "1\nmalformed", Type: "task.updated", Data: map[string]string{"ok": "true"}})
	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(recorder.Body.String(), "malformed") {
		t.Fatalf("malformed content was written: %q", recorder.Body.String())
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	called   bool
	deadline time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	d.called = true
	d.deadline = deadline
	return nil
}

func TestBeginClearsWriteDeadline(t *testing.T) {
	recorder := &deadlineRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		deadline:         time.Now().Add(time.Minute),
	}
	_ = Begin(recorder)
	if !recorder.called {
		t.Fatal("Begin did not call SetWriteDeadline")
	}
	if !recorder.deadline.IsZero() {
		t.Fatalf("write deadline = %v, want zero time", recorder.deadline)
	}
}
