package knowledgequality

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logdata "go.opentelemetry.io/proto/otlp/logs/v1"
	metricsdata "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

type Config struct {
	Enabled                                 bool
	Endpoint, LogsEndpoint, MetricsEndpoint string
	LogsProtocol, MetricsProtocol           string
	Database, ServiceName, ServiceVersion   string
	Headers                                 map[string]string
	LogsHeaders, MetricsHeaders             map[string]string
	CaptureContent                          bool
	HTTPClient                              *http.Client
}

func ConfigFromEnvironment(lookup func(string) (string, bool)) Config {
	get := func(name string) string { value, _ := lookup(name); return strings.TrimSpace(value) }
	enabledValue := get("FUSION_KNOWLEDGE_QUALITY_ENABLED")
	enabled, _ := strconv.ParseBool(enabledValue)
	disabled, _ := strconv.ParseBool(get("OTEL_SDK_DISABLED"))
	capture, _ := strconv.ParseBool(get("FUSION_KNOWLEDGE_QUALITY_CAPTURE_CONTENT"))
	endpoint := get("FUSION_KNOWLEDGE_QUALITY_OTLP_ENDPOINT")
	if endpoint == "" {
		endpoint = get("OTEL_EXPORTER_OTLP_ENDPOINT")
	}
	logsEndpoint := get("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT")
	metricsEndpoint := get("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT")
	commonProtocol := strings.ToLower(get("OTEL_EXPORTER_OTLP_PROTOCOL"))
	logsProtocol := strings.ToLower(get("OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"))
	if logsProtocol == "" {
		logsProtocol = commonProtocol
	}
	metricsProtocol := strings.ToLower(get("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"))
	if metricsProtocol == "" {
		metricsProtocol = commonProtocol
	}
	if enabledValue == "" {
		enabled = endpoint != "" || logsEndpoint != "" || metricsEndpoint != ""
	}
	if disabled || strings.EqualFold(get("OTEL_LOGS_EXPORTER"), "none") || strings.EqualFold(get("OTEL_METRICS_EXPORTER"), "none") {
		enabled = false
	}
	commonHeaders := parseOTelHeaders(get("OTEL_EXPORTER_OTLP_HEADERS"))
	return Config{Enabled: enabled, Endpoint: endpoint, LogsEndpoint: logsEndpoint, MetricsEndpoint: metricsEndpoint, LogsProtocol: logsProtocol, MetricsProtocol: metricsProtocol, Headers: commonHeaders, LogsHeaders: parseOTelHeaders(get("OTEL_EXPORTER_OTLP_LOGS_HEADERS")), MetricsHeaders: parseOTelHeaders(get("OTEL_EXPORTER_OTLP_METRICS_HEADERS")), Database: get("FUSION_KNOWLEDGE_QUALITY_DATABASE"), ServiceName: get("OTEL_SERVICE_NAME"), ServiceVersion: get("FUSION_SERVICE_VERSION"), CaptureContent: capture}
}

type Exporter struct {
	config Config
	client *http.Client
	mu     sync.Mutex
	events map[string]Event
	closed bool
}

const MaxSnapshotEvents = 100_000

func New(_ context.Context, config Config) (*Exporter, error) {
	if !config.Enabled {
		return &Exporter{config: config, events: map[string]Event{}}, nil
	}
	config.LogsEndpoint = signalEndpoint(config.LogsEndpoint, config.Endpoint, "/v1/logs")
	config.MetricsEndpoint = signalEndpoint(config.MetricsEndpoint, config.Endpoint, "/v1/metrics")
	for _, protocol := range []string{config.LogsProtocol, config.MetricsProtocol} {
		if protocol != "" && protocol != "http/protobuf" {
			return nil, fmt.Errorf("knowledge quality exporter only supports OTLP http/protobuf, got %q", protocol)
		}
	}
	config.LogsHeaders = mergeHeaders(config.Headers, config.LogsHeaders)
	config.MetricsHeaders = mergeHeaders(config.Headers, config.MetricsHeaders)
	for _, endpoint := range []string{config.LogsEndpoint, config.MetricsEndpoint} {
		parsed, err := url.Parse(endpoint)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
			return nil, errors.New("knowledge quality OTLP endpoint must be a safe HTTP(S) URL")
		}
	}
	if config.ServiceName == "" {
		config.ServiceName = "fusion-knowledge-quality"
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(10 * time.Second)
	}
	return &Exporter{config: config, client: client, events: map[string]Event{}}, nil
}

