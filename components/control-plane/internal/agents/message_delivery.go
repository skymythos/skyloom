package agentsservice

import (
	"context"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// AuthorizeMessageDelivery 复核冻结来源、当前代次、发起者与 RunAs，不能改投其他连接或会话。
func (s *Service) AuthorizeMessageDelivery(ctx context.Context, workspace, id string, generation uint64, origin *automation.MessageOrigin) error {
	run, err := s.Store.GetRun(ctx, workspace, id)
	if err != nil {
		return err
	}
	if !terminalRunStatus(run.Status) || runGeneration(run) != generation || !sameMessageScope(run.Origin, origin) || run.Origin.MessageID != origin.MessageID {
		return ErrForbidden
	}
	for _, id := range []string{run.CreatedBy, run.RunAs} {
		if _, err = s.writablePrincipal(ctx, id, workspace); err != nil {
			return err
		}
	}
	return nil
}
