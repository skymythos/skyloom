package application

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (a *roleAutoRuntime) PrepareWorkDirect(ctx context.Context, p identity.Principal, q collaboration.DirectDispatchRequest, session collaboration.Session) (string, error) {
	if q.WorkIntent == "" || q.WorkIntent == "discussion" {
		return "", nil
	}
	if q.WorkIntent == "change" && q.ExpectedRequirementRevision < 1 {
		return "", collaborationrun.ErrInvalid
	}
	root, err := a.service.ResolveOwnerWork(ctx, p, collaborationrun.WorkRouteQuery{OwnerUserID: p.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID})
	if errors.Is(err, collaborationrun.ErrNotFound) || err == nil && root.State != collaborationrun.RootActive {
		if q.WorkIntent == "change" {
			return "", collaborationrun.ErrRootNotActive
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if root.ContractVersion != collaborationrun.ContractFusionBot {
		return "", nil
	}
	members, err := a.repo.ListParticipants(ctx, root.ID)
	if err != nil {
		return "", err
	}
	matched := false
	for _, member := range members {
		if member.SessionID == session.ID {
			if !member.AcceptsNewDelegation() {
				return "", collaborationrun.ErrMembershipNotActive
			}
			matched = true
			break
		}
	}
	if !matched {
		// 用户直接 @ 的托管角色会话在 Work 中自动加入协作，后续委派与变更沿用同一成员集合。
		// 加入失败时普通讨论仍按原成员会话执行；需求变更新增目标则必须如实失败。
		if joinErr := a.autoEnrollDirectSession(ctx, p, root, session); joinErr != nil {
			if q.WorkIntent == "change" {
				return "", joinErr
			}
			return "", nil
		}
	}

	return root.ID, nil
}

func (a *roleAutoRuntime) DispatchWorkDirect(ctx context.Context, p identity.Principal, rootID string, q collaboration.DirectDispatchRequest, session collaboration.Session, turnID, invocationID string) (collaboration.InvocationResult, error) {
	root, err := a.repo.GetRoot(ctx, rootID)
	if err != nil {
		return collaboration.InvocationResult{}, err
	}
	if root.OwnerUserID != p.SubjectID || root.WorkspaceID != q.WorkspaceID || root.ConversationID != q.ConversationID {
		return collaboration.InvocationResult{}, collaborationrun.ErrForbidden
	}
	if q.WorkIntent == "change" {
		_, err = a.service.ApplyWorkChange(ctx, p, collaborationrun.WorkChangeInput{RootID: root.ID, CommandID: "direct-change-" + roleAutoDigest([]string{root.ID, q.IdempotencyKey})[:32], SourceKind: collaborationrun.WorkChangeHuman, ActorUserID: p.SubjectID, TargetSessionID: session.ID, ExpectedRequirementRevision: q.ExpectedRequirementRevision, ContentDigest: roleAutoDigest(q.Instruction)})
		if err != nil {
			return collaboration.InvocationResult{}, err
		}
	}
	d, err := a.service.Dispatch(ctx, p, collaborationrun.DispatchRequest{RootID: root.ID, SourceTurnID: turnID, DelegationID: invocationID, CoordinatorID: root.CoordinatorID, TargetSessionID: session.ID, Instruction: q.Instruction}, a.control)
	if err != nil {
		if d.SlotHeld {
			return collaboration.InvocationResult{}, errors.Join(collaboration.ErrExecutionUnavailable, err)
		}
		return collaboration.InvocationResult{}, err
	}
	status := collaboration.SessionWorking
	if d.State == collaborationrun.DelegationWaitingInput {
		status = collaboration.SessionInputRequired
	}
	if d.State == collaborationrun.DelegationSucceeded {
		status = collaboration.SessionReady
	}
	if d.State == collaborationrun.DelegationFailed {
		status = collaboration.SessionFailed
	}
	return collaboration.InvocationResult{InvocationID: d.ID, SessionID: d.TargetSessionID, ExecutionID: d.ExecutionID, Status: status}, nil
}