func (exporter *Exporter) Record(ctx context.Context, event Event) error {
	if exporter == nil || !exporter.config.Enabled {
		return nil
	}
	if err := validateEvent(event); err != nil {
		return err
	}
	exporter.mu.Lock()
	defer exporter.mu.Unlock()
	if exporter.closed {
		return errors.New("knowledge quality exporter is shut down")
	}
	key := event.WorkspaceID + "\x00" + event.ID
	if _, exists := exporter.events[key]; !exists && len(exporter.events) >= MaxSnapshotEvents {
		return fmt.Errorf("knowledge quality snapshot exceeds %d events", MaxSnapshotEvents)
	}
	if err := exporter.export(ctx, exporter.config.LogsEndpoint, exporter.config.LogsHeaders, logRequest(exporter.config, event)); err != nil {
		return err
	}
	exporter.events[key] = event
	return exporter.exportMetrics(ctx)
}

func (exporter *Exporter) Flush(ctx context.Context) error {
	if exporter == nil || !exporter.config.Enabled {
		return nil
	}
	exporter.mu.Lock()
	defer exporter.mu.Unlock()
	if exporter.closed {
		return errors.New("knowledge quality exporter is shut down")
	}
	return exporter.exportMetrics(ctx)
}

// ReplaceSnapshot restores the latest durable analysis window after process
// restart and exports a corrected idempotent Gauge snapshot. It does not emit
// event Logs: those remain owned by the caller's durable outbox.
func (exporter *Exporter) ReplaceSnapshot(ctx context.Context, events []Event) error {
	if exporter == nil || !exporter.config.Enabled {
		return nil
	}
	replacement := make(map[string]Event, len(events))
	for _, event := range events {
		if err := validateEvent(event); err != nil {
			return err
		}
		key := event.WorkspaceID + "\x00" + event.ID
		if existing, ok := replacement[key]; !ok || event.At.After(existing.At) {
			replacement[key] = event
		}
		if len(replacement) > MaxSnapshotEvents {
			return fmt.Errorf("knowledge quality snapshot exceeds %d events", MaxSnapshotEvents)
		}
	}
	exporter.mu.Lock()
	defer exporter.mu.Unlock()
	if exporter.closed {
		return errors.New("knowledge quality exporter is shut down")
	}
	exporter.events = replacement
	return exporter.exportMetrics(ctx)
}

func (exporter *Exporter) Shutdown(ctx context.Context) error {
	if exporter == nil || !exporter.config.Enabled {
		return nil
	}
	exporter.mu.Lock()
	defer exporter.mu.Unlock()
	if exporter.closed {
		return nil
	}
	err := exporter.exportMetrics(ctx)
	exporter.closed = true
	return err
}

func validateEvent(event Event) error {
	if strings.TrimSpace(event.ID) == "" || event.Version <= 0 || strings.TrimSpace(event.Name) == "" || event.At.IsZero() || strings.TrimSpace(event.WorkspaceID) == "" {
		return errors.New("knowledge quality event requires id, version, name, time and workspace")
	}
	if strings.ContainsAny(event.ID+event.WorkspaceID, "\r\n\x00") {
		return errors.New("knowledge quality event identity contains invalid characters")
	}
	if !allowedEventNames[event.Name] || !allowedSources[event.Source] || !allowedOutcomes[event.Outcome] {
		return errors.New("knowledge quality event name, source or outcome is unsupported")
	}
	return nil
}

