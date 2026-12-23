package observability

import (
	"context"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type inMemoryLogExporter struct{ records []sdklog.Record }

func TestCostSpanAttributesKeepPartialAndUnknown(t *testing.T) {
	for _, test := range []struct {
		name, status, reason string
		cost                 llmcost.Breakdown
		hasAmount            bool
	}{
		{"partial", llmcost.StatusPartial, "missing_prices", llmcost.Breakdown{Status: llmcost.StatusPartial, Reason: "missing_prices", MissingPrices: []string{"cacheRead", "cacheWrite"}, Source: "catalog_inferred", Currency: "USD", TotalUSD: .25}, true},
		{"unknown", llmcost.StatusUnknown, "invalid_usage", llmcost.Breakdown{Status: llmcost.StatusUnknown, Reason: "invalid_usage", Source: "unknown"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := map[string]attribute.Value{}
			for _, attr := range costSpanAttributes(test.cost) {
				got[string(attr.Key)] = attr.Value
			}
			if got["fusion.gen_ai.cost.status"].AsString() != test.status || got["fusion.gen_ai.cost.reason"].AsString() != test.reason {
				t.Fatalf("cost status attrs = %+v", got)
			}
			_, amountPresent := got["fusion.gen_ai.cost.total_usd"]
			if amountPresent != test.hasAmount {
				t.Fatalf("amount present = %v, attrs = %+v", amountPresent, got)
			}
			if test.name == "partial" && got["fusion.gen_ai.cost.missing_prices"].AsString() != "cacheRead,cacheWrite" {
				t.Fatalf("missing prices = %+v", got)
			}
		})
	}
}

func (exporter *inMemoryLogExporter) Export(_ context.Context, records []sdklog.Record) error {
	for index := range records {
		exporter.records = append(exporter.records, records[index].Clone())
	}
	return nil
}

func (*inMemoryLogExporter) Shutdown(context.Context) error   { return nil }
func (*inMemoryLogExporter) ForceFlush(context.Context) error { return nil }

func TestRecordTokensExcludesReasoningSubsetFromMetricTotal(t *testing.T) {
	reader := metric.NewManualReader()
	provider := metric.NewMeterProvider(metric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	recorder, err := newOTelRecorder(otel.Tracer(instrumentationName), provider.Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	recorder.recordTokens(t.Context(), []attribute.KeyValue{attribute.String("fusion.task.id", "task-1")}, EventView{
		InputTokens: 10, OutputTokens: 4, ReasoningTokens: 2, CacheRead: 3, CacheWrite: 1, UnclassifiedTokens: 5,
	})
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	kinds := map[string]int64{}
	for _, scope := range data.ScopeMetrics {
		for _, exported := range scope.Metrics {
			if exported.Name != "fusion.agent.tokens" {
				continue
			}
			sum, ok := exported.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("token metric type = %T", exported.Data)
			}
			for _, point := range sum.DataPoints {
				kind, _ := point.Attributes.Value(attribute.Key("gen_ai.token.type"))
				kinds[kind.AsString()] += point.Value
				total += point.Value
			}
		}
	}
	if total != 23 {
		t.Fatalf("metric token total = %d, want 23 without reasoning subset", total)
	}
	if _, exists := kinds["reasoning"]; exists {
		t.Fatalf("reasoning must remain span-only, metric kinds = %v", kinds)
	}
}

func TestOTelRecorderExportsCanonicalTaskHierarchyAndSanitizedFailure(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	recorder, err := NewRecorder(provider.Tracer(instrumentationName), otel.GetMeterProvider().Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)
	snapshot := SnapshotView{TaskID: "task-1", WorkspaceID: "workspace-1", Status: "running", FlowID: "feature-delivery", FlowVersion: "1.4.2", RunID: "run-1", WorkloadKind: "workflow", WorkloadID: "feature-delivery", WorkNodes: []StageView{{ID: "code", Title: "编码", Attempt: 1}}}
	events := []EventView{
		{Seq: 1, Type: "task.snapshot", At: base},
		{Seq: 2, Type: "stage.attempt.started", WorkNodeID: "code", Attempt: 1, At: base.Add(time.Second)},
		{Seq: 3, Type: "session.started", WorkNodeID: "code", Attempt: 1, SessionID: "session-1", At: base.Add(2 * time.Second)},
		{Seq: 4, Type: "session.turn.started", WorkNodeID: "code", Attempt: 1, SessionID: "session-1", At: base.Add(3 * time.Second)},
		{Seq: 5, Type: "session.usage", WorkNodeID: "code", Attempt: 1, SessionID: "session-1", InputTokens: 10, OutputTokens: 4, ReasoningTokens: 2, ProviderID: "openai", ModelID: "gpt-5", Cost: llmcost.Estimate(llmcost.Usage{Input: 10, Output: 4, Reasoning: 2}, llmcost.Freeze("gateway@1/coding", llmcost.Prices{Input: 10, Output: 20, Reasoning: 20})), At: base.Add(4 * time.Second)},
		{Seq: 7, Type: "session.tool.failed", WorkNodeID: "code", Attempt: 1, SessionID: "session-1", ToolCallID: "tool-1", ToolName: "shell", Summary: "secret command output: permission denied", At: base.Add(6 * time.Second)},
		{Seq: 8, Type: "session.turn.failed", WorkNodeID: "code", Attempt: 1, SessionID: "session-1", Summary: "secret command output", At: base.Add(7 * time.Second)},
		{Seq: 9, Type: "session.failed", WorkNodeID: "code", Attempt: 1, SessionID: "session-1", Summary: "secret command output", At: base.Add(8 * time.Second)},
		{Seq: 10, Type: "stage.attempt.failed", WorkNodeID: "code", Attempt: 1, Summary: "secret command output", At: base.Add(9 * time.Second)},
	}
	for _, event := range events {
		recorder.Record(t.Context(), snapshot, event)
	}
	snapshot.Status = "failed"
	recorder.Record(t.Context(), snapshot, EventView{Seq: 11, Type: "task.failed", Summary: "secret command output", At: base.Add(10 * time.Second)})
	// Terminal snapshots may be projected more than once. They must not create a
	// second zero-duration root after the active task span has already closed.
	recorder.Record(t.Context(), snapshot, EventView{Seq: 12, Type: "task.failed", Summary: "duplicate terminal snapshot", At: base.Add(11 * time.Second)})

	spans := exporter.GetSpans()
	wantNames := map[string]bool{"task.run": false, "stage.attempt": false, "agent.session": false, "agent.turn": false, "tool.call": false, "llm.call": false}
	costAttributesFound := false
	rootCorrelationFound := false
	taskRoots := 0
	spanIDs := map[string]string{}
	parentIDs := map[string]string{}
	for _, span := range spans {
		spanIDs[span.Name] = span.SpanContext.SpanID().String()
		parentIDs[span.Name] = span.Parent.SpanID().String()
		if span.Name == "task.run" {
			taskRoots++
			attributes := map[string]string{}
			for _, attr := range span.Attributes {
				attributes[string(attr.Key)] = attr.Value.AsString()
			}
			rootCorrelationFound = attributes["fusion.observability.run.id"] == "run-1" && attributes["fusion.workload.kind"] == "workflow" && attributes["fusion.workload.id"] == "feature-delivery"
		}
		if _, exists := wantNames[span.Name]; exists {
			wantNames[span.Name] = true
		}
		for _, attr := range span.Attributes {
			if attr.Value.AsString() == "secret command output" || attr.Value.AsString() == "secret command output: permission denied" {
				t.Fatalf("sensitive failure leaked into span %s: %v", span.Name, attr)
			}
		}
		if span.Status.Description == "secret command output" || span.Status.Description == "secret command output: permission denied" {
			t.Fatalf("sensitive failure leaked into status: %q", span.Status.Description)
		}
		if span.Name == "llm.call" {
			attributes := map[string]string{}
			for _, attr := range span.Attributes {
				attributes[string(attr.Key)] = attr.Value.AsString()
			}
			if attributes["fusion.timing.status"] != "unknown" {
				t.Fatalf("missing model start must remain unknown: %v", attributes)
			}
			costAttributesFound = attributes["gen_ai.request.model"] == "gpt-5" && attributes["fusion.gen_ai.cost.release_id"] == "gateway@1/coding" && attributes["fusion.gen_ai.cost.source"] == "catalog_inferred"
		}
	}
	for name, found := range wantNames {
		if !found {
			t.Errorf("missing exported span %s", name)
		}
	}
	if !costAttributesFound {
		t.Fatal("LLM cost and price snapshot attributes were not exported")
	}
	if taskRoots != 1 {
		t.Fatalf("task.run span count = %d, want 1", taskRoots)
	}
	if !rootCorrelationFound {
		t.Fatal("task.run span is missing Run/workload correlation attributes")
	}
	if parentIDs["llm.call"] != spanIDs["agent.turn"] || parentIDs["tool.call"] != spanIDs["agent.turn"] {
		t.Fatalf("model/tool spans must belong to the active turn: ids=%v parents=%v", spanIDs, parentIDs)
	}
}

func TestOTelRecorderExportsGovernedContentAsDedicatedLog(t *testing.T) {
	exporter := &inMemoryLogExporter{}
	loggerProvider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exporter)))
	t.Cleanup(func() { _ = loggerProvider.Shutdown(context.Background()) })
	recorder, err := newOTelRecorder(otel.Tracer(instrumentationName), otel.GetMeterProvider().Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	recorder.captureContent = true
	recorder.contentLogger = loggerProvider.Logger(instrumentationName + "/content")
	recorder.workloadKind, recorder.workloadID, recorder.runID = "workflow", "flow-1", "run-1"
	at := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	recorder.Record(t.Context(), SnapshotView{TaskID: "task-1", WorkspaceID: "workspace-1", Status: "running", FlowID: "flow-1"}, EventView{
		Seq: 7, ContentSequence: 702, Type: "observation.content", ContentRole: "prompt", ContentSource: "user_prompt", WorkNodeID: "code", SessionID: "session-1", Attempt: 1,
		Message: "private prompt body", MessageID: "message-1", ContentType: "text", ContentSize: 19, ContentSHA256: "digest-1", At: at,
	})
	if len(exporter.records) != 1 {
		t.Fatalf("content log count = %d, want 1", len(exporter.records))
	}
	record := exporter.records[0]
	if record.EventName() != "fusion.observation.content" || record.Body().AsString() != "private prompt body" || !record.Timestamp().Equal(at) {
		t.Fatalf("unexpected content record: event=%q body=%q timestamp=%s", record.EventName(), record.Body().AsString(), record.Timestamp())
	}
	attributes := map[string]string{}
	record.WalkAttributes(func(value attribute.KeyValue) bool {
		attributes[string(value.Key)] = value.Value.Emit()
		return true
	})
	for key, want := range map[string]string{
		"fusion.observation.kind": "content", "fusion.content.source": "user_prompt", "fusion.content.role": "prompt",
		"fusion.workspace.id": "workspace-1", "fusion.task.id": "task-1", "fusion.observability.run.id": "run-1",
		"fusion.workload.kind": "workflow", "fusion.workload.id": "flow-1", "fusion.content.message_id": "message-1", "fusion.event.sequence": "702",
	} {
		if attributes[key] != want {
			t.Errorf("attribute %s = %q, want %q", key, attributes[key], want)
		}
	}
	recorder.Record(t.Context(), SnapshotView{TaskID: "task-1", WorkspaceID: "workspace-1", Status: "running", FlowID: "flow-1"}, EventView{
		Seq: 8, ContentSequence: 800, Type: "session.tool.failed", ContentRole: "tool_result", ContentSource: "tool_result",
		WorkNodeID: "code", SessionID: "session-1", Attempt: 1, ToolCallID: "tool-1", ToolName: "shell",
		Message: `{"output":{"error":"permission denied"}}`, ContentType: "application/json", At: at.Add(time.Second),
	})
	if len(exporter.records) != 2 {
		t.Fatalf("content log count after failed tool = %d, want 2", len(exporter.records))
	}
	failedToolAttributes := map[string]string{}
	exporter.records[1].WalkAttributes(func(value attribute.KeyValue) bool {
		failedToolAttributes[string(value.Key)] = value.Value.Emit()
		return true
	})
	if exporter.records[1].Body().AsString() != `{"output":{"error":"permission denied"}}` || failedToolAttributes["fusion.content.source"] != "tool_result" || failedToolAttributes["fusion.content.role"] != "tool_result" {
		t.Fatalf("failed tool content record = body %q attrs %v", exporter.records[1].Body().AsString(), failedToolAttributes)
	}
}

