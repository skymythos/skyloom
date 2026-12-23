package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type diagnosticTimeoutTransport struct {
	after func()
}

func (f diagnosticTimeoutTransport) Diagnose(ctx context.Context, _ diagnostics.Endpoint, _ sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	<-ctx.Done()
	if f.after != nil {
		f.after()
	}
	return sandboxdiagnostic.Report{}, ctx.Err()
}

// 原实现一直占用外层工具的全部期限，导致已有 clone 失败证据也无法返回。
// 缩短外层期限后仍驱动真实服务流程，验证现场超时先结束、证据保留和外层仍可写回。
func TestSandboxDiagnosticTimeoutReturnsSavedEvidenceBeforeCallerDeadline(t *testing.T) {
	t.Parallel()
	service, _, _, _, p, request := newDiagnosticFlowFixture()
	service.Transport = diagnosticTimeoutTransport{}
	ctx, cancel := context.WithTimeout(t.Context(), 11*time.Second)
	defer cancel()
	report, err := service.DiagnoseSandbox(ctx, p, request)
	if err != nil || ctx.Err() != nil || report.Status != "failed" || !strings.Contains(report.Text, "现场诊断超时") {
		t.Fatalf("report=%+v err=%v caller=%v", report, err, ctx.Err())
	}
	if len(report.Evidence) != 1 || report.Evidence[0].Text != "saved timeout" || report.DelegationID != request.DelegationID {
		t.Fatalf("saved evidence or request binding lost: %+v", report)
	}
	for _, limitation := range report.Limitations {
		if strings.Contains(limitation, "没有可用的持久化取证记录") {
			t.Fatalf("saved evidence contradicted by limitations: %+v", report)
		}
	}
}

func TestSandboxDiagnosticTransportFailureKeepsSavedEvidenceConsistent(t *testing.T) {
	t.Parallel()
	service, _, _, transport, p, request := newDiagnosticFlowFixture()
	transport.err = errors.New("diagnostic transport unavailable")
	report, err := service.DiagnoseSandbox(t.Context(), p, request)
	if err != nil || report.Status != "failed" || len(report.Evidence) != 1 {
		t.Fatalf("transport failure lost saved evidence: report=%+v err=%v", report, err)
	}
	for _, limitation := range report.Limitations {
		if strings.Contains(limitation, "没有可用的持久化取证记录") {
			t.Fatalf("saved evidence contradicted by limitations: %+v", report)
		}
	}
}

func TestSandboxDiagnosticTimeoutSkipsLiveWithoutCleanupBudget(t *testing.T) {
	t.Parallel()
	service, _, _, transport, p, request := newDiagnosticFlowFixture()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	report, err := service.DiagnoseSandbox(ctx, p, request)
	if err != nil || ctx.Err() != nil || transport.calls != 0 || report.Status != "failed" || len(report.Evidence) != 1 {
		t.Fatalf("insufficient budget started live execution or lost evidence: report=%+v calls=%d err=%v", report, transport.calls, err)
	}
}

func TestSandboxDiagnosticTimeoutStillRejectsChangedTarget(t *testing.T) {
	t.Parallel()
	service, development, _, _, p, request := newDiagnosticFlowFixture()
	service.Transport = diagnosticExpiredTransport{after: func() { development.environment.Generation++ }}
	report, err := service.DiagnoseSandbox(t.Context(), p, request)
	if !errors.Is(err, workspaceagent.ErrConflict) || report.DelegationID != "" || len(report.Evidence) != 0 {
		t.Fatalf("timeout published a stale target: report=%+v err=%v", report, err)
	}
}

type diagnosticExpiredTransport struct {
	after func()
}

func (f diagnosticExpiredTransport) Diagnose(context.Context, diagnostics.Endpoint, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	if f.after != nil {
		f.after()
	}
	return sandboxdiagnostic.Report{}, context.DeadlineExceeded
}

func TestSandboxDiagnosticTimeoutPreservesCallerCancellation(t *testing.T) {
	t.Parallel()
	service, _, _, _, p, request := newDiagnosticFlowFixture()
	ctx, cancel := context.WithCancel(t.Context())
	// 取消从已开始的现场调用触发，不能退化为入口处的取消检查。
	service.Transport = diagnosticCancelTransport{cancel: cancel}
	defer cancel()
	report, err := service.DiagnoseSandbox(ctx, p, request)
	if !errors.Is(err, context.Canceled) || report.DelegationID != "" || len(report.Evidence) != 0 {
		t.Fatalf("canceled request published evidence: report=%+v err=%v", report, err)
	}
}

type diagnosticCancelTransport struct {
	cancel context.CancelFunc
}

func (f diagnosticCancelTransport) Diagnose(ctx context.Context, _ diagnostics.Endpoint, _ sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	f.cancel()
	<-ctx.Done()
	return sandboxdiagnostic.Report{}, ctx.Err()
}
