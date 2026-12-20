package observability

import (
	"context"
	"strings"
	"time"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// PlanningCall is a secret-free Control Plane model-call observation. Planning
// happens before a Runner exists, so it must be exported by the Control Plane.
type PlanningCall struct {
	WorkspaceID, TaskID, Phase, ModelID                string
	Kind, ToolName                                     string
	InputTokens, OutputTokens, TotalTokens             int
	ModelCalls, ToolCalls                              int
	StartedAt                                          time.Time
	EndedAt                                            time.Time
	Err                                                error
	CallID                                             string
	ReasoningTokens, CacheReadTokens, CacheWriteTokens int
	Pricing                                            llmcost.Snapshot
	ReasoningIncludedInOutput                          bool
}

func RecordPlanningCall(ctx context.Context, call PlanningCall) {
	attrs := []attribute.KeyValue{
		attribute.String("fusion.workspace.id", strings.TrimSpace(call.WorkspaceID)),
		attribute.String("fusion.task.id", strings.TrimSpace(call.TaskID)),
		attribute.String("fusion.worknode.id", "__planning__"),
		attribute.String("fusion.stage.title", "智能规划"),
		attribute.Int("fusion.stage.attempt", 1),
		attribute.String("fusion.planning.phase", planningPhase(call.Phase)),
		attribute.String("gen_ai.request.model", strings.TrimSpace(call.ModelID)),
		attribute.Int("gen_ai.usage.input_tokens", call.InputTokens),
		attribute.Int("gen_ai.usage.output_tokens", call.OutputTokens),
		attribute.Int("fusion.gen_ai.model_calls", call.ModelCalls),
		attribute.Int("fusion.gen_ai.tool_calls", call.ToolCalls),
		attribute.String("fusion.gen_ai.call_id", strings.TrimSpace(call.CallID)),
		attribute.Int("fusion.gen_ai.usage.reasoning_tokens", call.ReasoningTokens),
		attribute.Int("fusion.gen_ai.usage.cache_read_tokens", call.CacheReadTokens),
		attribute.Int("fusion.gen_ai.usage.cache_write_tokens", call.CacheWriteTokens),
	}
	pricingUsage := llmcost.Usage{Input: int64(call.InputTokens), Output: int64(call.OutputTokens), Reasoning: int64(call.ReasoningTokens), CacheRead: int64(call.CacheReadTokens), CacheWrite: int64(call.CacheWriteTokens), InputIncludesCache: true, ReasoningIncludedInOutput: call.ReasoningIncludedInOutput}
	cost := llmcost.Estimate(pricingUsage, call.Pricing)
	if normalized, err := llmcost.Normalize(pricingUsage); err == nil {
		attrs = append(attrs, attribute.Int64("gen_ai.usage.input_tokens", normalized.Input), attribute.Int64("gen_ai.usage.output_tokens", normalized.OutputTotal))
	}
	attrs = append(attrs, costSpanAttributes(cost)...)
	if call.TotalTokens > call.InputTokens+call.OutputTokens {
		attrs = append(attrs, attribute.Int("fusion.gen_ai.usage.unclassified_tokens", call.TotalTokens-call.InputTokens-call.OutputTokens))
	}
	startedAt := call.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	spanName := "llm.call"
	if call.Kind == "tool" {
		spanName = "tool.call"
		attrs = append(attrs, attribute.String("gen_ai.tool.name", strings.TrimSpace(call.ToolName)), attribute.String("fusion.tool.call_id", strings.TrimSpace(call.CallID)))
	}
	_, span := otel.Tracer(instrumentationName+"/planning").Start(ctx, spanName, trace.WithTimestamp(startedAt), trace.WithAttributes(attrs...))
	if call.Err != nil {
		span.SetStatus(codes.Error, "planning model call failed")
	} else {
		span.SetStatus(codes.Ok, "")
	}
	endedAt := call.EndedAt
	if endedAt.IsZero() || endedAt.Before(startedAt) {
		endedAt = time.Now().UTC()
	}
	span.End(trace.WithTimestamp(endedAt))
}

const (
	planningPhaseAnalysis         = "analysis"
	planningPhaseMatching         = "matching"
	planningPhaseGeneration       = "generation"
	planningPhaseGenerationRepair = "generation_repair"
)

func planningPhase(value string) string {
	switch strings.TrimSpace(value) {
	case planningPhaseAnalysis:
		return planningPhaseAnalysis
	case planningPhaseMatching:
		return planningPhaseMatching
	case planningPhaseGeneration:
		return planningPhaseGeneration
	case "generation repair":
		return planningPhaseGenerationRepair
	default:
		return "unknown"
	}
}