func TestOTelRecorderDoesNotExportContentUnlessCaptureIsEnabled(t *testing.T) {
	exporter := &inMemoryLogExporter{}
	loggerProvider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exporter)))
	t.Cleanup(func() { _ = loggerProvider.Shutdown(context.Background()) })
	recorder, err := newOTelRecorder(otel.Tracer(instrumentationName), otel.GetMeterProvider().Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	recorder.contentLogger = loggerProvider.Logger(instrumentationName + "/content")
	recorder.Record(t.Context(), SnapshotView{TaskID: "task-1", WorkspaceID: "workspace-1"}, EventView{
		Seq: 1, Type: "observation.content", ContentRole: "prompt", ContentSource: "user_prompt", Message: "must stay local", At: time.Now().UTC(),
	})
	if len(exporter.records) != 0 {
		t.Fatalf("disabled capture exported %d content records", len(exporter.records))
	}
}

func TestOTelEnabledFromEnvironmentUsesStandardConfiguration(t *testing.T) {
	values := map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318"}
	lookup := func(name string) (string, bool) { value, ok := values[name]; return value, ok }
	if !OTelEnabledFromEnvironment(lookup) {
		t.Fatal("standard OTLP endpoint should enable telemetry")
	}
	values["OTEL_SDK_DISABLED"] = "true"
	if OTelEnabledFromEnvironment(lookup) {
		t.Fatal("OTEL_SDK_DISABLED must win")
	}
}