var allowedEventNames = map[string]bool{
	"retrieval.completed": true, "retrieval.failed": true,
	"skill.reported": true, "evaluation.completed": true,
	"analysis.completed": true, "hook.completed": true,
	"hook.failed": true, "report.missing": true,
}
var allowedSources = map[string]bool{"runtime": true, "agent_self_report": true, "human": true, "rule": true, "model": true}
var allowedOutcomes = map[string]bool{"succeeded": true, "failed": true}

func (exporter *Exporter) exportMetrics(ctx context.Context) error {
	all := make([]Event, 0, len(exporter.events))
	for _, event := range exporter.events {
		all = append(all, event)
	}
	request := metricsRequest(exporter.config, all)
	if len(request.ResourceMetrics) == 0 {
		return nil
	}
	return exporter.export(ctx, exporter.config.MetricsEndpoint, exporter.config.MetricsHeaders, request)
}

func (exporter *Exporter) export(ctx context.Context, endpoint string, headers map[string]string, message proto.Message) error {
	payload, err := proto.Marshal(message)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-protobuf")
	if exporter.config.Database != "" {
		request.Header.Set("X-Greptime-DB-Name", exporter.config.Database)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := exporter.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("knowledge quality OTLP export returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

func resource(config Config) *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{kv("service.name", config.ServiceName), kv("service.version", config.ServiceVersion)}}
}
func kv(key, value string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: value}}}
}

func logRequest(config Config, event Event) *logspb.ExportLogsServiceRequest {
	encoded, _ := json.Marshal(event)
	attrs := []*commonpb.KeyValue{kv("fusion.knowledge.event_id", event.ID), kv("fusion.knowledge.event_name", event.Name), kv("fusion.knowledge.schema_version", strconv.Itoa(event.Version)), kv("fusion.organization.id", event.OrganizationID), kv("fusion.workspace.id", event.WorkspaceID), kv("fusion.task.id", event.TaskID), kv("fusion.run.id", event.RunID), kv("fusion.knowledge.source", event.Source), kv("fusion.knowledge.outcome", event.Outcome), kv("fusion.knowledge.event_json", string(encoded))}
	if event.ConversationID != "" {
		attrs = append(attrs, kv("fusion.conversation.id", event.ConversationID), kv("fusion.turn.id", event.TurnID), kv("fusion.execution.kind", event.ExecutionKind))
	}
	record := &logdata.LogRecord{TimeUnixNano: uint64(event.At.UnixNano()), ObservedTimeUnixNano: uint64(time.Now().UTC().UnixNano()), Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: event.Name}}, Attributes: attrs}
	if trace, err := hex.DecodeString(event.TraceID); err == nil && len(trace) == 16 {
		record.TraceId = trace
	}
	if span, err := hex.DecodeString(event.SpanID); err == nil && len(span) == 8 {
		record.SpanId = span
	}
	return &logspb.ExportLogsServiceRequest{ResourceLogs: []*logdata.ResourceLogs{{
		Resource: resource(config),
		ScopeLogs: []*logdata.ScopeLogs{{
			Scope:      &commonpb.InstrumentationScope{Name: "github.com/SkyMythos-ai/fusion-harness/libraries/knowledgequality"},
			LogRecords: []*logdata.LogRecord{record},
		}},
	}}}
}

