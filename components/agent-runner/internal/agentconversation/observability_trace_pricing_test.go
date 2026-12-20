package agentconversation

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestTraceAndFactsUseTheSameFrozenCallCosts(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(context.WithoutCancel(t.Context())) })
	recorder, err := observability.NewRecorder(provider.Tracer("test"), noop.NewMeterProvider().Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	input := fixture("priced-trace")
	pricing := llmcost.Freeze("frozen@1/model", llmcost.Prices{Input: 0.3, Output: 1.2, CacheRead: 0.03})
	input.Turn.Model, _ = json.Marshal(struct{ Pricing llmcost.Snapshot }{pricing})
	accepted, _, err := store.Accept(t.Context(), input, "priced-trace")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: store, telemetry: recorder}
	trace := server.startExecutionTelemetry(t.Context(), native.RunRequest{WorkspaceID: "workspace", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID})
	if trace == nil {
		t.Fatal("trace did not load frozen prices")
	}
	reported := 0.01
	for _, event := range []native.Event{
		{Sequence: 1, Kind: "usage", UsageScope: "model_call", InputTokens: 1000, OutputTokens: 500, ReasoningTokens: 100, ReasoningIncludedInOutput: true, CacheReadTokens: 800},
		{Sequence: 2, Kind: "usage", UsageScope: "model_call", InputTokens: 1000, ReportedCostUSD: &reported},
		{Sequence: 3, Kind: "usage", UsageScope: "model_call", InputTokens: 1000, CacheWriteTokens: 100},
		{Sequence: 4, Kind: "usage", UsageScope: "turn", InputTokens: 3000},
		{Sequence: 5, Kind: "completed"},
	} {
		appendObserved(t, store, accepted, event)
		trace.nativeEvent(t.Context(), event)
	}
	trace.finish(t.Context())
	facts := observation(t, store, accepted.Turn.ID).Facts
	calls := 0
	for _, span := range exporter.GetSpans() {
		if span.Name != "llm.call" {
			continue
		}
		calls++
		attrs := spanAttributes(span.Attributes)
		sequence, _ := strconv.ParseUint(strings.TrimPrefix(attrs["fusion.gen_ai.call_id"], accepted.Turn.ID+"/"), 10, 64)
		amount, _ := strconv.ParseFloat(attrs["fusion.gen_ai.cost.total_usd"], 64)
		matched := false
		for _, fact := range facts {
			if fact.Kind == "usage" && fact.Sequence == sequence {
				matched = fact.CostMicros == int64(math.Round(amount*1e6)) && fact.PriceReleaseID == attrs["fusion.gen_ai.cost.release_id"]
			}
		}
		if !matched {
			t.Fatalf("Trace call disagrees with facts: %+v", attrs)
		}
	}
	if calls != 3 {
		t.Fatalf("turn aggregate counted as another call: %d", calls)
	}
}

func TestTraceRejectsWrongScopeAndMalformedFrozenPrices(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"wrong-workspace", "malformed-prices"} {
		t.Run(name, func(t *testing.T) {
			store := openTest(t)
			exporter := tracetest.NewInMemoryExporter()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
			t.Cleanup(func() { _ = provider.Shutdown(context.WithoutCancel(t.Context())) })
			recorder, err := observability.NewRecorder(provider.Tracer("test"), noop.NewMeterProvider().Meter("test"))
			if err != nil {
				t.Fatal(err)
			}
			input := fixture(name)
			if name == "malformed-prices" {
				input.Turn.Model = json.RawMessage(`{"pricing":"invalid"}`)
			}
			accepted, _, err := store.Accept(t.Context(), input, name)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
				t.Fatal(err)
			}
			request := native.RunRequest{WorkspaceID: "workspace", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
			if name == "wrong-workspace" {
				request.WorkspaceID = "other"
			}
			server := &Server{store: store, telemetry: recorder}
			if got := server.startExecutionTelemetry(t.Context(), request); got != nil || len(exporter.GetSpans()) != 0 {
				t.Fatal("invalid scope or prices produced telemetry")
			}
		})
	}
}
