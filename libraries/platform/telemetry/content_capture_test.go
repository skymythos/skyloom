package observability

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"time"

	"go.opentelemetry.io/otel"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestContentCaptureIsOptInBoundedAndSeparateFromTrace(t *testing.T) {
	exporter := &inMemoryLogExporter{}
	lp := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exporter)))
	defer lp.Shutdown(context.Background())
	recorder, err := newOTelRecorder(otel.Tracer(instrumentationName), otel.GetMeterProvider().Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	recorder.captureContent = true
	recorder.contentLogger = lp.Logger("content")
	snapshot := SnapshotView{WorkspaceID: "workspace", TaskID: "turn", RunID: "run", WorkloadKind: "development_machine", WorkloadID: "conversation"}
	disabled := NewContentCapture(false, recorder, snapshot)
	disabled.Record(t.Context(), ContentInput{Role: "prompt", Source: "user_prompt", Body: "not emitted"})
	if len(exporter.records) != 0 {
		t.Fatal("disabled capture emitted body")
	}
	capture := NewContentCapture(true, recorder, snapshot, "test-model-secret")
	capture.Record(t.Context(), ContentInput{Role: "prompt", Source: "user_prompt", SessionID: "conversation", Body: "api_key=test-model-secret\nAuthorization: Bearer abc.def\n" + strings.Repeat("中", MaxCapturedContentBytes)})
	if len(exporter.records) != 1 {
		t.Fatalf("got %d content records", len(exporter.records))
	}
	body := exporter.records[0].Body().AsString()
	if strings.Contains(body, "test-model-secret") || strings.Contains(body, "abc.def") {
		t.Fatal("credential escaped redaction")
	}
	if len(body) > MaxCapturedContentBytes || !utf8.ValidString(body) {
		t.Fatal("invalid content bound")
	}
	if recorder.taskActive("turn") {
		t.Fatal("content created a phantom lifecycle span")
	}
	capture.Record(t.Context(), ContentInput{Role: "prompt", Source: "untrusted_source", Body: "ignored"})
	if len(exporter.records) != 1 {
		t.Fatal("unrecognized content source accepted")
	}
}

func TestContentRedactionPreservesUsefulJSONAndMasksPrivateKey(t *testing.T) {
	input := `{"apiKey":"sample-secret","path":"src/a.go","password":"secret-value"}` + "\n-----BEGIN PRIVATE KEY-----\nprivate-material\n-----END PRIVATE KEY-----"
	got := SanitizeContentEvent(EventView{Message: input}).Message
	for _, secret := range []string{"sample-secret", "secret-value", "private-material"} {
		if strings.Contains(got, secret) {
			t.Fatalf("secret %q remained", secret)
		}
	}
	if !strings.Contains(got, `"path":"src/a.go"`) {
		t.Fatal("useful context removed")
	}
}

func TestToolContentLogsCarryTheToolSpanContext(t *testing.T) {
	logExporter := &inMemoryLogExporter{}
	lp := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(logExporter)))
	defer lp.Shutdown(context.Background())
	traceExporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(traceExporter))
	defer tp.Shutdown(context.Background())
	mp := metric.NewMeterProvider()
	recorder, err := newOTelRecorder(tp.Tracer(instrumentationName), mp.Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	recorder.captureContent = true
	recorder.contentLogger = lp.Logger("content")
	snapshot := SnapshotView{WorkspaceID: "workspace", TaskID: "task"}
	at := time.Now().UTC()
	recorder.Record(t.Context(), snapshot, EventView{Seq: 1, Type: "session.tool.started", WorkNodeID: "code", Attempt: 1, ToolCallID: "tool-1", ToolName: "bash", At: at, Message: `{"command":"ls"}`, ContentRole: "tool_request", ContentSource: "tool_request", ContentSize: 16})
	recorder.Record(t.Context(), snapshot, EventView{Seq: 2, Type: "session.tool.completed", WorkNodeID: "code", Attempt: 1, ToolCallID: "tool-1", ToolName: "bash", At: at.Add(time.Second), Message: "index.ts", ContentRole: "tool_result", ContentSource: "tool_result", ContentSize: 8})

	if len(logExporter.records) != 2 {
		t.Fatalf("got %d content records", len(logExporter.records))
	}
	var toolSpanID string
	for _, span := range traceExporter.GetSpans() {
		if span.Name == "tool.call" {
			toolSpanID = span.SpanContext.SpanID().String()
		}
	}
	if toolSpanID == "" {
		t.Fatal("tool span was not exported")
	}
	for index, record := range logExporter.records {
		if got := record.SpanID().String(); got != toolSpanID {
			t.Fatalf("content record %d span id = %q, want tool span %q", index, got, toolSpanID)
		}
	}
}
