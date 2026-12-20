package observability

import (
	"testing"
	"time"
)

func contextSpan(id, name string, at time.Time, used int64, breakdown string, extra map[string]string) Span {
	attributes := map[string]string{
		contextUsedAttribute:     "1000",
		contextCapacityAttribute: "200000",
	}
	if used > 0 {
		attributes[contextUsedAttribute] = "1000"
	}
	_ = used
	if breakdown != "" {
		attributes[contextBreakdownAttribute] = breakdown
	}
	for key, value := range extra {
		attributes[key] = value
	}
	return Span{ID: id, Name: name, StartedAt: at, EndedAt: ptrTime(at.Add(time.Second)), WorkNodeID: "code", Attempt: 1, SessionID: "s", Attributes: attributes}
}

func ptrTime(value time.Time) *time.Time { return &value }

func TestBuildContextReportAssemblesRequestsToolsAndContent(t *testing.T) {
	base := time.Date(2026, 10, 23, 2, 0, 0, 0, time.UTC)
	report := Report{
		Trace: Trace{TraceID: "trace-1", Availability: AvailabilityPartial, Spans: []Span{
			{ID: "turn-1", Name: "agent.turn", StartedAt: base, WorkNodeID: "code", Attempt: 1, Attributes: map[string]string{}},
			{ID: "call-1", Name: "llm.call", ParentID: "turn-1", StartedAt: base.Add(time.Second), WorkNodeID: "code", Attempt: 1, Attributes: map[string]string{
				contextUsedAttribute: "1000", contextCapacityAttribute: "200000", contextBreakdownAttribute: "tool_results:400,messages:600",
			}},
			{ID: "tool-1", Name: "tool.call", StartedAt: base.Add(2 * time.Second), EndedAt: ptrTime(base.Add(3 * time.Second)), WorkNodeID: "code", Attempt: 1, Attributes: map[string]string{"fusion.tool.name": "bash"}},
			{ID: "call-2", Name: "llm.call", ParentID: "turn-1", StartedAt: base.Add(4 * time.Second), WorkNodeID: "code", Attempt: 1, Attributes: map[string]string{
				contextUsedAttribute: "2000", contextCapacityAttribute: "200000", contextBreakdownAttribute: "tool_results:800,messages:1200",
			}},
		}},
		Content: Content{Items: []ContentRecord{
			{ID: "content-tool", Role: "tool_result", Source: "tool_result", SpanID: "tool-1", Sequence: 1, CapturedAt: base.Add(3 * time.Second)},
		}},
	}
	contextReport := BuildContextReport(report, "", 0)
	if len(contextReport.Requests) != 2 || contextReport.Requests[0].UsedTokens == nil || *contextReport.Requests[0].UsedTokens != 1000 {
		t.Fatalf("unexpected requests: %+v", contextReport.Requests)
	}
	var tool *ContextItem
	for index := range contextReport.Items {
		if contextReport.Items[index].Kind == "tool" {
			tool = &contextReport.Items[index]
		}
	}
	if tool == nil || tool.RequestID != "call-2" {
		t.Fatalf("tool not assigned to next request: %+v", contextReport.Items)
	}
	if tool.Body != "" {
		t.Fatal("context report must not expose content body")
	}
	if len(contextReport.Requests[1].ContentIDs) != 1 || contextReport.Requests[1].ContentIDs[0] != "content-tool" {
		t.Fatalf("content id not associated: %+v", contextReport.Requests[1])
	}
}
