package observability

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestPersistentBackendsConformToCanonicalTaskReport(t *testing.T) {
	for alias, key := range map[string]string{"cost_status": "fusion.gen_ai.cost.status", "cost_reason": "fusion.gen_ai.cost.reason", "cost_missing_prices": "fusion.gen_ai.cost.missing_prices"} {
		if selectedAttributes[alias] != key {
			t.Fatalf("missing cost column %s: %q", alias, selectedAttributes[alias])
		}
	}
	for _, kind := range []string{"greptimedb", "clickhouse"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == "/health" || request.URL.Path == "/ping" {
					writer.WriteHeader(http.StatusOK)
					return
				}
				body, _ := io.ReadAll(request.Body)
				if kind == "greptimedb" {
					form, _ := url.ParseQuery(string(body))
					statement := form.Get("sql")
					if request.URL.Query().Get("db") != "fusion" {
						t.Fatalf("unexpected GreptimeDB query: %s %s", request.URL.String(), body)
					}
					if strings.Contains(statement, "information_schema.columns") {
						writeGreptimeColumns(writer, "span_attributes.fusion.workspace.id", "span_attributes.fusion.task.id")
						return
					}
					if !strings.Contains(statement, "task-1") {
						t.Fatalf("unexpected GreptimeDB trace query: %s", statement)
					}
					if !strings.Contains(statement, "fusion-control-plane") || !strings.Contains(statement, "fusion-runner-controller") {
						t.Fatalf("GreptimeDB trace query must include planning and Runner services: %s", statement)
					}
					writeGreptimeFixture(writer)
					return
				}
				if !strings.Contains(string(body), "FORMAT JSONEachRow") || !strings.Contains(string(body), "task-1") {
					t.Fatalf("unexpected ClickHouse query: %s", body)
				}
				if !strings.Contains(string(body), "fusion-control-plane") || !strings.Contains(string(body), "fusion-runner-controller") {
					t.Fatalf("ClickHouse trace query must include planning and Runner services: %s", body)
				}
				writeClickHouseFixture(writer)
			}))
			defer server.Close()
			backend, err := NewBackend(BackendConfig{Kind: kind, Endpoint: server.URL, Database: "fusion"})
			if err != nil {
				t.Fatal(err)
			}
			report, err := backend.QueryTask(t.Context(), TaskQuery{WorkspaceID: "workspace-1", TaskID: "task-1"})
			if err != nil {
				t.Fatal(err)
			}
			if report.Overview.Availability != AvailabilityAvailable || report.Overview.FlowID != "flow-1" || report.Overview.CompletedStages != 1 || report.Overview.ToolCalls != 1 || report.Overview.Tokens.Total() != 14 {
				t.Fatalf("unexpected canonical report from %s: %#v", kind, report.Overview)
			}
			if health := backend.Health(t.Context()); !health.Available || health.Name != kind {
				t.Fatalf("unexpected health: %#v", health)
			}
		})
	}
}

