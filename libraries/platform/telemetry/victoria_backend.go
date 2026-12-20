package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

// victoriaBackend keeps VictoriaTraces and VictoriaMetrics behind Fusion's
// stable task observability contract. Trace is the source of execution shape;
// VictoriaMetrics replaces the trace-derived counters when exported metric
// samples are available.
type victoriaBackend struct {
	tracesEndpoint  string
	metricsEndpoint string
	client          *http.Client
	now             func() time.Time
}

func newVictoriaBackend(config BackendConfig) (*victoriaBackend, error) {
	tracesEndpoint, err := safeBaseURL(config.Endpoint, "VictoriaTraces query")
	if err != nil {
		return nil, err
	}
	metricsEndpoint := strings.TrimSpace(config.MetricsEndpoint)
	if metricsEndpoint == "" {
		return nil, errors.New("VictoriaMetrics query endpoint is required")
	}
	metricsEndpoint, err = safeBaseURL(metricsEndpoint, "VictoriaMetrics query")
	if err != nil {
		return nil, err
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(10 * time.Second)
	}
	return &victoriaBackend{tracesEndpoint: tracesEndpoint, metricsEndpoint: metricsEndpoint, client: client, now: time.Now}, nil
}

func safeBaseURL(raw, label string) (string, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("%s endpoint must be a safe HTTP(S) base URL", label)
	}
	return endpoint, nil
}

func (backend *victoriaBackend) QueryTask(ctx context.Context, query TaskQuery) (Report, error) {
	if err := ValidateTaskQuery(query); err != nil {
		return Report{}, err
	}
	stored, err := backend.queryTraces(ctx, query)
	if err != nil {
		return Report{}, err
	}
	report, err := ReportFromStoredSpans(query.TaskID, "VictoriaTraces", stored)
	if err != nil {
		return Report{}, err
	}
	series, metricErr := backend.queryMetrics(ctx, query, report.Overview)
	if metricErr != nil {
		report.Metrics.Availability = AvailabilityDegraded
		report.Metrics.Warnings = append(report.Metrics.Warnings, "VictoriaMetrics 查询失败；当前 Metrics 由 Trace 投影: "+metricErr.Error())
		return report, nil
	}
	if len(series) > 0 {
		report.Metrics.Series = mergeVictoriaSeries(report.Metrics.Series, series)
		report.Metrics.Warnings = []string{"Agent Metrics 来自 VictoriaMetrics；耗时与成本继续由 VictoriaTraces Span 投影"}
	}
	return report, nil
}

func (backend *victoriaBackend) queryTraces(ctx context.Context, query TaskQuery) ([]StoredSpan, error) {
	tags, _ := json.Marshal(map[string]string{"fusion.workspace.id": query.WorkspaceID, "fusion.task.id": query.TaskID})
	values := url.Values{
		"service": {"fusion-runner-controller"},
		"tags":    {string(tags)},
		"start":   {strconv.FormatInt(backend.now().Add(-90*24*time.Hour).UnixMicro(), 10)},
		"end":     {strconv.FormatInt(backend.now().Add(time.Minute).UnixMicro(), 10)},
		"limit":   {"100"},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, backend.tracesEndpoint+"/select/jaeger/api/traces?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	response, err := backend.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query VictoriaTraces telemetry: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := safeio.ReadPrefix(response.Body, 4<<10)
		return nil, fmt.Errorf("query VictoriaTraces telemetry returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	var searchResult jaegerTraceResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(&searchResult); err != nil {
		return nil, fmt.Errorf("decode VictoriaTraces response: %w", err)
	}
	// VictoriaTraces' Jaeger search endpoint may return only the spans that
	// matched the tag index. Treating that response as the complete trace makes
	// long-running tasks lose already-finished parents after index compaction.
	// Resolve every search hit through the trace-by-ID endpoint before
	// projecting the task report.
	traceIDs := make([]string, 0, len(searchResult.Data))
	seen := make(map[string]struct{}, len(searchResult.Data))
	for _, item := range searchResult.Data {
		traceID := item.TraceID
		if traceID == "" && len(item.Spans) > 0 {
			traceID = item.Spans[0].TraceID
		}
		if traceID == "" {
			continue
		}
		if _, exists := seen[traceID]; exists {
			continue
		}
		seen[traceID] = struct{}{}
		traceIDs = append(traceIDs, traceID)
	}
	var complete jaegerTraceResponse
	for _, traceID := range traceIDs {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, backend.tracesEndpoint+"/select/jaeger/api/traces/"+url.PathEscape(traceID), nil)
		if err != nil {
			return nil, err
		}
		response, err := backend.client.Do(request)
		if err != nil {
			return nil, fmt.Errorf("read VictoriaTraces trace %s: %w", traceID, err)
		}
		if response.StatusCode != http.StatusOK {
			body, _ := safeio.ReadPrefix(response.Body, 4<<10)
			response.Body.Close()
			return nil, fmt.Errorf("read VictoriaTraces trace %s returned %s: %s", traceID, response.Status, strings.TrimSpace(string(body)))
		}
		var detail jaegerTraceResponse
		decodeErr := json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(&detail)
		response.Body.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("decode VictoriaTraces trace %s: %w", traceID, decodeErr)
		}
		complete.Data = append(complete.Data, detail.Data...)
	}
	return storedSpansFromJaeger(complete), nil
}

