package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

type BackendConfig struct {
	Kind            string
	Endpoint        string
	MetricsEndpoint string
	Database        string
	Username        string
	Password        string
	TraceTable      string
	ContentTable    string
	HTTPClient      *http.Client
}

func BackendConfigFromEnvironment(lookup func(string) (string, bool)) BackendConfig {
	get := func(name string) string { value, _ := lookup(name); return strings.TrimSpace(value) }
	return BackendConfig{
		Kind: get("FUSION_OBSERVABILITY_BACKEND"), Endpoint: get("FUSION_OBSERVABILITY_QUERY_ENDPOINT"),
		MetricsEndpoint: get("FUSION_OBSERVABILITY_METRICS_ENDPOINT"),
		Database:        get("FUSION_OBSERVABILITY_DATABASE"), Username: get("FUSION_OBSERVABILITY_USERNAME"), Password: get("FUSION_OBSERVABILITY_PASSWORD"),
		TraceTable: get("FUSION_OBSERVABILITY_TRACE_TABLE"), ContentTable: get("FUSION_OBSERVABILITY_CONTENT_TABLE"),
	}
}

func NewBackend(config BackendConfig) (Backend, error) {
	switch strings.ToLower(strings.TrimSpace(config.Kind)) {
	case "", "runtime":
		return nil, nil
	case "greptime", "greptimedb":
		backend, err := newHTTPBackend(config, "greptimedb")
		if err != nil {
			return nil, err
		}
		return backend, nil
	case "clickhouse":
		backend, err := newHTTPBackend(config, "clickhouse")
		if err != nil {
			return nil, err
		}
		return backend, nil
	case "victoria", "victoriametrics":
		return newVictoriaBackend(config)
	default:
		return nil, fmt.Errorf("unsupported observability backend %q", config.Kind)
	}
}

var safeIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

type httpBackend struct {
	name, endpoint, database, username, password, traceTable, contentTable string
	client                                                                 *http.Client
}

func newHTTPBackend(config BackendConfig, name string) (*httpBackend, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(config.Endpoint), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("observability query endpoint must be a safe HTTP(S) base URL")
	}
	database := strings.TrimSpace(config.Database)
	if database == "" {
		if name == "clickhouse" {
			database = "otel"
		} else {
			database = "public"
		}
	}
	table := strings.TrimSpace(config.TraceTable)
	if table == "" {
		if name == "clickhouse" {
			table = "otel_traces"
		} else {
			table = "opentelemetry_traces"
		}
	}
	contentTable := strings.TrimSpace(config.ContentTable)
	if contentTable == "" {
		contentTable = "fusion_observation_content_v1"
	}
	if !safeIdentifier.MatchString(database) || !safeIdentifier.MatchString(table) || !safeIdentifier.MatchString(contentTable) {
		return nil, errors.New("observability database, trace table and content table must be safe identifiers")
	}
	if config.HTTPClient == nil {
		config.HTTPClient = safehttp.New(10 * time.Second)
	}
	return &httpBackend{name: name, endpoint: endpoint, database: database, username: config.Username, password: config.Password, traceTable: table, contentTable: contentTable, client: config.HTTPClient}, nil
}

func (backend *httpBackend) QueryTask(ctx context.Context, query TaskQuery) (Report, error) {
	if err := ValidateTaskQuery(query); err != nil {
		return Report{}, err
	}
	var rows []map[string]string
	var err error
	if backend.name == "greptimedb" {
		rows, err = backend.queryGreptime(ctx, query)
	} else {
		rows, err = backend.queryClickHouse(ctx, query)
	}
	if err != nil {
		return Report{}, err
	}
	stored := make([]StoredSpan, 0, len(rows))
	for _, row := range rows {
		startedAt, startErr := parseStoredTime(row["started_at"])
		if startErr != nil {
			return Report{}, fmt.Errorf("decode %s span start: %w", backend.name, startErr)
		}
		endedAt, _ := parseStoredTime(row["ended_at"])
		attributes := make(map[string]string)
		for alias, key := range selectedAttributes {
			if value := row[alias]; value != "" {
				attributes[key] = value
			}
		}
		events, links, relationErr := decodeSpanRelations(row["span_events"], row["span_links"])
		if relationErr != nil {
			return Report{}, fmt.Errorf("decode %s span relations: %w", backend.name, relationErr)
		}
		stored = append(stored, StoredSpan{Events: events, Links: links, TraceID: row["trace_id"], SpanID: row["span_id"], ParentSpanID: row["parent_span_id"], Name: row["span_name"], Status: row["span_status"], StartedAt: startedAt, EndedAt: endedAt, Attributes: attributes})
	}
	report, err := ReportFromStoredSpans(query.TaskID, backend.name, stored)
	if err != nil {
		return Report{}, err
	}
	report.Content = Content{TaskID: query.TaskID, TraceID: report.Overview.TraceID, Availability: AvailabilityPartial, Items: []ContentRecord{}, Warnings: []string{ContentBoundaryWarning, "Prompt / Response 正文需要通过独立的按需接口读取"}}
	return report, nil
}