func TestGreptimeMissingDynamicAttributeColumnsIsNotABackendFailure(t *testing.T) {
	traceQueries := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		form, _ := url.ParseQuery(string(body))
		if strings.Contains(form.Get("sql"), "information_schema.columns") {
			writeGreptimeColumns(writer, "service_name", "timestamp")
			return
		}
		traceQueries++
		t.Fatalf("trace table must not be queried before Fusion identity columns exist")
	}))
	defer server.Close()
	backend, err := NewBackend(BackendConfig{Kind: "greptimedb", Endpoint: server.URL, Database: "public"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = backend.QueryTask(t.Context(), TaskQuery{WorkspaceID: "workspace-1", TaskID: "task-1"})
	if !errors.Is(err, ErrTelemetryNotFound) {
		t.Fatalf("expected no telemetry instead of a backend failure, got %v", err)
	}
	if traceQueries != 0 {
		t.Fatalf("unexpected trace queries: %d", traceQueries)
	}
}

var fixtureColumns = []string{"started_at", "ended_at", "parent_span_id", "trace_id", "span_id", "span_name", "span_status", "workspace_id", "task_id", "task_status", "flow_id", "flow_version", "work_node_id", "stage_title", "stage_attempt", "session_id", "tool_call_id", "tool_name", "agent_name", "input_tokens", "output_tokens", "reasoning_tokens", "cache_read_tokens", "cache_write_tokens", "unclassified_tokens"}

var fixtureRows = [][]string{
	{"1786528800000", "1786528810000", "", "trace-1", "root", "task.run", "STATUS_CODE_OK", "workspace-1", "task-1", "completed", "flow-1", "1.0.0", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	{"1786528801000", "1786528805000", "root", "trace-1", "stage", "stage.attempt", "STATUS_CODE_OK", "workspace-1", "task-1", "", "flow-1", "1.0.0", "code", "编码", "1", "", "", "", "", "", "", "", "", "", ""},
	{"1786528802000", "1786528803000", "stage", "trace-1", "tool", "tool.call", "STATUS_CODE_OK", "workspace-1", "task-1", "", "flow-1", "1.0.0", "code", "编码", "1", "session-1", "tool-1", "shell", "OpenCode", "", "", "", "", "", ""},
	{"1786528803000", "1786528803000", "stage", "trace-1", "llm", "llm.call", "STATUS_CODE_OK", "workspace-1", "task-1", "", "flow-1", "1.0.0", "code", "编码", "1", "session-1", "", "", "OpenCode", "10", "4", "", "", "", ""},
}

func writeGreptimeFixture(writer http.ResponseWriter) {
	type column struct {
		Name string `json:"name"`
	}
	columns := make([]column, 0, len(fixtureColumns))
	for _, name := range fixtureColumns {
		switch name {
		case "started_at":
			name = "timestamp"
		case "ended_at":
			name = "timestamp_end"
		case "span_status":
			name = "span_status_code"
		default:
			if key, ok := selectedAttributes[name]; ok {
				name = "span_attributes." + key
			}
		}
		columns = append(columns, column{Name: name})
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"code": 0, "output": []any{map[string]any{"records": map[string]any{"schema": map[string]any{"column_schemas": columns}, "rows": fixtureRows}}}})
}

func writeGreptimeColumns(writer http.ResponseWriter, names ...string) {
	rows := make([][]string, 0, len(names))
	for _, name := range names {
		rows = append(rows, []string{name})
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"code": 0, "output": []any{map[string]any{"records": map[string]any{"schema": map[string]any{"column_schemas": []map[string]string{{"name": "column_name"}}}, "rows": rows}}}})
}

func writeClickHouseFixture(writer http.ResponseWriter) {
	encoder := json.NewEncoder(writer)
	for _, values := range fixtureRows {
		row := make(map[string]string, len(values))
		for index, value := range values {
			row[fixtureColumns[index]] = value
		}
		_ = encoder.Encode(row)
	}
}

func TestBackendRejectsUnsafeConfigurationAndQuery(t *testing.T) {
	if _, err := NewBackend(BackendConfig{Kind: "greptimedb", Endpoint: "http://user:secret@localhost:4000"}); err == nil {
		t.Fatal("embedded credentials must be rejected")
	}
	backend, err := NewBackend(BackendConfig{Kind: "clickhouse", Endpoint: "http://localhost:8123", TraceTable: "otel_traces; DROP TABLE x"})
	if err == nil || backend != nil {
		t.Fatal("unsafe table name must be rejected")
	}
}

