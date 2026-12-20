package observability

import (
	"testing"
	"time"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestCostAttributesPreservesStatusAndLegacySource(t *testing.T) {
	tests := []struct {
		name      string
		attrs     map[string]string
		status    string
		available bool
		total     float64
		missing   int
	}{
		{"partial", map[string]string{"fusion.gen_ai.cost.status": "partial", "fusion.gen_ai.cost.reason": "missing_prices", "fusion.gen_ai.cost.missing_prices": "cacheRead,cacheWrite", "fusion.gen_ai.cost.source": "catalog_inferred", "fusion.gen_ai.cost.total_usd": "0.25"}, llmcost.StatusPartial, false, .25, 2},
		{"unknown", map[string]string{"fusion.gen_ai.cost.status": "unknown", "fusion.gen_ai.cost.reason": "invalid_usage", "fusion.gen_ai.cost.source": "catalog_inferred"}, llmcost.StatusUnknown, false, 0, 0},
		{"legacy known", map[string]string{"fusion.gen_ai.cost.source": "catalog_inferred", "fusion.gen_ai.cost.total_usd": "0.25"}, llmcost.StatusComplete, true, .25, 0},
		{"legacy unknown", map[string]string{"fusion.gen_ai.cost.source": "unknown"}, llmcost.StatusUnknown, false, 0, 0},
		{"half micro dollar", map[string]string{"fusion.gen_ai.cost.source": "catalog_inferred", "fusion.gen_ai.cost.total_usd": "0.0000005"}, llmcost.StatusComplete, true, .000001, 0},
		{"round each call", map[string]string{"fusion.gen_ai.cost.source": "catalog_inferred", "fusion.gen_ai.cost.total_usd": "0.0002635"}, llmcost.StatusComplete, true, .000264, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := costAttributes(test.attrs)
			if got.Status != test.status || got.Available != test.available || got.TotalUSD != test.total || len(got.MissingPrices) != test.missing {
				t.Fatalf("cost = %+v", got)
			}
		})
	}
}

func TestReportFromStoredSpansAggregatesRunsWithoutWorkNodesOnce(t *testing.T) {
	started := time.Date(2026, 9, 13, 1, 2, 3, 0, time.UTC)
	common := map[string]string{"fusion.workspace.id": "workspace-1", "fusion.task.id": "turn-1", "fusion.workload.kind": "development_machine"}
	attributes := func(extra map[string]string) map[string]string {
		result := cloneAttributes(common)
		for key, value := range extra {
			result[key] = value
		}
		return result
	}
	report, err := ReportFromStoredSpans("turn-1", "greptimedb", []StoredSpan{
		{TraceID: "trace-1", SpanID: "root", Name: "task.run", Status: "ok", StartedAt: started, EndedAt: started.Add(time.Second), Attributes: attributes(map[string]string{"fusion.task.status": "completed"})},
		{TraceID: "trace-1", SpanID: "turn", ParentSpanID: "root", Name: "agent.turn", Status: "ok", StartedAt: started, EndedAt: started.Add(time.Second), Attributes: attributes(nil)},
		{TraceID: "trace-1", SpanID: "tool", ParentSpanID: "turn", Name: "tool.call", Status: "error", StartedAt: started, EndedAt: started.Add(time.Millisecond), Attributes: attributes(nil)},
		{TraceID: "trace-1", SpanID: "llm", ParentSpanID: "turn", Name: "llm.call", Status: "ok", StartedAt: started, EndedAt: started.Add(time.Millisecond), Attributes: attributes(map[string]string{"gen_ai.usage.input_tokens": "13", "gen_ai.usage.output_tokens": "8", "fusion.gen_ai.cost.source": "catalog", "fusion.gen_ai.cost.currency": "USD", "fusion.gen_ai.cost.total_usd": "0.25"})},
		// A Workflow span verifies global values are not counted again from its rollup.
		{TraceID: "trace-1", SpanID: "stage-llm", ParentSpanID: "root", Name: "llm.call", Status: "ok", StartedAt: started, EndedAt: started.Add(time.Millisecond), Attributes: attributes(map[string]string{"fusion.worknode.id": "node-1", "gen_ai.usage.input_tokens": "5", "gen_ai.usage.output_tokens": "2"})},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Overview.AgentTurns != 1 || report.Overview.ToolCalls != 1 || report.Overview.ToolErrors != 1 || report.Overview.LLMCalls != 2 {
		t.Fatalf("global counts = %+v", report.Overview)
	}
	if report.Overview.Tokens.Input != 18 || report.Overview.Tokens.Output != 10 || report.Overview.Cost.EstimatedUSD != 0.25 || report.Overview.Cost.Calls != 1 {
		t.Fatalf("global usage = tokens:%+v cost:%+v", report.Overview.Tokens, report.Overview.Cost)
	}
	if len(report.Overview.WorkNodes) != 1 || report.Overview.WorkNodes[0].LLMCalls != 1 || report.Overview.WorkNodes[0].Tokens.Input != 5 {
		t.Fatalf("worknode rollup = %+v", report.Overview.WorkNodes)
	}
}

func TestStoredPartialReplayKeepsAvailabilityAndUsage(t *testing.T) {
	started := time.Date(2026, 10, 26, 1, 0, 0, 0, time.UTC)
	report, err := ReportFromStoredSpans("member-turn", "greptimedb", []StoredSpan{
		{TraceID: "trace", SpanID: "root", Name: "task.run", Status: "error", StartedAt: started,
			EndedAt: started.Add(time.Second), Attributes: map[string]string{"fusion.task.id": "member-turn", "fusion.task.status": "partial"}},
		{TraceID: "trace", SpanID: "call", ParentSpanID: "root", Name: "llm.call", Status: "ok",
			StartedAt: started, EndedAt: started.Add(time.Millisecond), Attributes: map[string]string{"gen_ai.usage.input_tokens": "8", "gen_ai.usage.output_tokens": "3"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Overview.Availability != AvailabilityPartial || report.Trace.Availability != AvailabilityPartial || report.Metrics.Availability != AvailabilityPartial {
		t.Fatalf("partial availability lost: overview=%s trace=%s metrics=%s", report.Overview.Availability, report.Trace.Availability, report.Metrics.Availability)
	}
	if report.Overview.Status != "partial" || report.Overview.Tokens.Input != 8 || report.Overview.Tokens.Output != 3 || len(report.Overview.Warnings) < 2 {
		t.Fatalf("partial report = %+v", report.Overview)
	}
}
