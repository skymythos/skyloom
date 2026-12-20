package observability

import (
	"os"
	"testing"
)

func TestGreptimeBackendIntegration(t *testing.T) {
	endpoint := os.Getenv("FUSION_TEST_GREPTIME_ENDPOINT")
	if endpoint == "" {
		t.Skip("set FUSION_TEST_GREPTIME_ENDPOINT to run the durable telemetry query test")
	}
	workspaceID := os.Getenv("FUSION_TEST_GREPTIME_WORKSPACE_ID")
	taskID := os.Getenv("FUSION_TEST_GREPTIME_TASK_ID")
	if workspaceID == "" || taskID == "" {
		t.Fatal("FUSION_TEST_GREPTIME_WORKSPACE_ID and FUSION_TEST_GREPTIME_TASK_ID are required")
	}
	backend, err := NewBackend(BackendConfig{Kind: "greptimedb", Endpoint: endpoint, Database: os.Getenv("FUSION_TEST_GREPTIME_DATABASE"), Username: os.Getenv("FUSION_TEST_GREPTIME_USERNAME"), Password: os.Getenv("FUSION_TEST_GREPTIME_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	report, err := backend.QueryTask(t.Context(), TaskQuery{WorkspaceID: workspaceID, TaskID: taskID})
	if err != nil {
		t.Fatal(err)
	}
	if report.Trace.Availability != AvailabilityAvailable || len(report.Trace.Spans) == 0 || report.Trace.TraceID == "" {
		t.Fatalf("unexpected durable report: %#v", report)
	}
}
