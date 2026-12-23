package observability

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStoredReportPreservesMultipleTraceIdentitiesAndTiming(t *testing.T) {
	at := time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC)
	report, err := ReportFromStoredSpans("run", "fixture", []StoredSpan{
		{TraceID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SpanID: "1111111111111111", Name: "llm.call", StartedAt: at, EndedAt: at, Attributes: map[string]string{"fusion.gen_ai.call_id": "model-1"}},
		{TraceID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", SpanID: "1111111111111111", ParentSpanID: "2222222222222222", Name: "llm.call", StartedAt: at, EndedAt: at, Attributes: map[string]string{"fusion.timing.status": "complete"}},
		{TraceID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", SpanID: "3333333333333333", Name: "tool.call", StartedAt: at, EndedAt: at.Add(-time.Second)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Trace.TraceID != "" || len(report.Trace.TraceIDs) != 2 {
		t.Fatalf("ambiguous report trace = %+v", report.Trace)
	}
	if report.Trace.Spans[0].TraceID == report.Trace.Spans[1].TraceID || report.Trace.Spans[1].ParentID != "2222222222222222" {
		t.Fatal("cross trace identity or parent was rewritten")
	}
	if report.Trace.Spans[0].ModelCallID != "model-1" || report.Trace.Spans[0].IdentitySource != "otel" {
		t.Fatal("lost call identity")
	}
	for i, want := range []string{"unknown", "complete", "invalid"} {
		if got := report.Trace.Spans[i].TimingStatus; got != want {
			t.Fatalf("timing[%d]=%s want %s", i, got, want)
		}
	}
}

func TestGreptimeRelationsKeepEmptyUnknownAndGovernedAttributes(t *testing.T) {
	events, links, err := decodeSpanRelations(`[{"name":"retry","time":"2026-09-29T10:00:00Z","attributes":{"fusion.retry.attempt":2,"exception.message":"secret prompt","gen_ai.prompt":"secret body"}}]`, `[{"trace_id":"other-trace","span_id":"other-span","attributes":{"fusion.task.id":"child"}}]`)
	if err != nil {
		t.Fatal(err)
	}
	if len(*events) != 1 || (*events)[0].Timestamp == nil || (*events)[0].Attributes["fusion.retry.attempt"] != "2" {
		t.Fatalf("events=%+v", events)
	}
	encoded, _ := json.Marshal(events)
	if strings.Contains(string(encoded), "secret") {
		t.Fatal("ungoverned body escaped through events")
	}
	if len(*links) != 1 || (*links)[0].TraceID != "other-trace" {
		t.Fatalf("links=%+v", links)
	}
	unknown, empty, err := decodeSpanRelations("", "[]")
	if err != nil || unknown != nil || empty == nil || len(*empty) != 0 {
		t.Fatal("unknown and empty collapsed")
	}
	payload, _ := json.Marshal(Span{Events: unknown, Links: empty})
	if strings.Contains(string(payload), `"events"`) || !strings.Contains(string(payload), `"links":[]`) {
		t.Fatalf("wire contract %s", payload)
	}
	if _, _, err = decodeSpanRelations("{broken", ""); err == nil {
		t.Fatal("malformed relations silently ignored")
	}
}

func TestJaegerReferencesDoNotTurnLinksIntoParents(t *testing.T) {
	var response jaegerTraceResponse
	err := json.Unmarshal([]byte(`{"data":[{"traceID":"trace-a","spans":[{"traceID":"trace-a","spanID":"span-a","operationName":"tool.call","references":[{"refType":"FOLLOWS_FROM","traceID":"trace-b","spanID":"async"},{"refType":"CHILD_OF","traceID":"trace-a","spanID":"parent"}],"startTime":1786528800000000,"duration":1000}]}]}`), &response)
	if err != nil {
		t.Fatal(err)
	}
	spans := storedSpansFromJaeger(response)
	if len(spans) != 1 || spans[0].ParentSpanID != "parent" || spans[0].Links == nil || len(*spans[0].Links) != 1 || (*spans[0].Links)[0].TraceID != "trace-b" {
		t.Fatalf("relations=%+v", spans)
	}
}
