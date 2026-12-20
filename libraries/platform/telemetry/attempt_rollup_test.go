package observability

import (
	"fmt"
	"testing"
	"time"
)

func TestStoredWorkNodeAttemptsKeepResourcesAndLatestResultSeparate(t *testing.T) {
	base := time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC)
	var spans []StoredSpan
	for attempt := 1; attempt <= 2; attempt++ {
		attrs := map[string]string{"fusion.worknode.id": "code", "fusion.stage.attempt": fmt.Sprint(attempt), "gen_ai.usage.input_tokens": fmt.Sprint(attempt * 10), "fusion.gen_ai.cost.source": "catalog", "fusion.gen_ai.cost.total_usd": fmt.Sprint(attempt)}
		status := "error"
		if attempt == 2 {
			status = "ok"
		}
		start := base.Add(time.Duration(attempt*10) * time.Second)
		spans = append(spans,
			StoredSpan{TraceID: "trace", SpanID: fmt.Sprint(attempt), Name: "stage.attempt", Status: status, StartedAt: start, EndedAt: start.Add(time.Duration(attempt) * time.Second), Attributes: attrs},
			StoredSpan{TraceID: "trace", SpanID: fmt.Sprint(attempt) + "model", Name: "llm.call", Status: status, StartedAt: start, EndedAt: start.Add(time.Second), Attributes: attrs},
			StoredSpan{TraceID: "trace", SpanID: fmt.Sprint(attempt) + "tool", Name: "tool.call", Status: status, StartedAt: start, EndedAt: start.Add(time.Second), Attributes: attrs},
		)
	}
	report, err := ReportFromStoredSpans("task", "fixture", spans)
	if err != nil {
		t.Fatal(err)
	}
	assertAttemptRollups(t, report.Overview)
}

func assertAttemptRollups(t *testing.T, overview Overview) {
	t.Helper()
	if overview.Attempts != 2 || overview.CompletedStages != 1 || overview.FailedStages != 0 || overview.LLMCalls != 2 || overview.ToolCalls != 2 || overview.ToolErrors != 1 || overview.Tokens.Input != 30 {
		t.Fatalf("global aggregate=%+v", overview)
	}
	if len(overview.WorkNodes) != 2 {
		t.Fatalf("attempts=%+v", overview.WorkNodes)
	}
	for i, rollup := range overview.WorkNodes {
		attempt := i + 1
		if rollup.Attempt != attempt || rollup.DurationMS != int64(attempt*1000) || rollup.Tokens.Input != int64(attempt*10) || rollup.ToolCalls != 1 || rollup.LLMCalls != 1 {
			t.Fatalf("attempt %d=%+v", attempt, rollup)
		}
	}
	if overview.WorkNodes[0].Status != "failed" || overview.WorkNodes[1].Status != "completed" {
		t.Fatalf("attempt statuses=%+v", overview.WorkNodes)
	}
}
