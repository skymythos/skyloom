package observability

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Synthetic content verifies the deployed log pipeline without model calls or user bodies.
func TestContentPersistsThroughCollectorAndGreptime(t *testing.T) {
	endpoint, collector := os.Getenv("FUSION_TEST_GREPTIME_ENDPOINT"), os.Getenv("FUSION_TEST_OTLP_ENDPOINT")
	if endpoint == "" || collector == "" {
		t.Skip("requires Greptime and Collector test endpoints")
	}
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	t.Setenv("OTEL_TRACES_EXPORTER", "otlp")
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	t.Setenv("OTEL_LOGS_EXPORTER", "otlp")
	runtime, err := NewOTelRuntime(t.Context(), OTelConfig{Enabled: true, CaptureContent: true, ServiceName: "fusion-control-plane"})
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("content-canary-%d", time.Now().UnixNano())
	capture := NewContentCapture(true, runtime.Recorder, SnapshotView{WorkspaceID: id, TaskID: id, WorkloadKind: "workflow"})
	capture.Record(t.Context(), ContentInput{Role: "prompt", Source: "user_prompt", MessageID: "fixture-message", Body: `{"question":"synthetic prompt","apiKey":"fixture-secret"}`})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runtime.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	backend, err := NewBackend(BackendConfig{Kind: "greptimedb", Endpoint: endpoint, Database: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for {
		content, err := backend.(ContentBackend).QueryTaskContent(t.Context(), TaskQuery{WorkspaceID: id, TaskID: id})
		if err == nil && len(content.Items) > 0 {
			if len(content.Items) != 1 || !strings.Contains(content.Items[0].Body, "synthetic prompt") || strings.Contains(content.Items[0].Body, "fixture-secret") {
				t.Fatalf("invalid synthetic content: %+v", content)
			}
			t.Logf("persisted redacted synthetic content workspace/task=%s", id)
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("content pipeline not queryable: %v, availability=%s", err, content.Availability)
		case <-ticker.C:
		}
	}
}
