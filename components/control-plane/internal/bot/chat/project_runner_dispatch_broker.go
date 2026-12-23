package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ReconcileRunnerDispatchPreparation 领取一次本地准备请求；实际调度及队列状态由 Runner 拥有。
func (a *Application) ReconcileRunnerDispatchPreparation(ctx context.Context, authority native.ProjectDispatchAuthority) error {
	if a == nil || a.dispatchPrincipals == nil {
		return ErrCapabilityUnavailable
	}
	principal, err := a.dispatchPrincipals.ResolveActivePrincipal(ctx, authority.UserID)
	if err != nil || !runnerDispatchPrincipalMatches(principal, authority) {
		return ErrForbidden
	}
	raw, err := a.CallRunnerProjectDispatch(ctx, principal, api.DispatchClaim, api.ProjectDispatchCommand{Authority: authority})
	if err != nil {
		return err
	}
	var preparation api.ProjectDispatchPreparation
	if json.Unmarshal(raw, &preparation) != nil || preparation.Record.Authority != authority {
		return ErrForbidden
	}
	return a.completeRunnerDispatchPreparation(ctx, principal, preparation)
}

func runnerDispatchPrincipalMatches(principal iam.Principal, authority native.ProjectDispatchAuthority) bool {
	return principal.SubjectID == authority.UserID && !principal.IsService() && principal.CanAccessWorkspace(authority.WorkspaceID) && dispatchOrganization(principal, authority.WorkspaceID) == authority.OrganizationID
}

func (a *Application) completeRunnerDispatchPreparation(ctx context.Context, principal iam.Principal, preparation api.ProjectDispatchPreparation) error {
	disposition, prepareErr := a.PrepareRunnerDispatchClaim(ctx, principal, preparation)
	if prepareErr == nil && disposition == "accepted" {
		return nil // Accept 已与本地派发回执同事务提交；不能提前释放 claim。
	}
	if prepareErr != nil {
		disposition = runnerDispatchDisposition(prepareErr)
	}
	prepared := api.ProjectDispatchPrepared{Claim: preparation.Claim, Disposition: disposition}
	if prepareErr != nil {
		prepared.FailureCode = "platform_preparation_failed"
		prepared.Message = "平台授权或执行准备未完成"
	}
	// 即使准备请求取消，也尝试交还租约；失败仍由 Runner 的租约恢复处理。
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, finishErr := a.CallRunnerProjectDispatch(finishCtx, principal, api.DispatchPrepared, api.ProjectDispatchCommand{Authority: preparation.Record.Authority, Prepared: &prepared})
	return errors.Join(prepareErr, finishErr)
}
