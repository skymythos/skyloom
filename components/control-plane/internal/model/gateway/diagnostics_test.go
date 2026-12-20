package llmgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestUpstreamFailureLogsSanitizedDiagnosticsWithTraceID(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	var logs bytes.Buffer
	registry.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	traceIDHex := "4bf92f3577b34da6a3ce929d0e0e4736"
	traceID, _ := trace.TraceIDFromHex(traceIDHex)
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(embeddingAdmin(t), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
	}))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/embeddings":
			w.Header().Set("X-Dashscope-Request-Id", "req-dash-001")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"Workspace.AccessDenied","param":"model","message":"echo sk-secret-token"}}`))
		case "/v1/models":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"code":"AccessDenied","message":"bad gateway"}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{invalid-json`))
		}
	}))
	defer server.Close()

	_, err := registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{
		BaseURL:     server.URL + "/v1",
		ModelID:     "qwen3.7-text-embedding",
		HeaderKey:   "Authorization",
		HeaderValue: "Bearer sk-secret-token",
	})
	if !errors.Is(err, ErrDiscoveryUnauthorized) {
		t.Fatalf("ProbeEmbedding err = %v, want ErrDiscoveryUnauthorized", err)
	}
	entry := decodeLastLogEntry(t, logs.Bytes())
	assertLogFields(t, entry, map[string]any{
		"operation":            "embedding_probe",
		"reason":               "upstream_rejected",
		"trace_id":             traceIDHex,
		"model_id":             "qwen3.7-text-embedding",
		"endpoint":             server.URL + "/v1/embeddings",
		"upstream_status":      float64(http.StatusForbidden),
		"upstream_request_id":  "req-dash-001",
		"upstream_error_type":  "invalid_request_error",
		"upstream_error_code":  "Workspace.AccessDenied",
		"upstream_error_param": "model",
	})
	if strings.Contains(logs.String(), "sk-secret-token") {
		t.Fatal("diagnostic logs leaked secret")
	}

	logs.Reset()
	if _, err = registry.DiscoverModels(ctx, DiscoverModelsRequest{BaseURL: server.URL + "/v1", APIKey: "sk-llm-secret"}); !errors.Is(err, ErrDiscoveryFailed) {
		t.Fatalf("DiscoverModels err = %v, want ErrDiscoveryFailed", err)
	}
	assertLogFields(t, decodeLastLogEntry(t, logs.Bytes()), map[string]any{
		"operation":           "llm_discover_models",
		"reason":              "upstream_rejected",
		"upstream_status":     float64(http.StatusBadGateway),
		"upstream_error_code": "AccessDenied",
	})
	if strings.Contains(logs.String(), "sk-llm-secret") {
		t.Fatal("DiscoverModels log leaked secret")
	}
}

func TestUpstreamFailureLogsInvalidPayloadAndNetworkError(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	var logs bytes.Buffer
	registry.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	ctx := embeddingAdmin(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Request-Id", "req-invalid-payload")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{broken`))
	}))
	if _, err := registry.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{
		BaseURL:     server.URL + "/v1",
		HeaderKey:   "Authorization",
		HeaderValue: "Bearer sk-embed-secret",
	}); !errors.Is(err, ErrDiscoveryFailed) {
		t.Fatalf("DiscoverEmbeddingModels invalid payload err = %v, want ErrDiscoveryFailed", err)
	}
	assertLogFields(t, decodeLastLogEntry(t, logs.Bytes()), map[string]any{
		"operation":           "embedding_discover_models",
		"reason":              "invalid_payload",
		"upstream_status":     float64(http.StatusOK),
		"upstream_request_id": "req-invalid-payload",
	})

	server.Close()
	logs.Reset()
	if _, err := registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{
		BaseURL:     server.URL + "/v1",
		ModelID:     "bge-m3",
		HeaderKey:   "Authorization",
		HeaderValue: "Bearer sk-embed-secret",
	}); !errors.Is(err, ErrEmbeddingProbeFailed) {
		t.Fatalf("ProbeEmbedding closed server err = %v, want ErrEmbeddingProbeFailed", err)
	}
	assertLogFields(t, decodeLastLogEntry(t, logs.Bytes()), map[string]any{
		"operation": "embedding_probe",
		"reason":    "request_failed",
		"model_id":  "bge-m3",
	})
	if strings.Contains(logs.String(), "sk-embed-secret") {
		t.Fatal("network failure log leaked secret")
	}

	var emptyCtx context.Context
	if traceIDFromContext(emptyCtx) != "" || safeEndpointForLog("://bad-url") != "" || safeDiagnosticToken("has space") != "" {
		t.Fatal("sanitization helpers accepted invalid inputs")
	}
}

func decodeLastLogEntry(t *testing.T, data []byte) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Fatal("expected structured log entry, got empty")
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil {
		t.Fatalf("decode log entry %q: %v", lines[len(lines)-1], err)
	}
	return entry
}

func assertLogFields(t *testing.T, entry, want map[string]any) {
	t.Helper()
	for key, expected := range want {
		if entry[key] != expected {
			t.Fatalf("log[%q] = %#v, want %#v (entry=%#v)", key, entry[key], expected, entry)
		}
	}
}