func TestPersistentBackendPurgeIsScopedToWorkspaceAndTask(t *testing.T) {
	for _, kind := range []string{"greptimedb", "clickhouse"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				body, _ := io.ReadAll(request.Body)
				statement := string(body)
				if kind == "greptimedb" {
					form, _ := url.ParseQuery(statement)
					statement = form.Get("sql")
				}
				if !strings.Contains(statement, "workspace-1") || !strings.Contains(statement, "task-1") || !strings.Contains(strings.ToUpper(statement), "DELETE") {
					t.Fatalf("unscoped purge statement: %s", statement)
				}
				if kind == "clickhouse" && (!strings.Contains(statement, "fusion-control-plane") || !strings.Contains(statement, "fusion-runner-controller")) {
					t.Fatalf("ClickHouse purge must include planning and Runner services: %s", statement)
				}
				if kind == "greptimedb" && (!strings.Contains(statement, "fusion_observation_content_v1") || strings.Contains(statement, "opentelemetry_traces")) {
					t.Fatalf("GreptimeDB purge must target only the governed content table: %s", statement)
				}
				writer.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			backend, err := NewBackend(BackendConfig{Kind: kind, Endpoint: server.URL, Database: "fusion"})
			if err != nil {
				t.Fatal(err)
			}
			purger, ok := backend.(Purger)
			if !ok {
				t.Fatalf("%s backend does not implement Purger", kind)
			}
			if err := purger.PurgeTask(t.Context(), TaskQuery{WorkspaceID: "workspace-1", TaskID: "task-1"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGreptimeContentIsQueriedOnlyThroughDedicatedBackend(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		form, _ := url.ParseQuery(string(body))
		statement := form.Get("sql")
		if !strings.Contains(statement, "fusion_observation_content_v1") || !strings.Contains(statement, "workspace-1") || !strings.Contains(statement, "task-1") {
			t.Fatalf("unexpected content query: %s", statement)
		}
		columns := []map[string]string{}
		for _, name := range []string{"captured_at", "run_id", "task_id", "workload_kind", "workload_id", "trace_id", "span_id", "model_call_id", "content_role", "content_source", "message_id", "content_type", "work_node_id", "session_id", "attempt", "sequence", "body", "size_bytes", "sha256", "truncated"} {
			columns = append(columns, map[string]string{"name": name})
		}
		row := []any{"2026-08-26T09:00:00Z", "run-1", "task-1", "workflow", "flow-1", "trace-1", "span-1", "call-1", "prompt", "user_prompt", "message-1", "text", "code", "session-1", 1, 702, "private prompt body", 19, "digest-1", 0}
		_ = json.NewEncoder(writer).Encode(map[string]any{"code": 0, "output": []any{map[string]any{"records": map[string]any{"schema": map[string]any{"column_schemas": columns}, "rows": []any{row}}}}})
	}))
	defer server.Close()
	backend, err := NewBackend(BackendConfig{Kind: "greptimedb", Endpoint: server.URL, Database: "public"})
	if err != nil {
		t.Fatal(err)
	}
	contentBackend, ok := backend.(ContentBackend)
	if !ok {
		t.Fatal("GreptimeDB backend does not expose the separate content query")
	}
	content, err := contentBackend.QueryTaskContent(t.Context(), TaskQuery{WorkspaceID: "workspace-1", TaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if content.Availability != AvailabilityAvailable || content.RunID != "run-1" || len(content.Items) != 1 {
		t.Fatalf("unexpected content result: %+v", content)
	}
	item := content.Items[0]
	if item.Body != "private prompt body" || item.Role != "prompt" || item.Source != "user_prompt" || item.Sequence != 702 || item.WorkloadKind != "workflow" || item.ModelCallID != "call-1" {
		t.Fatalf("unexpected content row: %+v", item)
	}
	if !slices.Contains(content.Warnings, ContentBoundaryWarning) {
		t.Fatalf("content boundary warning missing: %v", content.Warnings)
	}
}

func TestGreptimeQueryReturnsNativeRelationsAndCallIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "information_schema") {
			writeGreptimeColumns(w, "span_attributes.fusion.workspace.id", "span_attributes.fusion.task.id")
			return
		}
		columns := []map[string]string{}
		for _, name := range []string{"timestamp", "timestamp_end", "trace_id", "span_id", "span_name", "span_status_code", "span_attributes.fusion.gen_ai.call_id", "span_attributes.fusion.timing.status", "span_events", "span_links"} {
			columns = append(columns, map[string]string{"name": name})
		}
		rows := [][]any{{"2026-09-29T10:00:00Z", "2026-09-29T10:00:01Z", "trace-a", "span-a", "llm.call", "STATUS_CODE_OK", "call-a", "complete", json.RawMessage(`[{"name":"retry","time":"2026-09-29T10:00:00Z","attributes":{"fusion.retry.attempt":1}}]`), json.RawMessage(`[]`)}}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "output": []any{map[string]any{"records": map[string]any{"schema": map[string]any{"column_schemas": columns}, "rows": rows}}}})
	}))
	defer server.Close()
	backend, err := NewBackend(BackendConfig{Kind: "greptimedb", Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	report, err := backend.QueryTask(t.Context(), TaskQuery{WorkspaceID: "workspace", TaskID: "task"})
	if err != nil {
		t.Fatal(err)
	}
	span := report.Trace.Spans[0]
	if span.TraceID != "trace-a" || span.ModelCallID != "call-a" || span.DurationMS != 1000 || span.TimingStatus != "complete" || span.Events == nil || len(*span.Events) != 1 || span.Links == nil || len(*span.Links) != 0 {
		t.Fatalf("query evidence=%+v", span)
	}
}