func (backend *httpBackend) QueryTaskContent(ctx context.Context, query TaskQuery) (Content, error) {
	if err := ValidateTaskQuery(query); err != nil {
		return Content{}, err
	}
	if backend.name != "greptimedb" {
		return Content{TaskID: query.TaskID, Availability: AvailabilityPartial, Items: []ContentRecord{}, Warnings: []string{ContentBoundaryWarning, "当前后端没有启用独立 Prompt / Response 内容面"}}, nil
	}
	return backend.queryGreptimeContent(ctx, query, "")
}

func (backend *httpBackend) PurgeTask(ctx context.Context, query TaskQuery) error {
	if err := ValidateTaskQuery(query); err != nil {
		return err
	}
	var statement, endpoint, contentType string
	if backend.name == "greptimedb" {
		// GreptimeDB's default OTLP trace table is append-only. Purge the
		// separately pre-created, non-append content table immediately; trace
		// metadata remains governed by its short TTL instead of issuing a DELETE
		// that the backend cannot honor.
		statement = "DELETE FROM " + quoteIdentifier(backend.contentTable) +
			" WHERE workspace_id = " + sqlLiteral(query.WorkspaceID) + " AND task_id = " + sqlLiteral(query.TaskID)
		form := url.Values{"sql": []string{statement}}
		endpoint = backend.endpoint + "/v1/sql?db=" + url.QueryEscape(backend.database)
		statement, contentType = form.Encode(), "application/x-www-form-urlencoded"
	} else {
		statement = "ALTER TABLE " + quoteIdentifier(backend.database+"."+backend.traceTable) + " DELETE WHERE ServiceName IN ('fusion-runner-controller', 'fusion-control-plane') AND SpanAttributes['fusion.workspace.id'] = " + sqlLiteral(query.WorkspaceID) + " AND SpanAttributes['fusion.task.id'] = " + sqlLiteral(query.TaskID)
		endpoint, contentType = backend.endpoint+"/", "text/plain; charset=utf-8"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(statement))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", contentType)
	backend.authorize(request)
	response, err := backend.client.Do(request)
	if err != nil {
		return fmt.Errorf("purge %s telemetry: %w", backend.name, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := safeio.ReadPrefix(response.Body, 4<<10)
		return fmt.Errorf("purge %s telemetry returned %s: %s", backend.name, response.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

func (backend *httpBackend) Health(ctx context.Context) BackendHealth {
	path := "/health"
	if backend.name == "clickhouse" {
		path = "/ping"
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, backend.endpoint+path, nil)
	backend.authorize(request)
	response, err := backend.client.Do(request)
	health := BackendHealth{Name: backend.name, CheckedAt: time.Now().UTC()}
	if err != nil {
		health.Detail = err.Error()
		return health
	}
	defer response.Body.Close()
	health.Available = response.StatusCode >= 200 && response.StatusCode < 300
	if !health.Available {
		health.Detail = response.Status
	}
	return health
}

var selectedAttributes = map[string]string{
	"model_call_id": "fusion.gen_ai.call_id", "timing_status": "fusion.timing.status",
	"agent_id": "fusion.agent.id", "agent_execution_id": "fusion.agent.execution.id", "parent_agent_execution_id": "fusion.agent.parent_execution.id",
	"workspace_id": "fusion.workspace.id", "task_id": "fusion.task.id", "task_status": "fusion.task.status",
	"run_id": "fusion.observability.run.id", "workload_kind": "fusion.workload.kind", "workload_id": "fusion.workload.id",
	"flow_id": "fusion.flow.id", "flow_version": "fusion.flow.version", "work_node_id": "fusion.worknode.id", "stage_title": "fusion.stage.title",
	"stage_attempt": "fusion.stage.attempt", "session_id": "fusion.session.id", "tool_call_id": "fusion.tool.call_id", "tool_name": "gen_ai.tool.name", "agent_name": "gen_ai.agent.name",
	"input_tokens": "gen_ai.usage.input_tokens", "output_tokens": "gen_ai.usage.output_tokens", "reasoning_tokens": "fusion.gen_ai.usage.reasoning_tokens",
	"unclassified_tokens": "fusion.gen_ai.usage.unclassified_tokens",
	"model_calls":         "fusion.gen_ai.model_calls",
	"runtime_tool_calls":  "fusion.gen_ai.tool_calls",
	"planning_phase":      "fusion.planning.phase",
	"context_used_tokens": contextUsedAttribute, "context_capacity_tokens": contextCapacityAttribute, "context_breakdown": contextBreakdownAttribute,
	"cache_read_tokens": "fusion.gen_ai.usage.cache_read_tokens", "cache_write_tokens": "fusion.gen_ai.usage.cache_write_tokens",
	"provider_id": "gen_ai.provider.name", "model_id": "gen_ai.request.model", "cost_status": "fusion.gen_ai.cost.status", "cost_reason": "fusion.gen_ai.cost.reason", "cost_missing_prices": "fusion.gen_ai.cost.missing_prices", "cost_source": "fusion.gen_ai.cost.source", "cost_currency": "fusion.gen_ai.cost.currency", "cost_release_id": "fusion.gen_ai.cost.release_id",
	"cost_input_usd": "fusion.gen_ai.cost.input_usd", "cost_output_usd": "fusion.gen_ai.cost.output_usd", "cost_reasoning_usd": "fusion.gen_ai.cost.reasoning_usd", "cost_cache_read_usd": "fusion.gen_ai.cost.cache_read_usd", "cost_cache_write_usd": "fusion.gen_ai.cost.cache_write_usd", "cost_total_usd": "fusion.gen_ai.cost.total_usd",
}

func (backend *httpBackend) queryGreptime(ctx context.Context, query TaskQuery) ([]map[string]string, error) {
	// GreptimeDB flattens span attributes into columns as they first appear. A
	// fresh trace table may therefore be healthy without having seen Fusion's
	// workspace/task attributes yet. Inspect the schema before referring to
	// those optional columns; otherwise a normal "no telemetry yet" state is
	// surfaced as a backend-wide 400 error in the Console.
	columns, err := backend.greptimeColumns(ctx, backend.traceTable)
	if err != nil {
		return nil, err
	}
	workspaceColumn := "span_attributes.fusion.workspace.id"
	taskColumn := "span_attributes.fusion.task.id"
	if !columns[workspaceColumn] || !columns[taskColumn] {
		return []map[string]string{}, nil
	}

	statement := "SELECT * FROM " + quoteIdentifier(backend.traceTable) +
		" WHERE service_name IN ('fusion-runner-controller', 'fusion-control-plane') AND `" + workspaceColumn + "` = " + sqlLiteral(query.WorkspaceID) +
		" AND `" + taskColumn + "` = " + sqlLiteral(query.TaskID) + " ORDER BY timestamp LIMIT 10000"
	form := url.Values{"sql": []string{statement}}
	endpoint := backend.endpoint + "/v1/sql?db=" + url.QueryEscape(backend.database)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Greptime-Timeout", "8s")
	backend.authorize(request)
	response, err := backend.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query GreptimeDB telemetry: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := safeio.ReadPrefix(response.Body, 4<<10)
		return nil, fmt.Errorf("query GreptimeDB telemetry returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	rows, err := decodeGreptimeRows(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		row["started_at"] = row["timestamp"]
		row["ended_at"] = row["timestamp_end"]
		row["span_status"] = row["span_status_code"]
		for alias, key := range selectedAttributes {
			row[alias] = row["span_attributes."+key]
		}
	}
	return rows, nil
}

func (backend *httpBackend) greptimeColumns(ctx context.Context, table string) (map[string]bool, error) {
	statement := "SELECT column_name FROM information_schema.columns WHERE table_schema = " + sqlLiteral(backend.database) +
		" AND table_name = " + sqlLiteral(table)
	form := url.Values{"sql": []string{statement}}
	endpoint := backend.endpoint + "/v1/sql?db=" + url.QueryEscape(backend.database)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Greptime-Timeout", "8s")
	backend.authorize(request)
	response, err := backend.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("inspect GreptimeDB telemetry schema: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := safeio.ReadPrefix(response.Body, 4<<10)
		return nil, fmt.Errorf("inspect GreptimeDB telemetry schema returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	rows, err := decodeGreptimeRows(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	columns := make(map[string]bool, len(rows))
	for _, row := range rows {
		if name := row["column_name"]; name != "" {
			columns[name] = true
		}
	}
	return columns, nil
}

func (backend *httpBackend) queryGreptimeContent(ctx context.Context, query TaskQuery, fallbackTraceID string) (Content, error) {
	columns := []string{
		"observed_at AS captured_at", "run_id", "task_id", "workload_kind", "workload_id",
		"trace_id", "span_id", "model_call_id", "content_role", "content_source", "message_id", "content_type",
		"work_node_id", "session_id", "attempt", "event_sequence AS sequence", "body", "size_bytes", "sha256", "truncated",
	}
	statement := "SELECT " + strings.Join(columns, ", ") + " FROM " + quoteIdentifier(backend.contentTable) +
		" WHERE workspace_id = " + sqlLiteral(query.WorkspaceID) + " AND task_id = " + sqlLiteral(query.TaskID) +
		" ORDER BY observed_at, event_sequence LIMIT 10001"
	form := url.Values{"sql": []string{statement}}
	endpoint := backend.endpoint + "/v1/sql?db=" + url.QueryEscape(backend.database)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Content{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Greptime-Timeout", "8s")
	backend.authorize(request)
	response, err := backend.client.Do(request)
	if err != nil {
		return Content{}, fmt.Errorf("query GreptimeDB content: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := safeio.ReadPrefix(response.Body, 4<<10)
		return Content{}, fmt.Errorf("query GreptimeDB content returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	rows, err := decodeGreptimeRows(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return Content{}, err
	}
	for _, row := range rows {
		row["role"] = row["content_role"]
		row["source"] = row["content_source"]
	}
	result := Content{TaskID: query.TaskID, TraceID: fallbackTraceID, Availability: AvailabilityPartial, Items: []ContentRecord{}, Warnings: []string{ContentBoundaryWarning}}
	limited := len(rows) > 10000
	if limited {
		rows = rows[:10000]
	}
	for _, row := range rows {
		capturedAt, timeErr := parseStoredTime(row["captured_at"])
		if timeErr != nil {
			return Content{}, fmt.Errorf("decode GreptimeDB content timestamp: %w", timeErr)
		}
		sequence, _ := strconv.ParseUint(row["sequence"], 10, 64)
		attempt, _ := strconv.Atoi(row["attempt"])
		sizeBytes, _ := strconv.ParseInt(row["size_bytes"], 10, 64)
		traceID := row["trace_id"]
		if traceID != "" {
			result.TraceID = traceID
		}
		if result.RunID == "" {
			result.RunID = row["run_id"]
		}
		result.Items = append(result.Items, ContentRecord{
			ID: stableID("content", row["run_id"], row["sequence"], row["sha256"], 24), RunID: row["run_id"], TraceID: row["trace_id"], SpanID: row["span_id"], ModelCallID: row["model_call_id"],
			Role: row["role"], Source: row["source"], MessageID: row["message_id"], ContentType: row["content_type"],
			WorkNodeID: row["work_node_id"], SessionID: row["session_id"], Attempt: attempt, Sequence: sequence,
			Body: row["body"], SizeBytes: sizeBytes, SHA256: row["sha256"], Truncated: parseStoredBool(row["truncated"]),
			CapturedAt: capturedAt, WorkloadKind: row["workload_kind"], WorkloadID: row["workload_id"],
		})
	}
	if len(result.Items) > 0 {
		result.Availability = AvailabilityAvailable
	} else {
		result.Warnings = append(result.Warnings, "该 Run 没有已采集的 Prompt / Response；采集可能未开启或内容已过期")
	}
	if limited {
		result.Warnings = append(result.Warnings, "该 Run 的内容分片超过 10000 条，当前查询结果已按边界截断")
	}
	return result, nil
}

func (backend *httpBackend) queryClickHouse(ctx context.Context, query TaskQuery) ([]map[string]string, error) {
	columns := []string{"toUnixTimestamp64Milli(Timestamp) AS started_at", "toUnixTimestamp64Milli(Timestamp) + intDiv(Duration, 1000000) AS ended_at", "ParentSpanId AS parent_span_id", "TraceId AS trace_id", "SpanId AS span_id", "SpanName AS span_name", "StatusCode AS span_status"}
	aliases := make([]string, 0, len(selectedAttributes))
	for alias := range selectedAttributes {
		aliases = append(aliases, alias)
	}
	// Sort for deterministic SQL and contract tests.
	sortStrings(aliases)
	for _, alias := range aliases {
		columns = append(columns, "SpanAttributes["+sqlLiteral(selectedAttributes[alias])+"] AS "+alias)
	}
	statement := "SELECT " + strings.Join(columns, ", ") + " FROM " + quoteIdentifier(backend.database+"."+backend.traceTable) +
		" WHERE ServiceName IN ('fusion-runner-controller', 'fusion-control-plane') AND SpanAttributes['fusion.workspace.id'] = " + sqlLiteral(query.WorkspaceID) +
		" AND SpanAttributes['fusion.task.id'] = " + sqlLiteral(query.TaskID) + " ORDER BY Timestamp LIMIT 10000 FORMAT JSONEachRow"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, backend.endpoint+"/", bytes.NewBufferString(statement))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "text/plain; charset=utf-8")
	backend.authorize(request)
	response, err := backend.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query ClickHouse telemetry: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := safeio.ReadPrefix(response.Body, 4<<10)
		return nil, fmt.Errorf("query ClickHouse telemetry returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	return decodeJSONEachRow(io.LimitReader(response.Body, 16<<20))
}

func (backend *httpBackend) authorize(request *http.Request) {
	if backend.username != "" || backend.password != "" {
		request.SetBasicAuth(backend.username, backend.password)
	}
}

type greptimeResponse struct {
	Code   int `json:"code"`
	Output []struct {
		Records *struct {
			Schema struct {
				Columns []struct {
					Name string `json:"name"`
				} `json:"column_schemas"`
			} `json:"schema"`
			Rows [][]json.RawMessage `json:"rows"`
		} `json:"records"`
	} `json:"output"`
	Error string `json:"error"`
}

func decodeGreptimeRows(reader io.Reader) ([]map[string]string, error) {
	var result greptimeResponse
	decoder := json.NewDecoder(reader)
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return nil, err
	}
	if result.Code != 0 {
		return nil, fmt.Errorf("GreptimeDB query failed: %s", result.Error)
	}
	var rows []map[string]string
	for _, output := range result.Output {
		if output.Records == nil {
			continue
		}
		for _, values := range output.Records.Rows {
			row := make(map[string]string, len(values))
			for index, raw := range values {
				if index < len(output.Records.Schema.Columns) {
					row[output.Records.Schema.Columns[index].Name] = rawString(raw)
				}
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func decodeJSONEachRow(reader io.Reader) ([]map[string]string, error) {
	scanner := safeio.NewLineScanner(reader, 2<<20)
	var rows []map[string]string
	for scanner.Scan() {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(scanner.Bytes(), &raw); err != nil {
			return nil, err
		}
		row := make(map[string]string, len(raw))
		for key, value := range raw {
			row[key] = rawString(value)
		}
		rows = append(rows, row)
	}
	return rows, scanner.Err()
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return value
	}
	return string(raw)
}

func parseStoredBool(value string) bool {
	parsed, _ := strconv.ParseBool(strings.TrimSpace(value))
	return parsed
}

func parseStoredTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, errors.New("timestamp is empty")
	}
	if number, err := strconv.ParseInt(value, 10, 64); err == nil {
		switch {
		case number > 1e17:
			return time.Unix(0, number).UTC(), nil
		case number > 1e14:
			return time.Unix(0, number*1e3).UTC(), nil
		case number > 1e11:
			return time.UnixMilli(number).UTC(), nil
		default:
			return time.Unix(number, 0).UTC(), nil
		}
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported timestamp %q", value)
}

func sqlLiteral(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

func quoteIdentifier(value string) string {
	parts := strings.Split(value, ".")
	for index := range parts {
		parts[index] = "`" + parts[index] + "`"
	}
	return strings.Join(parts, ".")
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