func storedSpansFromJaeger(result jaegerTraceResponse) []StoredSpan {
	var stored []StoredSpan
	for _, trace := range result.Data {
		for _, span := range trace.Spans {
			attributes := map[string]string{}
			status := "ok"
			for _, tag := range span.Tags {
				attributes[tag.Key] = tag.stringValue()
				if tag.Key == "otel.status_code" && strings.Contains(strings.ToUpper(attributes[tag.Key]), "ERROR") || tag.Key == "error" && attributes[tag.Key] == "true" {
					status = "error"
				}
			}
			if process, ok := trace.Processes[span.ProcessID]; ok {
				for _, tag := range process.Tags {
					if _, exists := attributes[tag.Key]; !exists {
						attributes[tag.Key] = tag.stringValue()
					}
				}
			}
			parentID := ""
			links := []SpanLink{}
			for _, reference := range span.References {
				if reference.SpanID == "" {
					continue
				}
				referenceTraceID := reference.TraceID
				if referenceTraceID == "" {
					referenceTraceID = span.TraceID
				}
				if reference.RefType == "CHILD_OF" && referenceTraceID == span.TraceID && parentID == "" {
					parentID = reference.SpanID
				} else {
					links = append(links, SpanLink{TraceID: referenceTraceID, SpanID: reference.SpanID, Attributes: map[string]string{"reference.type": reference.RefType}})
				}
			}
			startedAt := time.UnixMicro(span.StartTime).UTC()
			stored = append(stored, StoredSpan{Links: &links, TraceID: span.TraceID, SpanID: span.SpanID, ParentSpanID: parentID, Name: span.OperationName, Status: status, StartedAt: startedAt, EndedAt: startedAt.Add(time.Duration(span.Duration) * time.Microsecond), Attributes: attributes})
		}
	}
	return stored
}

type jaegerTraceResponse struct {
	Data []struct {
		TraceID string
		Spans   []struct {
			TraceID, SpanID, OperationName, ProcessID string
			References                                []struct{ RefType, TraceID, SpanID string }
			StartTime, Duration                       int64
			Tags                                      []jaegerTag
		}
		Processes map[string]struct {
			ServiceName string
			Tags        []jaegerTag
		}
	}
}

type jaegerTag struct {
	Key, Type string
	Value     json.RawMessage
}

func (tag jaegerTag) stringValue() string {
	var value string
	if json.Unmarshal(tag.Value, &value) == nil {
		return value
	}
	return strings.TrimSpace(string(tag.Value))
}

type victoriaMetricResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Value  []json.RawMessage `json:"value"`
		} `json:"result"`
	} `json:"data"`
	Error string `json:"error"`
}

