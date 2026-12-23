package response

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestOKWritesStableEnvelopeAndPrivateHeaders(t *testing.T) {
	recorder := httptest.NewRecorder()

	OK(recorder, httptest.NewRequest(http.MethodGet, "/", nil), map[string]string{"taskId": "task-1"})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var got struct {
		Code  string          `json:"code"`
		Info  string          `json:"info"`
		Data  json.RawMessage `json:"data"`
		Total *int            `json:"total"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Code != "ok" || got.Info != "" || string(got.Data) != `{"taskId":"task-1"}` || got.Total != nil {
		t.Fatalf("unexpected envelope: code=%q info=%q data=%s total=%v", got.Code, got.Info, got.Data, got.Total)
	}
}

func TestListWritesExactTotal(t *testing.T) {
	recorder := httptest.NewRecorder()

	List(recorder, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, []string{"a", "b"}, 2)

	var got struct {
		Data  []string `json:"data"`
		Total int      `json:"total"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got.Data) != 2 || got.Total != 2 {
		t.Fatalf("list = %#v total = %d", got.Data, got.Total)
	}
}

func TestListPageWritesNextCursorOnlyWhenMorePagesExist(t *testing.T) {
	recorder := httptest.NewRecorder()
	ListPage(recorder, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, []string{"a"}, 1, "next")
	if body := recorder.Body.String(); !strings.Contains(body, `"total":1,"nextCursor":"next"`) {
		t.Fatalf("page = %s", body)
	}
	recorder = httptest.NewRecorder()
	ListPage(recorder, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, []string{"a"}, 1, "")
	if body := recorder.Body.String(); strings.Contains(body, "nextCursor") || !strings.Contains(body, `"total":1`) {
		t.Fatalf("last page = %s", body)
	}
}

func TestFailureInjectsTrustedTraceIDWithoutMutatingCallerData(t *testing.T) {
	spanContext := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, TraceFlags: trace.FlagsSampled})
	request := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(trace.ContextWithSpanContext(context.Background(), spanContext))
	recorder := httptest.NewRecorder()
	data := map[string]any{"currentRevision": 4, "traceId": "untrusted"}

	Failure(recorder, request, Fault{Status: http.StatusConflict, Code: "workflow.flow.revision_conflict", Info: "The flow has changed since it was loaded.", Data: data})

	if data["traceId"] != "untrusted" {
		t.Fatalf("caller data was mutated: %#v", data)
	}
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want conflict", recorder.Code)
	}
	var got struct {
		Code string         `json:"code"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Code != "workflow.flow.revision_conflict" || got.Data["traceId"] != spanContext.TraceID().String() || got.Data["currentRevision"] != float64(4) {
		t.Fatalf("unexpected failure: %#v", got)
	}
	if recorder.Header().Get("X-Trace-Id") != spanContext.TraceID().String() {
		t.Fatalf("X-Trace-Id = %q", recorder.Header().Get("X-Trace-Id"))
	}
}

func TestOKUsesObjectForNilData(t *testing.T) {
	recorder := httptest.NewRecorder()
	OK(recorder, httptest.NewRequest(http.MethodGet, "/", nil), nil)
	var got map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if string(got["data"]) != "{}" {
		t.Fatalf("data = %s, want {}", got["data"])
	}
}
