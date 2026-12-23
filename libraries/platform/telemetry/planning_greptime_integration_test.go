package observability

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

// This opt-in test uses a synthetic planning result: it never invokes a model.
// It proves the Control Plane planning span survives Collector export and the
// same GreptimeDB query path used by the Console.
func TestPlanningCallPersistsThroughCollectorAndGreptime(t *testing.T) {
	greptimeEndpoint := os.Getenv("FUSION_TEST_GREPTIME_ENDPOINT")
	collectorEndpoint := os.Getenv("FUSION_TEST_OTLP_ENDPOINT")
	if greptimeEndpoint == "" || collectorEndpoint == "" {
		t.Skip("set FUSION_TEST_GREPTIME_ENDPOINT and FUSION_TEST_OTLP_ENDPOINT")
	}
	unique := fmt.Sprintf("planning-canary-%d", time.Now().UnixNano())
	workspaceID, taskID := unique+"-workspace", unique+"-task"
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collectorEndpoint)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	t.Setenv("OTEL_TRACES_EXPORTER", "otlp")
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	t.Setenv("OTEL_LOGS_EXPORTER", "none")
	runtime, err := NewOTelRuntime(t.Context(), OTelConfig{Enabled: true, ServiceName: "fusion-control-plane"})
	if err != nil {
		t.Fatal(err)
	}
	RecordPlanningCall(t.Context(), PlanningCall{WorkspaceID: workspaceID, TaskID: taskID, Phase: "generation", ModelID: "fixture-model", InputTokens: 13, OutputTokens: 8, TotalTokens: 21, ModelCalls: 2, ToolCalls: 1})
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runtime.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	backendValue, err := NewBackend(BackendConfig{Kind: "greptimedb", Endpoint: greptimeEndpoint, Database: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for {
		report, queryErr := backendValue.QueryTask(t.Context(), TaskQuery{WorkspaceID: workspaceID, TaskID: taskID})
		if queryErr == nil {
			if report.Overview.Tokens.Input != 13 || report.Overview.Tokens.Output != 8 || report.Overview.LLMCalls != 2 || report.Overview.ToolCalls != 1 {
				t.Fatalf("unexpected persisted planning report: %+v", report.Overview)
			}
			if len(report.Trace.Spans) != 1 || report.Trace.Spans[0].Attributes["fusion.planning.phase"] != "generation" {
				t.Fatalf("persisted planning phase missing: %+v", report.Trace.Spans)
			}
			t.Logf("persisted synthetic planning telemetry workspace=%s task=%s trace=%s", workspaceID, taskID, report.Overview.TraceID)
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("planning telemetry was not queryable before deadline: %v", queryErr)
		case <-ticker.C:
		}
	}
}
