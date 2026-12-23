package application

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func assistantInsightTestModel() modelconfig.FrozenModel {
	return modelconfig.FrozenModel{Model: "real-model", APIKey: "secret-key", Capabilities: modelv1.Capabilities{ContextWindowTokens: 1000},
		Pricing: llmcost.Freeze("v1", llmcost.Prices{Input: 10, Output: 20, CacheRead: 1,
			LongContext: &llmcost.LongContextPrices{ThresholdTokens: 100, Input: 30}})}
}

func assistantInsightTestCall(id string, input, output int, started time.Time) agentruntime.RuntimeCallObservation {
	return agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallCompleted,
		CallID: id, ModelID: "real-model", StartedAt: started, EndedAt: started.Add(20 * time.Millisecond),
		Usage: agentruntime.Usage{InputTokens: input, OutputTokens: output}, ReasoningIncludedInOutput: true}
}

func TestAssistantInsightsCountsActualCallsAndPerCallPricing(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	ctx, started := context.Background(), time.Now()
	first := assistantInsightTestCall("first", 80, 10, started)
	begin := first
	begin.Phase = agentruntime.RuntimeCallStarted
	c.ObserveRuntimeCall(ctx, begin)
	c.ObserveRuntimeCall(ctx, first)
	c.ObserveRuntimeCall(ctx, first)
	second := assistantInsightTestCall("second", 80, 10, started.Add(time.Second))
	c.ObserveRuntimeCall(ctx, second)
	// Aggregate 不能覆盖真实逐调用观测，也不能把 160 输入误判为长上下文档。
	got := c.finish(agentruntime.RuntimeResult{Usage: agentruntime.Usage{InputTokens: 9999, ModelCalls: 99}})
	if got.ModelCalls != 2 || *got.Tokens.Input != 160 || *got.Tokens.Output != 20 || *got.Context.UsedTokens != 80 {
		t.Fatalf("actual calls lost: %+v", got)
	}
	if got.Cost.Status != llmcost.StatusComplete || got.Cost.LongContext || math.Abs(got.Cost.TotalUSD-.002) > 1e-12 {
		t.Fatalf("per call pricing: %+v", got.Cost)
	}
	if *got.ModelMillis != 40 || len(got.Activities) != 2 || got.Activities[0].State != "completed" {
		t.Fatalf("actual durations: %+v", got)
	}
	if *got.Context.CapacityTokens != 1000 || len(got.Context.Breakdown) != 0 || got.Context.Estimated {
		t.Fatalf("context source: %+v", got.Context)
	}
}

func TestAssistantInsightsRetainsFailedUsageAndUnknownFields(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	call := assistantInsightTestCall("failed", 120, 0, time.Now())
	call.Phase = agentruntime.RuntimeCallFailed
	c.ObserveRuntimeCall(context.Background(), call)
	got := c.finish(agentruntime.RuntimeResult{Presentation: agentruntime.RuntimePresentation{Reasoning: "公开摘要"}})
	if *got.Tokens.Input != 120 || got.Tokens.Output != nil || got.Tokens.Reasoning != nil || got.Tokens.CacheRead != nil || got.Tokens.CacheWrite != nil {
		t.Fatalf("missing fields became zero: %+v", got.Tokens)
	}
	if got.Cost.Status != llmcost.StatusPartial || got.Cost.Available || !got.Cost.LongContext || got.Cost.TotalUSD != .0036 {
		t.Fatalf("failed partial usage: %+v", got.Cost)
	}
	if got.ThinkingSummary != "公开摘要" || got.Activities[0].State != "failed" {
		t.Fatalf("failed presentation: %+v", got)
	}
}

