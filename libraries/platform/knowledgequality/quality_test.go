package knowledgequality

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestExporterConfirmsLogBeforeMetrics(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		payload, _ := io.ReadAll(request.Body)
		paths = append(paths, request.URL.Path)
		switch request.URL.Path {
		case "/v1/logs":
			var decoded logspb.ExportLogsServiceRequest
			if err := proto.Unmarshal(payload, &decoded); err != nil || len(decoded.ResourceLogs) != 1 {
				t.Errorf("invalid OTLP log: %v", err)
			}
		case "/v1/metrics":
			var decoded metricspb.ExportMetricsServiceRequest
			if err := proto.Unmarshal(payload, &decoded); err != nil || len(decoded.ResourceMetrics) != 1 {
				t.Errorf("invalid OTLP metrics: %v", err)
			}
		}
	}))
	defer server.Close()
	exporter, err := New(t.Context(), Config{Enabled: true, Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err := exporter.Record(t.Context(), qualityEvent("event-1", "human", "v1", boolPointer(true))); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, ",") != "/v1/logs,/v1/metrics" {
		t.Fatalf("unexpected export order: %v", paths)
	}
}

func TestSessionFieldsAreLoggedWithoutMetricLabels(t *testing.T) {
	event := retrievalEvent("session-event", "session-evidence", time.Now().UTC())
	event.RunID = ""
	event.ConversationID, event.TurnID, event.ExecutionKind = "conversation-1", "turn-1", "assistant_chat"
	logs := logRequest(Config{}, event)
	attrs := logs.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Attributes
	values := map[string]string{}
	for _, attr := range attrs {
		values[attr.Key] = attr.Value.GetStringValue()
	}
	if values["fusion.conversation.id"] != event.ConversationID || values["fusion.turn.id"] != event.TurnID || values["fusion.execution.kind"] != event.ExecutionKind {
		t.Fatalf("session log context missing: %v", values)
	}
	metrics, err := json.Marshal(metricsRequest(Config{}, []Event{event}))
	if err != nil || strings.Contains(string(metrics), event.ConversationID) || strings.Contains(string(metrics), event.TurnID) {
		t.Fatalf("session identity entered metrics: %s err=%v", metrics, err)
	}
}

func TestExporterDoesNotEmitMetricsWhenLogFails(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		http.Error(writer, "offline", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	exporter, _ := New(t.Context(), Config{Enabled: true, Endpoint: server.URL, HTTPClient: server.Client()})
	if err := exporter.Record(t.Context(), qualityEvent("event-1", "human", "v1", boolPointer(true))); err == nil {
		t.Fatal("expected synchronous log failure")
	}
	if calls != 1 {
		t.Fatalf("metrics were emitted before log confirmation: %d calls", calls)
	}
}

func TestConfigFromStandardOTelEnvironment(t *testing.T) {
	values := map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT":     "http://collector:4318",
		"OTEL_SERVICE_NAME":               "control-plane",
		"OTEL_EXPORTER_OTLP_PROTOCOL":     "http/protobuf",
		"OTEL_EXPORTER_OTLP_HEADERS":      "authorization=Bearer%20secret,x-tenant=common",
		"OTEL_EXPORTER_OTLP_LOGS_HEADERS": "x-tenant=logs",
	}
	config := ConfigFromEnvironment(func(name string) (string, bool) { value, ok := values[name]; return value, ok })
	if !config.Enabled || config.Endpoint != "http://collector:4318" || config.ServiceName != "control-plane" {
		t.Fatalf("standard OTel environment was not honored: %#v", config)
	}
	if config.LogsProtocol != "http/protobuf" || config.Headers["authorization"] != "Bearer secret" || config.LogsHeaders["x-tenant"] != "logs" {
		t.Fatalf("standard protocol/headers not parsed: %#v", config)
	}
}

