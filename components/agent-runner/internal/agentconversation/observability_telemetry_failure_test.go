package agentconversation

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func failureRecorder(t *testing.T) (observability.Recorder, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	meter := sdkmetric.NewMeterProvider()
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
		if err := meter.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	recorder, err := observability.NewRecorder(provider.Tracer("failure-test"), meter.Meter("failure-test"))
	if err != nil {
		t.Fatal(err)
	}
	return recorder, exporter
}

func countNamedSpans(exporter *tracetest.InMemoryExporter, name string) int {
	count := 0
	for _, span := range exporter.GetSpans() {
		if span.Name == name {
			count++
		}
	}
	return count
}

func TestTelemetryStoreReadFailureDoesNotStartTrace(t *testing.T) {
	t.Parallel()
	recorder, exporter := failureRecorder(t)
	server, request := telemetryFixture(t, telemetryExecutor(func(context.Context, native.RunRequest, func(native.Event) error) error { return nil }), recorder)
	if err := server.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	if trace := server.startExecutionTelemetry(t.Context(), request); trace != nil || len(exporter.GetSpans()) != 0 {
		t.Fatalf("trace from unreadable Store = %#v, spans=%d", trace, len(exporter.GetSpans()))
	}
}

func TestMemberWithoutNativeSessionStartDoesNotInventTrace(t *testing.T) {
	t.Parallel()
	recorder, exporter := failureRecorder(t)
	server, _ := telemetryFixture(t, telemetryExecutor(func(context.Context, native.RunRequest, func(native.Event) error) error { return nil }), recorder)
	turnID := prepareTelemetryMember(t, server.store)
	event := native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 2, OutputTokens: 1}
	if err := server.store.AppendMemberProgress(t.Context(), "workspace", "member-telemetry", turnID, "member-one", event); err != nil {
		t.Fatal(err)
	}
	if err := server.store.reconcileMembers(t.Context(), &completedMember{}, server.observeMemberReconciled); err != nil {
		t.Fatal(err)
	}
	if len(exporter.GetSpans()) != 0 {
		t.Fatal("missing native session start produced trace")
	}
	if complete, attempted := server.memberTraces[turnID]; !attempted || complete {
		t.Fatalf("missing-start replay marker complete=%t attempted=%t", complete, attempted)
	}
}

func TestMemberCorruptMetadataExportsPartialOnlyOnce(t *testing.T) {
	t.Parallel()
	recorder, exporter := failureRecorder(t)
	server, _ := telemetryFixture(t, telemetryExecutor(func(context.Context, native.RunRequest, func(native.Event) error) error { return nil }), recorder)
	turnID := prepareTelemetryMember(t, server.store)
	for _, event := range []native.Event{
		{Sequence: 1, Kind: "session", Status: "running"},
		{Sequence: 2, Kind: "tool", ToolID: "tool", Status: "completed"},
		{Sequence: 3, Kind: "usage", UsageScope: "model_call", InputTokens: 4, OutputTokens: 2},
	} {
		if err := server.store.AppendMemberProgress(t.Context(), "workspace", "member-telemetry", turnID, "member-one", event); err != nil {
			t.Fatal(err)
		}
	}
	callback := func(ctx context.Context, workspace, conversation, turn string) {
		// 终态已提交；仅破坏回放元数据，不干扰业务最终状态。
		_, err := server.store.db.ExecContext(ctx, `UPDATE events SET document=json_set(document,'$.data.inputTokens','bad')
			WHERE turn=? AND json_extract(document,'$.type')='agent.acp'
			AND json_extract(document,'$.data.sequence')=3`, turn)
		if err != nil {
			t.Fatal(err)
		}
		server.observeMemberReconciled(ctx, workspace, conversation, turn)
	}
	if err := server.store.reconcileMembers(t.Context(), &completedMember{}, callback); err != nil {
		t.Fatal(err)
	}
	if countNamedSpans(exporter, "task.run") != 1 || countNamedSpans(exporter, "llm.call") != 0 {
		t.Fatalf("corrupt replay spans = %#v", exporter.GetSpans())
	}
	for _, span := range exporter.GetSpans() {
		if span.Name == "task.run" && spanAttributes(span.Attributes)["fusion.task.status"] != "partial" {
			t.Fatalf("corrupt replay task status = %#v", spanAttributes(span.Attributes))
		}
	}
	if complete := server.memberTraces[turnID]; complete {
		t.Fatal("incomplete member replay marked complete")
	}
	server.observeMemberReconciled(t.Context(), "workspace", "member-telemetry", turnID)
	if countNamedSpans(exporter, "task.run") != 1 {
		t.Fatal("incomplete member replay duplicated trace")
	}
}

