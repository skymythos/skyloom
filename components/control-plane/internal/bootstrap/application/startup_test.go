package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"testing"
)

type recordedLog struct {
	level   slog.Level
	message string
	attrs   []any
}

type recordingHandler struct {
	mu      sync.Mutex
	records []recordedLog
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, record slog.Record) error {
	entry := recordedLog{level: record.Level, message: record.Message}
	record.Attrs(func(attr slog.Attr) bool {
		entry.attrs = append(entry.attrs, attr.Key, attr.Value.Any())
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, entry)
	return nil
}

func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func (h *recordingHandler) snapshot() []recordedLog {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]recordedLog, len(h.records))
	copy(out, h.records)
	return out
}

func captureStartupLogs(t *testing.T) *recordingHandler {
	t.Helper()
	handler := &recordingHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return handler
}

func TestReportStartupLogsFailureWithErrorFirst(t *testing.T) {
	logs := captureStartupLogs(t)
	cause := errors.New("dial failed")

	got := reportStartup(failStartup(1, "open PostgreSQL", cause, "database", "fusion"))

	if !errors.Is(got, StartupError(1)) {
		t.Fatalf("reportStartup = %#v, want StartupError(1)", got)
	}
	want := []recordedLog{{level: slog.LevelError, message: "open PostgreSQL", attrs: []any{"error", cause, "database", "fusion"}}}
	if records := logs.snapshot(); !reflect.DeepEqual(records, want) {
		t.Fatalf("logs = %#v, want %#v", records, want)
	}
}

func TestReportStartupOmitsErrorKeyWithoutCause(t *testing.T) {
	logs := captureStartupLogs(t)

	got := reportStartup(failStartup(2, "identity does not match", nil, "provider_id", "p1"))

	if !errors.Is(got, StartupError(2)) {
		t.Fatalf("reportStartup = %#v, want StartupError(2)", got)
	}
	want := []recordedLog{{level: slog.LevelError, message: "identity does not match", attrs: []any{"provider_id", "p1"}}}
	if records := logs.snapshot(); !reflect.DeepEqual(records, want) {
		t.Fatalf("logs = %#v, want %#v", records, want)
	}
}

func TestReportStartupLogsBareMessage(t *testing.T) {
	logs := captureStartupLogs(t)

	got := reportStartup(fmt.Errorf("configure: %w", failStartup(1, "memory requires absolute FUSION_MEMORY_ROOT", nil)))

	if !errors.Is(got, StartupError(1)) {
		t.Fatalf("reportStartup = %#v, want StartupError(1)", got)
	}
	records := logs.snapshot()
	if len(records) != 1 || records[0].message != "memory requires absolute FUSION_MEMORY_ROOT" || records[0].attrs != nil {
		t.Fatalf("logs = %#v, want one bare message", records)
	}
}

func TestReportStartupKeepsStartupErrorWithoutLogging(t *testing.T) {
	logs := captureStartupLogs(t)

	if got := reportStartup(StartupError(1)); !errors.Is(got, StartupError(1)) {
		t.Fatalf("reportStartup = %#v, want StartupError(1)", got)
	}
	if got := reportStartup(nil); got != nil {
		t.Fatalf("reportStartup(nil) = %#v, want nil", got)
	}
	if records := logs.snapshot(); len(records) != 0 {
		t.Fatalf("logs = %#v, want none", records)
	}
}

func TestReportStartupTreatsOtherErrorsAsExitTwo(t *testing.T) {
	logs := captureStartupLogs(t)
	cause := errors.New("unexpected")

	if got := reportStartup(cause); !errors.Is(got, StartupError(2)) {
		t.Fatalf("reportStartup = %#v, want StartupError(2)", got)
	}
	want := []recordedLog{{level: slog.LevelError, message: "start Control Plane", attrs: []any{"error", cause}}}
	if records := logs.snapshot(); !reflect.DeepEqual(records, want) {
		t.Fatalf("logs = %#v, want %#v", records, want)
	}
}

func TestStartupFailureErrorText(t *testing.T) {
	t.Parallel()
	cause := errors.New("boom")
	withCause := failStartup(1, "open store", cause)
	if withCause.Error() != "open store: boom" || !errors.Is(withCause, cause) {
		t.Fatalf("failure with cause = %q", withCause.Error())
	}
	if bare := failStartup(2, "bad config", nil); bare.Error() != "bad config" {
		t.Fatalf("bare failure = %q", bare.Error())
	}
}

func TestReportStartupKeepsWrappedStartupError(t *testing.T) {
	logs := captureStartupLogs(t)
	wrapped := fmt.Errorf("configure sandbox: %w", StartupError(2))

	if got := reportStartup(wrapped); !errors.Is(got, wrapped) {
		t.Fatalf("reportStartup = %#v, want the wrapped error unchanged", got)
	}
	if records := logs.snapshot(); len(records) != 0 {
		t.Fatalf("logs = %#v, want none", records)
	}
}