func TestStandardOTelDisableAndUnsupportedProtocol(t *testing.T) {
	for disabled, disabledValue := range map[string]string{"OTEL_SDK_DISABLED": "true", "OTEL_LOGS_EXPORTER": "none", "OTEL_METRICS_EXPORTER": "none"} {
		values := map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318", disabled: disabledValue}
		config := ConfigFromEnvironment(func(name string) (string, bool) { value, ok := values[name]; return value, ok })
		if config.Enabled {
			t.Errorf("%s did not disable quality exporter", disabled)
		}
	}
	if _, err := New(t.Context(), Config{Enabled: true, Endpoint: "http://collector:4317", LogsProtocol: "grpc", MetricsProtocol: "grpc"}); err == nil || !strings.Contains(err.Error(), "http/protobuf") {
		t.Fatalf("grpc protocol was not rejected: %v", err)
	}
}

func TestMetadataEventNamesAreAcceptedWithoutQualityScores(t *testing.T) {
	for _, name := range []string{"analysis.completed", "hook.completed", "hook.failed", "report.missing"} {
		event := Event{ID: "metadata-" + name, Version: 1, Name: name, At: time.Now().UTC(), WorkspaceID: "workspace-1", Source: "runtime", Outcome: "succeeded"}
		if err := validateEvent(event); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
		request := metricsRequest(Config{ServiceName: "test"}, []Event{event})
		for _, resource := range request.ResourceMetrics {
			for _, scope := range resource.ScopeMetrics {
				for _, metric := range scope.Metrics {
					if strings.Contains(metric.Name, "retrieval.recall") || strings.Contains(metric.Name, "answer.accuracy") {
						t.Errorf("metadata %s generated quality score %s", name, metric.Name)
					}
				}
			}
		}
	}
}

func TestReplaceSnapshotRestoresDurableWindowWithoutReplayingLogs(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { paths = append(paths, request.URL.Path) }))
	defer server.Close()
	exporter, _ := New(t.Context(), Config{Enabled: true, Endpoint: server.URL, HTTPClient: server.Client()})
	if err := exporter.ReplaceSnapshot(t.Context(), []Event{qualityEvent("persisted-1", "human", "v1", boolPointer(true))}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, ",") != "/v1/metrics" {
		t.Fatalf("durable snapshot replayed logs: %v", paths)
	}
}

func TestMetricsCarryNumeratorDenominatorUnknownAndEvaluatorIdentity(t *testing.T) {
	event := qualityEvent("evaluation-1", "human", "v7", nil)
	event.At = time.Date(2026, 9, 13, 8, 21, 0, 0, time.UTC)
	request := metricsRequest(Config{ServiceName: "test"}, []Event{event})
	metrics := request.ResourceMetrics[0].ScopeMetrics[0].Metrics
	names := map[string]bool{}
	var attributes any
	for _, metric := range metrics {
		names[metric.Name] = true
		if metric.Name == "fusion.knowledge.retrieval.recall.numerator" {
			attributes = metric.GetGauge().DataPoints[0].Attributes
			got := metric.GetGauge().DataPoints[0].TimeUnixNano
			want := uint64(time.Date(2026, 9, 13, 9, 0, 0, 0, time.UTC).UnixNano())
			if got != want {
				t.Errorf("window timestamp=%d want %d", got, want)
			}
		}
	}
	for _, name := range []string{"fusion.knowledge.retrieval.recall.numerator", "fusion.knowledge.retrieval.recall.denominator", "fusion.knowledge.retrieval.precision.numerator", "fusion.knowledge.retrieval.precision.denominator", "fusion.knowledge.answer.accuracy.numerator", "fusion.knowledge.answer.accuracy.denominator", "fusion.knowledge.evaluation.unknown"} {
		if !names[name] {
			t.Errorf("missing quality metric %s", name)
		}
	}
	encoded, _ := json.Marshal(attributes)
	if !strings.Contains(string(encoded), "human") || !strings.Contains(string(encoded), "v7") {
		t.Fatalf("evaluator source/version missing: %s", encoded)
	}
}