func TestMemberTurnUsageFallsBackAfterReconcile(t *testing.T) {
	t.Parallel()
	recorder, exporter := failureRecorder(t)
	server, _ := telemetryFixture(t, telemetryExecutor(func(context.Context, native.RunRequest, func(native.Event) error) error { return nil }), recorder)
	turnID := prepareTelemetryMember(t, server.store)
	for _, event := range []native.Event{
		{Sequence: 1, Kind: "session", Status: "running"},
		{Sequence: 2, Kind: "usage", UsageScope: "turn", InputTokens: 13, OutputTokens: 4, ReasoningTokens: 2,
			ReasoningIncludedInOutput: true, CacheReadTokens: 3},
	} {
		if err := server.store.AppendMemberProgress(t.Context(), "workspace", "member-telemetry", turnID, "member-one", event); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.store.reconcileMembers(t.Context(), &completedMember{}, server.observeMemberReconciled); err != nil {
		t.Fatal(err)
	}
	if countNamedSpans(exporter, "llm.call") != 1 {
		t.Fatalf("member turn usage fallback calls=%d", countNamedSpans(exporter, "llm.call"))
	}
	for _, span := range exporter.GetSpans() {
		if span.Name != "llm.call" {
			continue
		}
		attrs := spanAttributes(span.Attributes)
		if attrs["fusion.gen_ai.call_id"] != turnID+"/2" || attrs["gen_ai.usage.input_tokens"] != "13" ||
			attrs["gen_ai.usage.output_tokens"] != "4" || attrs["fusion.gen_ai.usage.cache_read_tokens"] != "3" {
			t.Fatalf("member fallback usage = %#v", attrs)
		}
	}
}

func TestNativeClockFailureDoesNotReplayDuplicateUsage(t *testing.T) {
	t.Parallel()
	recorder, exporter := failureRecorder(t)
	var store *Store
	run := telemetryExecutor(func(ctx context.Context, request native.RunRequest, emit func(native.Event) error) error {
		usage := native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 5, OutputTokens: 2}
		if err := emit(usage); err != nil {
			return err
		}
		_, err := store.db.ExecContext(ctx, `UPDATE events SET document=json_set(document,'$.occurredAt',?)
			WHERE turn=? AND json_extract(document,'$.type')='agent.acp'`, time.Now().UTC().Format(time.RFC3339Nano), request.TurnID)
		if err != nil {
			return err
		}
		if err := emit(usage); err != nil {
			return err
		}
		return errors.New("stop after duplicate")
	})
	server, request := telemetryFixture(t, run, recorder)
	store = server.store
	_, err := store.db.ExecContext(t.Context(), `CREATE TRIGGER corrupt_usage_clock AFTER INSERT ON events
		WHEN json_extract(NEW.document,'$.type')='agent.acp' AND json_extract(NEW.document,'$.data.kind')='usage'
		BEGIN UPDATE events SET document=json_set(document,'$.occurredAt','invalid') WHERE cursor=NEW.cursor; END`)
	if err != nil {
		t.Fatal(err)
	}
	runTelemetryFixture(t, server, request)
	if countNamedSpans(exporter, "llm.call") != 0 || countNamedSpans(exporter, "task.run") != 1 {
		t.Fatalf("duplicate after failed native clock query emitted usage: %#v", exporter.GetSpans())
	}
}

type capturedTelemetry struct{ events []observability.EventView }

func (r *capturedTelemetry) Record(_ context.Context, _ observability.SnapshotView, event observability.EventView) {
	r.events = append(r.events, event)
}

func TestUsageFallbackAndInvalidSamples(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	at := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	newTrace := func() (*executionTelemetry, *capturedTelemetry) {
		recorder := &capturedTelemetry{}
		return &executionTelemetry{recorder: recorder, request: native.RunRequest{TurnID: "turn"}, snapshot: observability.SnapshotView{TaskID: "turn"}}, recorder
	}
	trace, recorder := newTrace()
	trace.usageEvent(ctx, native.Event{Sequence: 1, Kind: "usage", ContextUsage: &native.ContextUsage{UsedTokens: 10}}, at)
	trace.usageEvent(ctx, native.Event{Sequence: 2, Kind: "usage", UsageScope: "turn", InputTokens: 7, OutputTokens: 3}, at)
	trace.nativeEventAt(ctx, native.Event{Sequence: 3, Kind: "completed"}, at)
	if trace.hasModelCalls || len(recorder.events) != 1 || recorder.events[0].ModelCallID != "turn/2" || recorder.events[0].InputTokens != 7 {
		t.Fatalf("turn fallback = %+v, hasModelCalls=%t", recorder.events, trace.hasModelCalls)
	}
	trace, recorder = newTrace()
	trace.usageEvent(ctx, native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", OutputTokens: 2,
		ReasoningTokens: 3, ReasoningIncludedInOutput: true}, at)
	trace.nativeEventAt(ctx, native.Event{Sequence: 2, Kind: "completed", InputTokens: 9, OutputTokens: 4}, at)
	if trace.hasModelCalls || len(recorder.events) != 1 || recorder.events[0].ModelCallID != "turn/2" {
		t.Fatalf("invalid call fallback = %+v, hasModelCalls=%t", recorder.events, trace.hasModelCalls)
	}
	trace, recorder = newTrace()
	trace.usageEvent(ctx, native.Event{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 2}, at)
	trace.usageEvent(ctx, native.Event{Sequence: 2, Kind: "usage", UsageScope: "turn", InputTokens: 9}, at)
	trace.nativeEventAt(ctx, native.Event{Sequence: 3, Kind: "completed", InputTokens: 9}, at)
	if !trace.hasModelCalls || len(recorder.events) != 1 || recorder.events[0].ModelCallID != "turn/1" {
		t.Fatalf("model-call double count = %+v, hasModelCalls=%t", recorder.events, trace.hasModelCalls)
	}
}

func TestReportedCostRejectsNonFiniteAndNegativeValues(t *testing.T) {
	t.Parallel()
	for _, value := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if cost := reportedCost(&value); cost.Status != "unknown" || cost.HasAmount() {
			t.Fatalf("invalid reported cost %v = %+v", value, cost)
		}
	}
	if cost := reportedCost(nil); cost.Status != "unknown" || cost.HasAmount() {
		t.Fatalf("missing reported cost = %+v", cost)
	}
	zero := 0.0
	if cost := reportedCost(&zero); cost.Status != "complete" || !cost.HasAmount() || cost.TotalUSD != 0 {
		t.Fatalf("known zero cost = %+v", cost)
	}
}
