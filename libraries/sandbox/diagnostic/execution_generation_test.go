package sandboxdiagnostic

import (
	"context"
	"testing"
)

func TestExecutionGenerationBindsReportAndIdempotency(t *testing.T) {
	client, endpoint := startServer(t, ExecutorFunc(func(context.Context, Request) (Report, error) { return Report{Text: "ok"}, nil }), allow)
	request := testRequest()
	request.Target.ExecutionGeneration = 3
	report, err := client.Diagnose(t.Context(), endpoint, request)
	if err != nil || report.Target.ExecutionGeneration != 3 {
		t.Fatalf("execution generation=%d err=%v", report.Target.ExecutionGeneration, err)
	}
	// 同一运行实例代次中的新执行代次仍是不同目标，不能复用旧委托结果。
	request.Target.ExecutionGeneration++
	_, err = client.Diagnose(t.Context(), endpoint, request)
	assertRPCCode(t, err, -32602)
	request.Target.ExecutionGeneration = -1
	if err := validateRequest(request); err == nil {
		t.Fatal("negative execution generation accepted")
	}
}
