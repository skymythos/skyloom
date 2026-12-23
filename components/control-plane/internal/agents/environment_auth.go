package agentsservice

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// CodeEnvironmentScope 表示定义引用的环境不属于定义的工作区，或是平台级环境。
const CodeEnvironmentScope = "environment_scope"

// checkEnvironmentScope 确认定义引用的每个环境都可以解析，并且属于定义的工作区。
// 平台级环境（WorkspaceID 为空）不能被编排引用。Check 只做这项检查，所以成员仍能
// 检查引用环境的草稿。
func (s *Service) checkEnvironmentScope(ctx context.Context, p iam.Principal, def automation.Definition) error {
	ids := automation.EnvironmentIDs(def)
	if len(ids) == 0 {
		return nil
	}
	if s.Environments == nil {
		return ErrUnavailable
	}
	for _, id := range ids {
		environment, err := s.Environments.ResolveEnvironmentCapabilities(ctx, p, id)
		if err != nil {
			return environmentFailure(err, id)
		}
		if err := environmentOwner(def.WorkspaceID, environment); err != nil {
			return err
		}
	}
	return nil
}