func TestAssistantInsightsNormalizesInclusiveCacheAndReasoning(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	call := assistantInsightTestCall("cache", 80, 30, time.Now())
	call.Usage.CacheReadTokens, call.Usage.ReasoningTokens = 50, 10
	c.ObserveRuntimeCall(context.Background(), call)
	got := c.snapshot()
	if *got.Tokens.Input != 80 || *got.Tokens.Output != 30 || *got.Tokens.CacheRead != 50 || *got.Tokens.Reasoning != 10 {
		t.Fatalf("inclusive tokens: %+v", got.Tokens)
	}
	if math.Abs(got.Cost.TotalUSD-.00095) > 1e-12 {
		t.Fatalf("cache charged twice: %+v", got.Cost)
	}
	call = assistantInsightTestCall("exclusive-reasoning", 5, 10, time.Now())
	call.ReasoningIncludedInOutput, call.Usage.ReasoningTokens = false, 4
	c.ObserveRuntimeCall(context.Background(), call)
	if got = c.snapshot(); *got.Tokens.Output != 44 || got.Cost.Status != llmcost.StatusPartial {
		t.Fatalf("exclusive reasoning: %+v", got)
	}
}

func TestAssistantInsightsUsesLatestRequestContextDespiteCompletionOrder(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	started := time.Now()
	c.ObserveRuntimeCall(context.Background(), assistantInsightTestCall("later", 90, 2, started.Add(time.Second)))
	c.ObserveRuntimeCall(context.Background(), assistantInsightTestCall("earlier", 50, 2, started))
	if got := c.snapshot(); *got.Context.UsedTokens != 90 {
		t.Fatalf("out of order context: %+v", got.Context)
	}
	c.ObserveRuntimeCall(context.Background(), assistantInsightTestCall("missing", 0, 0, started.Add(2*time.Second)))
	if got := c.snapshot(); got.Context.UsedTokens != nil || got.Cost.Status != llmcost.StatusPartial {
		t.Fatalf("missing last context fabricated: %+v", got)
	}
}

func TestAssistantInsightsNoObserverFallbackDoesNotInferPriceOrContext(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	got := c.finish(agentruntime.RuntimeResult{Usage: agentruntime.Usage{InputTokens: 200, OutputTokens: 4, ModelCalls: 2}})
	if *got.Tokens.Input != 200 || got.ModelCalls != 2 || got.Context.UsedTokens != nil {
		t.Fatalf("fallback data: %+v", got)
	}
	if got.Cost.Status != llmcost.StatusUnknown || got.Cost.HasAmount() || got.ModelMillis != nil || len(got.Activities) != 0 {
		t.Fatalf("fabricated fallback: %+v", got)
	}
	got = c.finish(agentruntime.RuntimeResult{})
	if *got.Tokens.Input != 200 {
		t.Fatal("finish counted aggregate twice")
	}
	c = newAssistantInsights(modelconfig.FrozenModel{})
	got = c.finish(agentruntime.RuntimeResult{LastInputTokens: 31})
	if got.Tokens != nil || *got.Context.UsedTokens != 31 || got.Context.CapacityTokens != nil {
		t.Fatalf("last input fallback: %+v", got)
	}
}

func TestAssistantInsightsNeverReadsContentAndRedactsBeforeUTF8Bounds(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	call := agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallFailed,
		CallID: "secret-key", ToolName: "tool-secret-key-" + strings.Repeat("字🙂", 100),
		Content: &agentruntime.RuntimeCallContent{Output: []agentruntime.RuntimeContentItem{{Body: "hidden-content"}}}}
	c.ObserveRuntimeCall(context.Background(), call)
	got := c.finish(agentruntime.RuntimeResult{Text: "hidden-result", Presentation: agentruntime.RuntimePresentation{
		Reasoning: strings.Repeat("汉", 1360) + "secret-key" + strings.Repeat("🙂", 50)}})
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"secret-key", "hidden-content", "hidden-result", "�"} {
		if strings.Contains(string(body), forbidden) {
			t.Fatalf("leaked %q", forbidden)
		}
	}
	if !utf8.ValidString(got.ThinkingSummary) || len(got.ThinkingSummary) > 4096 || len(got.Activities[0].Name) > 160 || got.ToolMillis != nil {
		t.Fatalf("bounds or invented duration: %+v", got)
	}
}

func TestAssistantInsightsBoundsActivityDisplayWithoutDroppingUsage(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	ctx := context.Background()
	for i := range 140 {
		call := assistantInsightTestCall(fmt.Sprint(i), 1, 1, time.Now())
		c.ObserveRuntimeCall(ctx, call)
		c.ObserveRuntimeCall(ctx, call)
	}
	got := c.snapshot()
	if len(got.Activities) != assistantActivityLimit || got.ModelCalls != 140 || *got.Tokens.Input != 140 || got.Cost.Status != llmcost.StatusComplete {
		t.Fatalf("bounded accounting: %+v", got)
	}
}

