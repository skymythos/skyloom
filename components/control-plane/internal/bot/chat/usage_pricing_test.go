package workspaceagent_test

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"testing"
	"time"
)

func TestRuntimeAndNativeUsageUseSameExclusiveBuckets(t *testing.T) {
	model := modelconfig.FrozenModel{Pricing: llmcost.Freeze("test", llmcost.Prices{Input: 10, CacheRead: 1, Output: 20, Reasoning: 30})}
	runtimeCapture, nativeCapture := &telemetryCapture{}, &telemetryCapture{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Telemetry: runtimeCapture}})
	observer, _ := worker.RuntimeObserverForTest(workspaceagent.Lease{}, workspaceagent.ConversationDetail{}, model, nil)
	observer.ObserveRuntimeCall(t.Context(), agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallCompleted, Usage: agentruntime.Usage{InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 800, ReasoningTokens: 40}, ReasoningIncludedInOutput: true})
	native := workspaceagent.NewNativeSessionTelemetryForTest(workspaceagent.TestNativeSessionTelemetry{Worker: workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Telemetry: nativeCapture}}), Model: model})
	native.RecordUsageForTest(t.Context(), agentbotv1.Event{InputTokens: 200, OutputTokens: 100, CacheReadTokens: 800, ReasoningTokens: 40, ReasoningIncludedInOutput: true}, time.Now())
	if len(runtimeCapture.events) != 1 || len(nativeCapture.events) != 1 {
		t.Fatal("missing usage event")
	}
	a, b := runtimeCapture.events[0], nativeCapture.events[0]
	if a.InputTokens != 200 || b.InputTokens != 200 || a.OutputTokens != 100 || b.OutputTokens != 100 || a.Cost.TotalUSD != .0052 || b.Cost.TotalUSD != .0052 || !a.Cost.Available || !b.Cost.Available {
		t.Fatalf("runtime=%+v native=%+v", a, b)
	}
}

func TestNativeUsageRetainsPartialCostAndNormalizesSeparateReasoning(t *testing.T) {
	capture := &telemetryCapture{}
	native := workspaceagent.NewNativeSessionTelemetryForTest(workspaceagent.TestNativeSessionTelemetry{Worker: workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Telemetry: capture}}), Model: modelconfig.FrozenModel{Pricing: llmcost.Freeze("test", llmcost.Prices{Input: 10})}})
	native.RecordUsageForTest(t.Context(), agentbotv1.Event{InputTokens: 200, OutputTokens: 60, ReasoningTokens: 40}, time.Now())
	if capture.events[0].Cost.Available || capture.events[0].Cost.TotalUSD != .002 || capture.events[0].OutputTokens != 100 || capture.events[0].Cost.Status != llmcost.StatusPartial {
		t.Fatalf("native=%+v events=%+v", native, capture.events)
	}
}

func TestRuntimeObserverStopsWhenSourceJournalCannotAcceptFact(t *testing.T) {
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	runs.Facts = &statisticsCapture{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{ObservabilityRuns: runs}})
	canceled := false
	observer, failure := worker.RuntimeObserverForTest(workspaceagent.Lease{}, workspaceagent.ConversationDetail{}, modelconfig.FrozenModel{}, func() { canceled = true })
	observer.ObserveRuntimeCall(context.Background(), agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallCompleted, CallID: "call", Usage: agentruntime.Usage{InputTokens: 1}, EndedAt: time.Now().UTC()})
	if !canceled || failure() == nil {
		t.Fatal("runtime continued after source statistics could not be made durable")
	}
}

func TestRuntimeObserverPreservesGovernedToolContent(t *testing.T) {
	capture := &telemetryCapture{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Telemetry: capture, CaptureObservationContent: true}})
	observer, _ := worker.RuntimeObserverForTest(workspaceagent.Lease{Turn: workspaceagent.Turn{ID: "turn", WorkspaceID: "w"}}, workspaceagent.ConversationDetail{}, modelconfig.FrozenModel{}, nil)
	observer.ObserveRuntimeCall(t.Context(), agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallCompleted, CallID: "tool", EndedAt: time.Now(), Content: &agentruntime.RuntimeCallContent{Input: []agentruntime.RuntimeContentItem{{Role: "tool_request", Source: "tool_request", Body: "request"}}, Output: []agentruntime.RuntimeContentItem{{Role: "tool_result", Source: "tool_result", Body: "result"}}}})
	if len(capture.contents) != 2 {
		t.Fatalf("tool content lost: %+v", capture.contents)
	}
}