func metricsRequest(config Config, events []Event) *metricspb.ExportMetricsServiceRequest {
	metrics := []*metricsdata.Metric{}
	retrievalWindows := map[string]time.Time{}
	for _, event := range events {
		if !isRetrieval(event) || event.EvidenceID == "" {
			continue
		}
		key := event.WorkspaceID + "\x00" + event.EvidenceID
		window := event.At.UTC().Truncate(time.Hour)
		if existing, ok := retrievalWindows[key]; !ok || window.Before(existing) {
			retrievalWindows[key] = window
		}
	}
	byWindow := map[time.Time][]Event{}
	for _, event := range events {
		start := event.At.UTC().Truncate(time.Hour)
		if event.EvidenceID != "" && !isRetrieval(event) {
			if retrievalWindow, ok := retrievalWindows[event.WorkspaceID+"\x00"+event.EvidenceID]; ok {
				start = retrievalWindow
			}
		}
		byWindow[start] = append(byWindow[start], event)
	}
	appendSeries := func(items []Event, timestamp uint64) {
		m := Summarize(items)
		attrs := metricAttributes(items)
		metrics = append(metrics, gauge("fusion.knowledge.retrieval.recall", m.Recall, attrs, timestamp)...)
		metrics = append(metrics, gauge("fusion.knowledge.retrieval.precision", m.Precision, attrs, timestamp)...)
		metrics = append(metrics, gauge("fusion.knowledge.answer.accuracy", m.AnswerAccuracy, attrs, timestamp)...)
		metrics = append(metrics, gauge("fusion.knowledge.evaluation.coverage", m.EvaluationCoverage, attrs, timestamp)...)
		metrics = append(metrics, intGauge("fusion.knowledge.evaluation.samples", int64(m.EvaluationCoverage.Numerator), attrs, timestamp), intGauge("fusion.knowledge.evaluation.unknown", int64(m.EvaluationCoverage.Denominator-m.EvaluationCoverage.Numerator), attrs, timestamp))
	}
	for windowStart, windowEvents := range byWindow {
		timestamp := uint64(windowStart.Add(time.Hour).UnixNano())
		byScope := map[string][]Event{}
		for _, event := range windowEvents {
			key := strings.Join([]string{event.WorkspaceID, event.FlowID, event.FlowVersion, metricExecutionKind(event)}, "\x00")
			byScope[key] = append(byScope[key], event)
		}
		for _, scopedEvents := range byScope {
			global := Summarize(scopedEvents)
			attrs := metricScopeAttributes(scopedEvents)
			metrics = append(metrics, gauge("fusion.knowledge.report.coverage", global.ReportCoverage, attrs, timestamp)...)
			series := EvaluationSeries(scopedEvents)
			if len(series) == 0 {
				if global.Queries > 0 {
					appendSeries(scopedEvents, timestamp)
				}
				continue
			}
			for _, evaluationEvents := range series {
				combined := append([]Event{}, evaluationEvents...)
				for _, event := range scopedEvents {
					if isRetrieval(event) {
						combined = append(combined, event)
					}
				}
				appendSeries(combined, timestamp)
			}
		}
	}
	if len(metrics) == 0 {
		return &metricspb.ExportMetricsServiceRequest{}
	}
	metrics = mergeGaugeMetrics(metrics)
	return &metricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricsdata.ResourceMetrics{{
		Resource: resource(config),
		ScopeMetrics: []*metricsdata.ScopeMetrics{{
			Scope:   &commonpb.InstrumentationScope{Name: "github.com/SkyMythos-ai/fusion-harness/libraries/knowledgequality"},
			Metrics: metrics,
		}},
	}}}
}

func mergeGaugeMetrics(metrics []*metricsdata.Metric) []*metricsdata.Metric {
	byName := map[string]*metricsdata.Metric{}
	order := make([]string, 0, len(metrics))
	for _, current := range metrics {
		existing, ok := byName[current.Name]
		if !ok {
			byName[current.Name] = current
			order = append(order, current.Name)
			continue
		}
		if existingGauge, currentGauge := existing.GetGauge(), current.GetGauge(); existingGauge != nil && currentGauge != nil {
			existingGauge.DataPoints = append(existingGauge.DataPoints, currentGauge.DataPoints...)
		}
	}
	result := make([]*metricsdata.Metric, 0, len(order))
	for _, name := range order {
		result = append(result, byName[name])
	}
	return result
}