func TestAssistantInsightsSnapshotsDoNotAliasConcurrentCollector(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(assistantInsightTestModel())
	call := assistantInsightTestCall("initial", 80, 10, time.Now())
	c.ObserveRuntimeCall(context.Background(), call)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			c.ObserveRuntimeCall(context.Background(), assistantInsightTestCall(fmt.Sprint(i), 1, 1, time.Now()))
			got := c.snapshot()
			*got.Tokens.Input = -1
			*got.Context.CapacityTokens = -1
			*got.ModelMillis = -1
			*got.Activities[0].ElapsedMillis = -1
			got.Activities[0].Name = "changed"
			got.Cost.TotalUSD = -1
		})
	}
	wg.Wait()
	got := c.finish(agentruntime.RuntimeResult{})
	if *got.Tokens.Input != 120 || *got.Context.CapacityTokens != 1000 || *got.ModelMillis < 0 || *got.Activities[0].ElapsedMillis != 20 || got.Cost.TotalUSD < 0 {
		t.Fatalf("snapshot alias: %+v", got)
	}
}

func TestAssistantInsightsIncompleteAndInvalidEventsStayUnknown(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(modelconfig.FrozenModel{})
	ctx := context.Background()
	c.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: "skill", Phase: agentruntime.RuntimeCallCompleted, CallID: "invented"})
	c.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: "invalid", CallID: "bad"})
	c.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallStarted})
	if got := c.snapshot(); len(got.Activities) != 0 || got.ModelCalls != 0 || got.Cost != nil {
		t.Fatalf("invalid events counted: %+v", got)
	}
	call := assistantInsightTestCall("pending", 0, 0, time.Now())
	call.Phase = agentruntime.RuntimeCallStarted
	c.ObserveRuntimeCall(ctx, call)
	if got := c.snapshot(); got.Cost.Status != llmcost.StatusUnknown || got.Tokens != nil || got.ModelMillis != nil {
		t.Fatalf("pending call: %+v", got)
	}
	call.Phase = agentruntime.RuntimeCallCompleted
	c.ObserveRuntimeCall(ctx, call)
	if got := c.snapshot(); got.Cost.Status != llmcost.StatusUnknown || got.Cost.HasAmount() || got.Tokens != nil {
		t.Fatalf("zero or absent usage: %+v", got)
	}
	call = assistantInsightTestCall("missing-price", 10, 5, time.Now())
	c.ObserveRuntimeCall(ctx, call)
	got := c.snapshot()
	got.Cost.MissingPrices[0] = "changed"
	if actual := c.snapshot(); actual.Cost.Available || actual.Cost.Status != llmcost.StatusUnknown || actual.Cost.MissingPrices[0] == "changed" {
		t.Fatalf("missing price or alias: %+v", actual.Cost)
	}
}

func TestAssistantInsightsToolDurationAndActiveElapsedFreeze(t *testing.T) {
	t.Parallel()
	c := newAssistantInsights(modelconfig.FrozenModel{})
	started := time.Now().Add(-time.Second)
	c.startedAt = started
	call := agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallStarted,
		CallID: "tool", ToolName: "actual_tool", StartedAt: started}
	c.ObserveRuntimeCall(context.Background(), call)
	call.Phase, call.StartedAt, call.EndedAt = agentruntime.RuntimeCallCompleted, time.Time{}, started.Add(30*time.Millisecond)
	c.ObserveRuntimeCall(context.Background(), call)
	got := c.finish(agentruntime.RuntimeResult{})
	if *got.ToolMillis != 30 || got.ModelMillis != nil || got.Activities[0].Kind != "tool" || *got.ElapsedMillis < 1000 {
		t.Fatalf("active elapsed: %+v", got)
	}
	if next := c.snapshot(); *next.ElapsedMillis != *got.ElapsedMillis {
		t.Fatal("finished duration grew during confirmation wait")
	}
	if assistantCallMillis(started, started.Add(-time.Second)) != nil {
		t.Fatal("negative duration accepted")
	}
}
