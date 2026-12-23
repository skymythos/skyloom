package agentsservice

import (
	"context"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"slices"
)

// invocationPrincipal 对可信 IM 请求固定使用发消息者，其他入口保留发布时的执行身份。
func (s *Service) invocationPrincipal(ctx context.Context, caller iam.Principal, def automation.Definition, origin *automation.MessageOrigin) (iam.Principal, error) {
	if origin == nil {
		return s.agentPrincipal(ctx, caller, def)
	}
	if caller.IsService() || !allowed(caller, def.WorkspaceID, true) {
		return iam.Principal{}, ErrForbidden
	}
	return caller, nil
}

func (s *Service) validateMessageOrigin(ctx context.Context, workspace, id string, origin *automation.MessageOrigin) error {
	if origin == nil {
		return nil
	}
	if slices.Contains([]string{origin.Provider, origin.ConnectionID, origin.TenantID, origin.ChatID, origin.MessageID, origin.RootMessageID}, "") {
		return ErrInvalid
	}

	if s.Lifecycle == nil {
		return nil
	}
	flow, err := s.Lifecycle.GetFlow(ctx, workspace, id)
	if err != nil {
		return err
	}
	if flow.Paused {
		return ErrFlowPaused
	}
	return nil
}
