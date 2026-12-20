package observability

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func contextSnapshotEvents() []EventView {
	base := time.Date(2026, 9, 29, 8, 0, 0, 0, time.UTC)
	event := func(seq uint64, kind string, snapshot *ContextSnapshot) EventView {
		return EventView{Seq: seq, Type: kind, WorkNodeID: "code", Attempt: 1, SessionID: "ses-1", Context: snapshot, At: base.Add(time.Duration(seq) * time.Second)}
	}
	return []EventView{
		event(1, "stage.attempt.started", nil),
		event(2, "session.started", nil),
		event(3, "session.turn.started", nil),
		event(4, "session.usage", &ContextSnapshot{UsedTokens: 400, CapacityTokens: 1000, Breakdown: []ContextSegment{{"system_prompt", 100}, {"tool_results", 300}}}),
		event(5, "session.context.updated", &ContextSnapshot{UsedTokens: 500, CapacityTokens: 1000, Breakdown: []ContextSegment{{"messages", 500}}}),
		event(6, "session.context.updated", &ContextSnapshot{UsedTokens: 600, CapacityTokens: 1000}),
		event(7, "session.turn.completed", nil),
		event(8, "session.completed", nil),
		event(9, "stage.attempt.completed", nil),
	}
}

func assertContextAttributes(t *testing.T, name string, got map[string]string, used, capacity, breakdown string) {
	t.Helper()
	if got[contextUsedAttribute] != used || got[contextCapacityAttribute] != capacity || got[contextBreakdownAttribute] != breakdown {
		t.Fatalf("%s 上下文属性 = %v，期望 used=%s capacity=%s breakdown=%q", name, got, used, capacity, breakdown)
	}
}

func TestOTelRecorderExportsContextSnapshots(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	recorder, err := newOTelRecorder(provider.Tracer(instrumentationName), otel.GetMeterProvider().Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := SnapshotView{TaskID: "task-a", WorkspaceID: "workspace-1", WorkNodes: []StageView{{ID: "code", Attempt: 1}}}
	for _, event := range contextSnapshotEvents() {
		recorder.Record(t.Context(), snapshot, event)
	}
	found := map[string]bool{}
	for _, span := range exporter.GetSpans() {
		attributes := map[string]string{}
		for _, attr := range span.Attributes {
			attributes[string(attr.Key)] = attr.Value.AsString()
		}
		switch span.Name {
		case "llm.call":
			assertContextAttributes(t, span.Name, attributes, "400", "1000", "system_prompt:100,tool_results:300")
		case "agent.turn":
			assertContextAttributes(t, span.Name, attributes, "600", "1000", "")
		default:
			continue
		}
		found[span.Name] = true
	}
	if !found["llm.call"] || !found["agent.turn"] {
		t.Fatalf("缺少上下文 Span：%v", found)
	}
}
