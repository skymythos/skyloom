package agentsservice

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// AuthorizeDiagnosticRun 沿用工具正文权限，避免通过原生文件诊断绕过内容读取限制。
// 只能看 Run 状态的普通成员不能获得 Sandbox 内的输入、输出及日志正文。
func (s *Service) AuthorizeDiagnosticRun(ctx context.Context, p iam.Principal, workspace, id string) (automation.Run, error) {
	run, err := s.GetRun(ctx, p, workspace, id)
	if err != nil {
		return automation.Run{}, err
	}
	if !toolContentAllowed(p, run) {
		return automation.Run{}, ErrForbidden
	}
	return run, nil
}
