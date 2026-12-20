package agentsservice

import (
	"context"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func (s *Service) validatePlatformDelivery(ctx context.Context, workspace string, target automation.DeliverTarget) error {
	if s.PlatformDelivery == nil {
		return refuse(CodeDeliverTargetUnavailable, "", "")
	}
	if !automation.IsPlatformBotConnector(target.PlatformBotID) || target.ExternalUserID == "" || target.ExternalChatID != "" {
		return refuse(CodeDeliverTargetInvalid, "", "")
	}
	return s.PlatformDelivery(ctx, workspace, target)
}

// AuthorizePlatformDelivery 将投递目标与 Run 冻结值对比，并复核发起者与执行者权限。
func (s *Service) AuthorizePlatformDelivery(ctx context.Context, workspace, id string, generation uint64, target automation.DeliverTarget) error {
	run, err := s.Store.GetRun(ctx, workspace, id)
	if err != nil {
		return err
	}
	if !terminalRunStatus(run.Status) || runGeneration(run) != generation || run.Origin != nil || run.DeliverTo == nil || *run.DeliverTo != target || run.NotificationSuppressed() {
		return ErrForbidden
	}
	for _, user := range []string{run.CreatedBy, run.RunAs} {
		if _, err = s.writablePrincipal(ctx, user, workspace); err != nil {
			return err
		}
	}
	return s.validatePlatformDelivery(ctx, workspace, target)
}
