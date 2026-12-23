package sandboxdiagnostics

import (
	"context"
	"errors"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

// invokeBoundedDiagnostic 为现场执行留出独立预算，避免耗尽外层工具期限后丢失已存证据。
// 外层剩余 100 秒 → 现场最多 80 秒，随后仍在原请求中重验身份并返回失败报告；
// 用户取消或外层到期仍返回原错误，不将已取消请求转换为可发布的报告。
func (s *Service) invokeBoundedDiagnostic(ctx context.Context, p iam.Principal, endpoint diagnostics.Endpoint, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	budget := 80 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		// 传输取消后的终态采集最多还需 5 秒，短预算也须留出采集与授权重验时间。
		budget = min(budget, remaining-max(remaining/5, 10*time.Second))
	}
	liveCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var report sandboxdiagnostic.Report
	var err error
	if budget > 0 {
		report, err = s.invokeDiagnostic(liveCtx, p, endpoint, request)
	}
	if ctx.Err() != nil {
		return sandboxdiagnostic.Report{}, ctx.Err()
	}
	if budget <= 0 || errors.Is(liveCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		report = sandboxdiagnostic.Report{
			DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "failed",
			Text:        "Sandbox 现场诊断超时，未取得完整的实时取证报告。以下保留控制面已保存的证据，请区分已确认的失败记录与尚未核实的现场原因。",
			Limitations: []string{"现场诊断已到执行时限；未修复或重试业务。", "控制面已保存的记录不能证明当前文件、进程或网络状态。"},
		}
		return report, nil
	}
	return report, err
}