func metricAttributes(events []Event) []*commonpb.KeyValue {
	if len(events) == 0 {
		return nil
	}
	var evaluation *Evaluation
	for _, event := range events {
		if event.Evaluation != nil {
			evaluation = event.Evaluation
			break
		}
	}
	if evaluation == nil {
		evaluation = &Evaluation{Source: "unassigned", Version: "unassigned"}
	}
	return append(metricScopeAttributes(events), kv("fusion.knowledge.evaluation.source", evaluation.Source), kv("fusion.knowledge.evaluator.version", evaluation.Version), kv("fusion.knowledge.dataset.version", evaluation.DatasetVersion), kv("fusion.knowledge.evaluation.k", strconv.Itoa(evaluation.K)))
}

func metricScopeAttributes(events []Event) []*commonpb.KeyValue {
	if len(events) == 0 {
		return nil
	}
	attrs := []*commonpb.KeyValue{kv("fusion.workspace.id", events[0].WorkspaceID), kv("fusion.workflow.id", events[0].FlowID), kv("fusion.workflow.version", events[0].FlowVersion), kv("fusion.knowledge.aggregation", "hour")}
	if kind := metricExecutionKind(events[0]); kind != "" {
		attrs = append(attrs, kv("fusion.execution.kind", kind))
	}
	return attrs
}

// metricExecutionKind 仅为会话追加有界标签，历史 Workflow 标签保持兼容。
func metricExecutionKind(event Event) string {
	switch event.ExecutionKind {
	case "assistant_chat", "agent_session":
		return event.ExecutionKind
	default:
		return ""
	}
}
func gauge(name string, ratio Ratio, attrs []*commonpb.KeyValue, now uint64) []*metricsdata.Metric {
	result := []*metricsdata.Metric{intGauge(name+".numerator", int64(ratio.Numerator), attrs, now), intGauge(name+".denominator", int64(ratio.Denominator), attrs, now)}
	if ratio.Value != nil {
		result = append(result, floatGauge(name, *ratio.Value, attrs, now))
	}
	return result
}
func intGauge(name string, value int64, attrs []*commonpb.KeyValue, now uint64) *metricsdata.Metric {
	return &metricsdata.Metric{Name: name, Data: &metricsdata.Metric_Gauge{Gauge: &metricsdata.Gauge{DataPoints: []*metricsdata.NumberDataPoint{{TimeUnixNano: now, Attributes: attrs, Value: &metricsdata.NumberDataPoint_AsInt{AsInt: value}}}}}}
}
func floatGauge(name string, value float64, attrs []*commonpb.KeyValue, now uint64) *metricsdata.Metric {
	return &metricsdata.Metric{Name: name, Data: &metricsdata.Metric_Gauge{Gauge: &metricsdata.Gauge{DataPoints: []*metricsdata.NumberDataPoint{{TimeUnixNano: now, Attributes: attrs, Value: &metricsdata.NumberDataPoint_AsDouble{AsDouble: value}}}}}}
}

func signalEndpoint(specific, common, path string) string {
	if strings.TrimSpace(specific) != "" {
		return strings.TrimRight(specific, "/")
	}
	return strings.TrimRight(common, "/") + path
}

func parseOTelHeaders(encoded string) map[string]string {
	result := map[string]string{}
	for _, item := range strings.Split(encoded, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok || strings.TrimSpace(key) == "" {
			continue
		}
		decodedKey, keyErr := url.QueryUnescape(strings.TrimSpace(key))
		decodedValue, valueErr := url.QueryUnescape(strings.TrimSpace(value))
		if keyErr == nil && valueErr == nil {
			result[decodedKey] = decodedValue
		}
	}
	return result
}

func mergeHeaders(common, specific map[string]string) map[string]string {
	result := make(map[string]string, len(common)+len(specific))
	for key, value := range common {
		result[key] = value
	}
	for key, value := range specific {
		result[key] = value
	}
	return result
}