func TestSummarizeDeduplicatesAndSeparatesEvaluatorVersions(t *testing.T) {
	correct := qualityEvent("evaluation-1", "human", "v1", boolPointer(true))
	self := qualityEvent("evaluation-2", "agent_self_report", "v1", boolPointer(false))
	correct.EvidenceID = "evidence-1"
	self.EvidenceID = "evidence-2"
	m := Summarize([]Event{correct, correct, self})
	if m.AnswerAccuracy.Denominator != 0 {
		t.Fatalf("mixed evaluator series must be unknown: %#v", m.AnswerAccuracy)
	}
	series := EvaluationSeries([]Event{correct, self})
	if len(series) != 2 {
		t.Fatalf("expected separated evaluator series, got %d", len(series))
	}
	for _, events := range series {
		retrieval := retrievalEvent("retrieval", events[0].EvidenceID, events[0].At.Add(-time.Second))
		metric := Summarize(append(events, retrieval))
		if events[0].Source == "human" && (metric.AnswerAccuracy.Denominator != 1 || metric.AnswerAccuracy.Numerator != 1) {
			t.Fatalf("human accuracy wrong: %#v", metric)
		}
		if events[0].Source == "agent_self_report" && metric.AnswerAccuracy.Denominator != 0 {
			t.Fatalf("self report counted as accuracy: %#v", metric)
		}
	}
}

func TestSummarizeCoverageUsesSuccessfulRetrievalEvidence(t *testing.T) {
	now := time.Now().UTC()
	first := retrievalEvent("retrieval-1", "evidence-1", now)
	second := retrievalEvent("retrieval-2", "evidence-2", now)
	evaluation := qualityEvent("evaluation-1", "human", "v1", boolPointer(true))
	evaluation.EvidenceID = "evidence-1"
	evaluation.At = now.Add(time.Second)
	metrics := Summarize([]Event{first, second, evaluation})
	if metrics.EvaluationCoverage.Numerator != 1 || metrics.EvaluationCoverage.Denominator != 2 || metrics.EvaluationCoverage.Value == nil || *metrics.EvaluationCoverage.Value != 0.5 {
		t.Fatalf("evaluation coverage must include unevaluated retrieval: %#v", metrics.EvaluationCoverage)
	}
}

func TestSummarizeReportCoverageDeduplicatesByEvidence(t *testing.T) {
	now := time.Now().UTC()
	retrieval := retrievalEvent("retrieval-1", "evidence-1", now)
	report1 := Event{ID: "report-event-1", Version: 1, Name: "skill.reported", At: now.Add(time.Second), WorkspaceID: "workspace-1", RunID: "run-1", EvidenceID: "evidence-1", ReportID: "report-1", Source: "agent_self_report", Outcome: "succeeded"}
	report2 := report1
	report2.ID = "report-event-2"
	report2.ReportID = "report-2"
	report2.At = now.Add(2 * time.Second)
	metrics := Summarize([]Event{retrieval, report1, report2})
	if metrics.ReportCoverage.Numerator != 1 || metrics.ReportCoverage.Denominator != 1 || metrics.ReportCoverage.Value == nil || *metrics.ReportCoverage.Value != 1 {
		t.Fatalf("duplicate reports exceeded retrieval coverage: %#v", metrics.ReportCoverage)
	}
}

func TestSummarizeLatestReevaluationReplacesSameEvidence(t *testing.T) {
	now := time.Now().UTC()
	retrieval := retrievalEvent("retrieval-1", "evidence-1", now)
	older := qualityEvent("evaluation-old", "human", "v1", boolPointer(false))
	older.EvidenceID, older.At = "evidence-1", now.Add(time.Second)
	newer := qualityEvent("evaluation-new", "human", "v1", boolPointer(true))
	newer.EvidenceID, newer.At = "evidence-1", now.Add(2*time.Second)
	metrics := Summarize([]Event{retrieval, older, newer})
	if metrics.AnswerAccuracy.Numerator != 1 || metrics.AnswerAccuracy.Denominator != 1 {
		t.Fatalf("reevaluation accumulated instead of replacing: %#v", metrics.AnswerAccuracy)
	}
}

