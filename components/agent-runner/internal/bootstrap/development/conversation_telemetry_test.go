package development

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// 使用真实OTLP HTTP exporter验证进程装配、查询白名单认可的service名、取消后的flush与元数据关联。
func TestConversationTelemetryBootstrapExportsMetadataAfterCancellation(t *testing.T) {
	var traces atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if r.URL.Path == "/v1/traces" {
			traces.Add(1)
			for _, value := range []string{"fusion-runner-controller", "task.run", "agent.session", "bootstrap-turn"} {
				if !bytes.Contains(body, []byte(value)) {
					t.Errorf("OTLP trace missing %s", value)
				}
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	for key, value := range map[string]string{"OTEL_SDK_DISABLED": "false", "OTEL_EXPORTER_OTLP_ENDPOINT": server.URL, "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf", "OTEL_TRACES_EXPORTER": "otlp", "OTEL_METRICS_EXPORTER": "none", "OTEL_LOGS_EXPORTER": "none"} {
		t.Setenv(key, value)
	}
	ctx, cancel := context.WithCancel(t.Context())
	recorder, closeTelemetry := startConversationTelemetry(ctx)
	if recorder == nil {
		t.Fatal("configured exporter was disabled")
	}
	now := time.Now().UTC()
	snapshot := observability.SnapshotView{TaskID: "bootstrap-turn", WorkspaceID: "workspace", WorkloadKind: "development_machine", Status: "completed"}
	for _, kind := range []string{"session.started", "session.completed", "task.completed"} {
		recorder.Record(ctx, snapshot, observability.EventView{Type: kind, At: now, SessionID: "conversation"})
	}
	cancel()
	closeTelemetry()
	if traces.Load() != 1 {
		t.Fatalf("flush did not export: %d", traces.Load())
	}
}

func TestConversationTelemetryBootstrapDegradesForInvalidExporter(t *testing.T) {
	t.Setenv("OTEL_SDK_DISABLED", "false")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_TRACES_EXPORTER", "not-an-exporter")
	recorder, closeTelemetry := startConversationTelemetry(t.Context())
	closeTelemetry()
	if recorder != nil {
		t.Fatal("invalid configuration did not degrade")
	}
	t.Setenv("OTEL_SDK_DISABLED", "true")
	recorder, closeTelemetry = startConversationTelemetry(t.Context())
	closeTelemetry()
	if recorder == nil {
		t.Fatal("disabled exporter did not retain no-op recorder")
	}
}