func TestRecorderEmitsCompactionSpanEventWhenSummarySectionsGrow(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer provider.Shutdown(context.Background())
	meterProvider := metric.NewMeterProvider()
	recorder, err := newOTelRecorder(provider.Tracer(instrumentationName), meterProvider.Meter(instrumentationName))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := SnapshotView{TaskID: "task-compact", WorkNodes: []StageView{{ID: "code", Attempt: 1}}}
	at := time.Now().UTC()
	recorder.Record(t.Context(), snapshot, EventView{Seq: 1, Type: "session.turn.started", WorkNodeID: "code", Attempt: 1, SessionID: "s", At: at})
	recorder.Record(t.Context(), snapshot, EventView{Seq: 2, Type: "session.context.updated", WorkNodeID: "code", Attempt: 1, SessionID: "s", At: at.Add(time.Second), Context: &ContextSnapshot{UsedTokens: 1000, CapacityTokens: 200000, Breakdown: []ContextSegment{{Category: "messages", Tokens: 1000}}}})
	recorder.Record(t.Context(), snapshot, EventView{Seq: 3, Type: "session.context.updated", WorkNodeID: "code", Attempt: 1, SessionID: "s", At: at.Add(2 * time.Second), Context: &ContextSnapshot{UsedTokens: 800, CapacityTokens: 200000, Breakdown: []ContextSegment{{Category: "messages", Tokens: 500}, {Category: "summaries", Tokens: 300}}}})
	recorder.Record(t.Context(), snapshot, EventView{Seq: 4, Type: "session.turn.completed", WorkNodeID: "code", Attempt: 1, SessionID: "s", At: at.Add(3 * time.Second)})
	var compacted bool
	for _, span := range exporter.GetSpans() {
		if span.Name != "agent.turn" {
			continue
		}
		for _, event := range span.Events {
			if event.Name != "context.compacted" {
				continue
			}
			compacted = true
			for _, attr := range event.Attributes {
				if attr.Key == "fusion.context.delta_tokens" && attr.Value.AsInt64() != 300 {
					t.Fatalf("compaction delta = %+v", attr)
				}
			}
		}
	}
	if !compacted {
		t.Fatal("context.compacted span event was not emitted")
	}
}