func TestLateCrossHourEvaluationUsesRetrievalWindow(t *testing.T) {
	retrievedAt := time.Date(2026, 9, 13, 8, 59, 0, 0, time.UTC)
	retrieval := retrievalEvent("retrieval-1", "evidence-1", retrievedAt)
	evaluation := qualityEvent("evaluation-1", "human", "v1", boolPointer(true))
	evaluation.EvidenceID = "evidence-1"
	evaluation.At = time.Date(2026, 9, 13, 9, 5, 0, 0, time.UTC)
	request := metricsRequest(Config{ServiceName: "test"}, []Event{retrieval, evaluation})
	for _, metric := range request.ResourceMetrics[0].ScopeMetrics[0].Metrics {
		if metric.Name != "fusion.knowledge.evaluation.coverage" {
			continue
		}
		points := metric.GetGauge().DataPoints
		if len(points) != 1 || points[0].GetAsDouble() != 1 || points[0].TimeUnixNano != uint64(time.Date(2026, 9, 13, 9, 0, 0, 0, time.UTC).UnixNano()) {
			t.Fatalf("late evaluation was not assigned to retrieval window: %#v", points)
		}
		return
	}
	t.Fatal("evaluation coverage metric missing")
}

func TestMetricsKeepWorkflowSeriesIndependent(t *testing.T) {
	now := time.Date(2026, 9, 13, 8, 10, 0, 0, time.UTC)
	a1 := retrievalEvent("a-r1", "a-e1", now)
	a1.FlowID, a1.FlowVersion = "flow-a", "v1"
	a2 := retrievalEvent("a-r2", "a-e2", now)
	a2.FlowID, a2.FlowVersion = "flow-a", "v1"
	aEval := qualityEvent("a-eval", "human", "v1", boolPointer(true))
	aEval.EvidenceID, aEval.FlowID, aEval.FlowVersion, aEval.At = "a-e1", "flow-a", "v1", now.Add(time.Minute)
	b1 := retrievalEvent("b-r1", "b-e1", now)
	b1.FlowID, b1.FlowVersion = "flow-b", "v2"
	bEval := qualityEvent("b-eval", "human", "v1", boolPointer(true))
	bEval.EvidenceID, bEval.FlowID, bEval.FlowVersion, bEval.At = "b-e1", "flow-b", "v2", now.Add(time.Minute)
	request := metricsRequest(Config{ServiceName: "test"}, []Event{a1, a2, aEval, b1, bEval})
	values := map[string]float64{}
	for _, metric := range request.ResourceMetrics[0].ScopeMetrics[0].Metrics {
		if metric.Name != "fusion.knowledge.evaluation.coverage" {
			continue
		}
		for _, point := range metric.GetGauge().DataPoints {
			flow := ""
			for _, attribute := range point.Attributes {
				if attribute.Key == "fusion.workflow.id" {
					flow = attribute.Value.GetStringValue()
				}
			}
			values[flow] = point.GetAsDouble()
		}
	}
	if values["flow-a"] != 0.5 || values["flow-b"] != 1 {
		t.Fatalf("workflow series mixed: %#v", values)
	}
}