func (backend *victoriaBackend) queryMetrics(ctx context.Context, query TaskQuery, overview Overview) ([]Series, error) {
	definitions := []struct{ metric, canonical, unit string }{
		{"fusion_agent_turns_total", "agent.turns", "count"},
		{"fusion_agent_tool_calls_total", "tool.calls", "count"},
		{"fusion_agent_tokens_total", "llm.tokens", "token"},
	}
	titles := map[string]string{}
	for _, stage := range overview.WorkNodes {
		titles[stage.WorkNodeID] = stage.Title
	}
	var series []Series
	for _, definition := range definitions {
		// Completed Agent tasks stop exporting counters. An instant-vector query
		// becomes empty after the Prometheus staleness window, so read the last
		// sample of every bounded Agent series across the online retention window
		// before aggregating its Stage value.
		selector := fmt.Sprintf(`sum(last_over_time(%s{fusion_workspace_id=%q,fusion_task_id=%q}[30d])) by (fusion_work_node_id)`, definition.metric, query.WorkspaceID, query.TaskID)
		values := url.Values{"query": {selector}, "time": {strconv.FormatInt(backend.now().Unix(), 10)}}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, backend.metricsEndpoint+"/api/v1/query?"+values.Encode(), nil)
		if err != nil {
			return nil, err
		}
		response, err := backend.client.Do(request)
		if err != nil {
			return nil, fmt.Errorf("query VictoriaMetrics %s: %w", definition.metric, err)
		}
		var result victoriaMetricResponse
		decodeErr := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&result)
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("query VictoriaMetrics %s returned %s", definition.metric, response.Status)
		}
		if decodeErr != nil {
			return nil, decodeErr
		}
		if result.Status != "success" {
			return nil, fmt.Errorf("query VictoriaMetrics %s failed: %s", definition.metric, result.Error)
		}
		current := Series{Name: definition.canonical, Unit: definition.unit}
		for _, item := range result.Data.Result {
			if len(item.Value) < 2 {
				continue
			}
			var raw string
			if json.Unmarshal(item.Value[1], &raw) != nil {
				continue
			}
			value, parseErr := strconv.ParseFloat(raw, 64)
			if parseErr != nil {
				continue
			}
			workNodeID := item.Metric["fusion_work_node_id"]
			label := titles[workNodeID]
			if label == "" {
				label = workNodeID
			}
			current.Points = append(current.Points, Point{Label: label, Value: value, WorkNodeID: workNodeID})
		}
		if len(current.Points) > 0 {
			series = append(series, current)
		}
	}
	return series, nil
}

func mergeVictoriaSeries(fallback, victoria []Series) []Series {
	byName := make(map[string]Series, len(victoria))
	for _, series := range victoria {
		byName[series.Name] = series
	}
	result := make([]Series, 0, len(fallback)+len(victoria))
	for _, series := range fallback {
		if replacement, ok := byName[series.Name]; ok {
			result = append(result, replacement)
			delete(byName, series.Name)
		} else {
			result = append(result, series)
		}
	}
	for _, series := range victoria {
		if _, ok := byName[series.Name]; ok {
			result = append(result, series)
			delete(byName, series.Name)
		}
	}
	return result
}

func (backend *victoriaBackend) Health(ctx context.Context) BackendHealth {
	checkedAt := backend.now().UTC()
	for name, endpoint := range map[string]string{"VictoriaTraces": backend.tracesEndpoint + "/health", "VictoriaMetrics": backend.metricsEndpoint + "/health"} {
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		response, err := backend.client.Do(request)
		if err != nil {
			return BackendHealth{Name: "victoria", Available: false, CheckedAt: checkedAt, Detail: name + ": " + err.Error()}
		}
		response.Body.Close()
		if response.StatusCode/100 != 2 {
			return BackendHealth{Name: "victoria", Available: false, CheckedAt: checkedAt, Detail: name + ": " + response.Status}
		}
	}
	return BackendHealth{Name: "victoria", Available: true, CheckedAt: checkedAt}
}
