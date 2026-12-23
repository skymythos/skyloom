package observability

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return fn(request) }

func TestVictoriaBackendQueriesAttemptTraceAndAgentMetrics(t *testing.T) {
	var traceQuery string
	var traceDetailQueried bool
	var turnsQuery string
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body := `{"status":"success","data":{"result":[]}}`
		switch {
		case request.URL.Path == "/select/jaeger/api/traces":
			traceQuery = request.URL.Query().Get("tags")
			// Search results are intentionally partial. The backend must use the
			// trace ID to load the complete parent/child tree.
			body = `{"data":[{"traceID":"trace-1","spans":[` +
				`{"traceID":"trace-1","spanID":"session","operationName":"agent.session","references":[{"refType":"CHILD_OF","spanID":"stage"}],"startTime":1786528801200000,"duration":2500000,"processID":"p1","tags":[{"key":"fusion.worknode.id","type":"string","value":"code"}]}` +
				`],"processes":{"p1":{"serviceName":"fusion-runner-controller","tags":[]}}}]}`
		case request.URL.Path == "/select/jaeger/api/traces/trace-1":
			traceDetailQueried = true
			body = `{"data":[{"traceID":"trace-1","spans":[` +
				`{"traceID":"trace-1","spanID":"root","operationName":"task.run","references":[],"startTime":1786528800000000,"duration":5000000,"processID":"p1","tags":[{"key":"fusion.workspace.id","type":"string","value":"workspace-1"},{"key":"fusion.task.id","type":"string","value":"task-1"},{"key":"fusion.flow.id","type":"string","value":"delivery"},{"key":"fusion.task.status","type":"string","value":"completed"}]},` +
				`{"traceID":"trace-1","spanID":"stage","operationName":"stage.attempt","references":[{"refType":"CHILD_OF","spanID":"root"}],"startTime":1786528801000000,"duration":3000000,"processID":"p1","tags":[{"key":"fusion.worknode.id","type":"string","value":"code"},{"key":"fusion.stage.title","type":"string","value":"编码"},{"key":"fusion.stage.attempt","type":"int64","value":2}]},` +
				`{"traceID":"trace-1","spanID":"session","operationName":"agent.session","references":[{"refType":"CHILD_OF","spanID":"stage"}],"startTime":1786528801200000,"duration":2500000,"processID":"p1","tags":[{"key":"fusion.worknode.id","type":"string","value":"code"},{"key":"fusion.stage.attempt","type":"int64","value":2},{"key":"fusion.session.id","type":"string","value":"session-1"}]}` +
				`],"processes":{"p1":{"serviceName":"fusion-runner-controller","tags":[{"key":"service.name","type":"string","value":"fusion-runner-controller"}]}}}]}`
		case strings.Contains(request.URL.Query().Get("query"), "fusion_agent_turns_total"):
			turnsQuery = request.URL.Query().Get("query")
			body = `{"status":"success","data":{"result":[{"metric":{"fusion_work_node_id":"code"},"value":[1786528810,"3"]}]}}`
		case strings.Contains(request.URL.Query().Get("query"), "fusion_agent_tool_calls_total"):
			body = `{"status":"success","data":{"result":[{"metric":{"fusion_work_node_id":"code"},"value":[1786528810,"8"]}]}}`
		case strings.Contains(request.URL.Query().Get("query"), "fusion_agent_tokens_total"):
			body = `{"status":"success","data":{"result":[{"metric":{"fusion_work_node_id":"code"},"value":[1786528810,"1200"]}]}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})}
	backendValue, err := NewBackend(BackendConfig{Kind: "victoria", Endpoint: "http://victoria-traces:10428", MetricsEndpoint: "http://victoria-metrics:8428", HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	backend := backendValue.(*victoriaBackend)
	backend.now = func() time.Time { return time.Unix(1786528810, 0).UTC() }
	report, err := backend.QueryTask(context.Background(), TaskQuery{WorkspaceID: "workspace-1", TaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(traceQuery, `"fusion.workspace.id":"workspace-1"`) || !strings.Contains(traceQuery, `"fusion.task.id":"task-1"`) {
		t.Fatalf("trace tags = %q", traceQuery)
	}
	if !traceDetailQueried {
		t.Fatal("VictoriaTraces trace detail endpoint was not queried")
	}
	if !strings.Contains(turnsQuery, `sum(last_over_time(fusion_agent_turns_total{`) || !strings.Contains(turnsQuery, `[30d])) by (fusion_work_node_id)`) || strings.Contains(turnsQuery, `__name__`) {
		t.Fatalf("turns query = %q", turnsQuery)
	}
	if len(report.Trace.Spans) != 3 || report.Trace.Spans[1].Attempt != 2 || report.Trace.Spans[2].SessionID != "session-1" {
		t.Fatalf("trace = %+v", report.Trace)
	}
	want := map[string]float64{"agent.turns": 3, "tool.calls": 8, "llm.tokens": 1200}
	for _, series := range report.Metrics.Series {
		if value, ok := want[series.Name]; ok {
			if len(series.Points) != 1 || series.Points[0].Value != value || series.Points[0].WorkNodeID != "code" {
				t.Fatalf("series %s = %+v", series.Name, series.Points)
			}
			delete(want, series.Name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing VictoriaMetrics series: %v", want)
	}
	if len(report.Metrics.Warnings) != 1 || !strings.Contains(report.Metrics.Warnings[0], "VictoriaMetrics") {
		t.Fatalf("warnings = %v", report.Metrics.Warnings)
	}
}

func TestVictoriaBackendRequiresBothCommunityEndpoints(t *testing.T) {
	if _, err := NewBackend(BackendConfig{Kind: "victoria", Endpoint: "http://victoria-traces:10428"}); err == nil || !strings.Contains(err.Error(), "VictoriaMetrics") {
		t.Fatalf("error = %v", err)
	}
}