func TestMetricsSeparateSessionKindsAndKeepWorkflowLabels(t *testing.T) {
	now := time.Date(2026, 9, 13, 8, 10, 0, 0, time.UTC)
	workflow := retrievalEvent("workflow", "workflow-evidence", now)
	chat1 := retrievalEvent("chat-1", "chat-evidence-1", now)
	chat2 := retrievalEvent("chat-2", "chat-evidence-2", now)
	agent := retrievalEvent("agent", "agent-evidence", now)
	chat1.ExecutionKind, chat2.ExecutionKind, agent.ExecutionKind = "assistant_chat", "assistant_chat", "agent_session"
	correct := true
	eval := qualityEvent("chat-eval", "human", "v1", &correct)
	eval.EvidenceID, eval.ExecutionKind, eval.At = chat1.EvidenceID, chat1.ExecutionKind, now.Add(time.Minute)
	request := metricsRequest(Config{ServiceName: "test"}, []Event{workflow, chat1, chat2, agent, eval})
	values := map[string]float64{}
	for _, metric := range request.ResourceMetrics[0].ScopeMetrics[0].Metrics {
		if metric.Name != "fusion.knowledge.evaluation.coverage" {
			continue
		}
		for _, point := range metric.GetGauge().DataPoints {
			kind := "workflow"
			for _, attribute := range point.Attributes {
				if attribute.Key == "fusion.execution.kind" {
					kind = attribute.Value.GetStringValue()
				}
			}
			values[kind] = point.GetAsDouble()
		}
	}
	if len(values) != 3 || values["assistant_chat"] != 0.5 || values["agent_session"] != 0 || values["workflow"] != 0 {
		t.Fatalf("execution series mixed: %#v", values)
	}
	if kind := metricExecutionKind(Event{ExecutionKind: "unbounded-user-value"}); kind != "" {
		t.Fatalf("unbounded metric label=%q", kind)
	}
}

func TestReplaceSnapshotRejectsUnboundedHistory(t *testing.T) {
	exporter := &Exporter{config: Config{Enabled: true}, events: map[string]Event{}}
	events := make([]Event, MaxSnapshotEvents+1)
	base := retrievalEvent("event", "evidence", time.Now().UTC())
	for index := range events {
		events[index] = base
		events[index].ID = fmt.Sprintf("event-%d", index)
	}
	if err := exporter.ReplaceSnapshot(t.Context(), events); err == nil || !strings.Contains(err.Error(), "100000") {
		t.Fatalf("expected explicit snapshot bound error, got %v", err)
	}
}

func TestGreptimeQueryDecodesTypedEvent(t *testing.T) {
	event := qualityEvent("event-1", "human", "v1", boolPointer(true))
	encoded, _ := json.Marshal(event)
	quoted, _ := json.Marshal(string(encoded))
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_ = request.ParseForm()
		if !strings.Contains(request.FormValue("sql"), "workspace_id = 'workspace-1'") {
			t.Errorf("unsafe query: %s", request.FormValue("sql"))
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"code":0,"output":[{"records":{"schema":{"column_schemas":[{"name":"event_json"}]},"rows":[[` + string(quoted) + `]]}}]}`))
	}))
	defer server.Close()
	backend, err := NewGreptimeDB(GreptimeConfig{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	events, err := backend.Query(t.Context(), Query{WorkspaceID: "workspace-1", From: time.Now().Add(-time.Hour), To: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ID != "event-1" {
		t.Fatalf("unexpected events: %#v", events)
	}
}

func qualityEvent(id, source, version string, correct *bool) Event {
	total := 2
	return Event{ID: id, Version: 1, Name: "evaluation.completed", At: time.Now().UTC(), WorkspaceID: "workspace-1", RunID: "run-1", Source: source, Outcome: "succeeded", Evaluation: &Evaluation{Source: source, Version: version, K: 2, RelevantRetrieved: 1, RelevantTotal: &total, RetrievedJudged: 2, AnswerCorrect: correct}}
}
func boolPointer(value bool) *bool { return &value }

func retrievalEvent(id, evidenceID string, at time.Time) Event {
	return Event{ID: id, Version: 1, Name: "retrieval.completed", At: at, WorkspaceID: "workspace-1", RunID: "run-1", EvidenceID: evidenceID, Source: "runtime", Outcome: "succeeded", Hits: []Hit{{DocumentID: "doc-1", Rank: 1}}}
}
