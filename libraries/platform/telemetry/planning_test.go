package observability

import (
	"context"
	"errors"
	"testing"
	"time"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestRecordPlanningCallExportsTaskIdentityAndFailedUsage(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		_ = provider.Shutdown(context.Background())
	})

	RecordPlanningCall(t.Context(), PlanningCall{WorkspaceID: "workspace-1", TaskID: "task-1", Phase: "generation", ModelID: "planner-model", CallID: "model-1", InputTokens: 21, OutputTokens: 4, TotalTokens: 28, ReasoningTokens: 2, CacheReadTokens: 3, ReasoningIncludedInOutput: true, ModelCalls: 1, Pricing: llmcost.Freeze("gateway@1/planner", llmcost.Prices{Input: 1, Output: 2, Reasoning: 9, CacheRead: .5}), Err: errors.New("provider failed")})
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "llm.call" {
		t.Fatalf("unexpected planning spans: %+v", spans)
	}
	attributes := map[string]any{}
	for _, item := range spans[0].Attributes {
		attributes[string(item.Key)] = item.Value.AsInterface()
	}
	for key, want := range map[string]any{
		"fusion.workspace.id": "workspace-1", "fusion.task.id": "task-1", "fusion.worknode.id": "__planning__",
		"fusion.planning.phase": "generation", "gen_ai.request.model": "planner-model",
		"gen_ai.usage.input_tokens": int64(18), "gen_ai.usage.output_tokens": int64(4), "fusion.gen_ai.usage.unclassified_tokens": int64(3),
		"fusion.gen_ai.model_calls": int64(1), "fusion.gen_ai.tool_calls": int64(0), "fusion.gen_ai.call_id": "model-1",
		"fusion.gen_ai.usage.reasoning_tokens": int64(2), "fusion.gen_ai.usage.cache_read_tokens": int64(3), "fusion.gen_ai.cost.reasoning_usd": float64(.000018), "fusion.gen_ai.cost.total_usd": float64(.0000415),
	} {
		if attributes[key] != want {
			t.Fatalf("attribute %s = %#v, want %#v (all=%+v)", key, attributes[key], want, attributes)
		}
	}
	if spans[0].Status.Code != codes.Error {
		t.Fatalf("failed planning call status = %v", spans[0].Status.Code)
	}
}

func TestRecordPlanningCallExportsToolLifecycleDuration(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(context.Background()) })
	started := time.Date(2026, 9, 13, 1, 2, 3, 0, time.UTC)
	RecordPlanningCall(t.Context(), PlanningCall{WorkspaceID: "workspace-1", TaskID: "task-1", Phase: "generation", Kind: "tool", ToolName: "catalog.search", CallID: "tool-1", StartedAt: started, EndedAt: started.Add(125 * time.Millisecond), Err: errors.New("tool failed")})
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "tool.call" || spans[0].Status.Code != codes.Error || spans[0].EndTime.Sub(spans[0].StartTime) != 125*time.Millisecond {
		t.Fatalf("unexpected planning tool span: %+v", spans)
	}
}

func TestRecordPlanningCallNormalizesGenerationRepairPhase(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(context.Background()) })

	// The staged planner uses this literal for its strictly tool-free repair turn.
	RecordPlanningCall(t.Context(), PlanningCall{Phase: "generation repair"})
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("planning spans = %d, want 1", len(spans))
	}
	for _, attribute := range spans[0].Attributes {
		if string(attribute.Key) == "fusion.planning.phase" && attribute.Value.AsString() == "generation_repair" {
			return
		}
	}
	t.Fatalf("planning phase = %#v, want generation_repair", spans[0].Attributes)
}
