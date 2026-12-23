package sandboxdiagnostic

import (
	"context"
	"testing"
)

func TestProjectTargetPassesDiagnosticProtocol(t *testing.T) {
	client, endpoint := startServer(t, ExecutorFunc(func(_ context.Context, request Request) (Report, error) {
		if request.Target.Kind != "project" || request.Target.ID != "project-1" {
			t.Error("business target was replaced by workload identity")
		}
		return Report{Text: "project diagnosed"}, nil
	}), allow)
	request := testRequest()
	request.Target.Kind, request.Target.ID = "project", "project-1"
	report, err := client.Diagnose(t.Context(), endpoint, request)
	if err != nil || report.Target != request.Target {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}
