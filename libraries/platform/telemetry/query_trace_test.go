package observability

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestQueryTraceCounterAndSlowLogSanitization(t *testing.T) {
	t.Parallel()

	ctx, counter := WithQueryCounter(t.Context())
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	RecordQueryExecution(ctx, "SELECT 1", 10*time.Millisecond, nil, 100*time.Millisecond, logger)
	if got := QueryCountFromContext(ctx); got != 1 || counter.Load() != 1 {
		t.Fatalf("count = %d, want 1", got)
	}
	if buf.Len() != 0 {
		t.Fatalf("fast query unexpectedly logged: %s", buf.String())
	}

	longSQL := "SELECT   id, name  FROM  users WHERE email = $1 AND " + strings.Repeat("x", 300)
	RecordQueryExecution(ctx, longSQL, 250*time.Millisecond, errors.New("timeout"), 100*time.Millisecond, logger)
	if got := QueryCountFromContext(ctx); got != 2 {
		t.Fatalf("count = %d, want 2", got)
	}
	out := buf.String()
	if !strings.Contains(out, "postgres slow query") || !strings.Contains(out, "duration_ms=250") || !strings.Contains(out, "has_error=true") {
		t.Fatalf("unexpected slow query log: %s", out)
	}
	if !strings.Contains(out, "...") {
		t.Fatalf("expected truncated sql summary, got: %s", out)
	}
}

func TestResolveSlowQueryThreshold(t *testing.T) {
	t.Parallel()

	if got := ResolveSlowQueryThreshold(nil); got != DefaultSlowQueryThreshold {
		t.Fatalf("nil lookup = %v", got)
	}
	if got := ResolveSlowQueryThreshold(func(string) (string, bool) { return "0", true }); got != 0 {
		t.Fatalf("0ms lookup = %v", got)
	}
	if got := ResolveSlowQueryThreshold(func(string) (string, bool) { return "350", true }); got != 350*time.Millisecond {
		t.Fatalf("350ms lookup = %v", got)
	}
}
