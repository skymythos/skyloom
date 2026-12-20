package runtimebridge

import (
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

// toolFailureMapping 把一个固定恢复类别绑定到它接受的协作错误身份。
type toolFailureMapping struct {
	target error
	causes []error
}

// runtimeToolFailureMappings 从具体到通用排列；同一错误命中多个类别时以先登记者为准。
var runtimeToolFailureMappings = []toolFailureMapping{
	{agentruntime.ErrRuntimeToolCollaborationTargetNotMember, []error{collaborationrun.ErrTargetNotInRoot}},
	{agentruntime.ErrRuntimeToolCollaborationMembershipInactive, []error{collaborationrun.ErrMembershipNotActive}},
	{agentruntime.ErrRuntimeToolCollaborationRootInactive, []error{
		collaborationrun.ErrRootNotActive, collaborationrun.ErrDeadlineExceeded, collaborationrun.ErrAdmissionBlocked,
	}},
	{agentruntime.ErrRuntimeToolCollaborationUnauthorized, []error{
		collaborationrun.ErrNotCoordinator, collaborationrun.ErrSelfDelegation, collaborationrun.ErrDepthExceeded,
		collaborationrun.ErrForbidden, collaborationrun.ErrRootAuthorityRejected, collaborationrun.ErrRootFromContinuation,
		collaborationrun.ErrGroupProofRequired, collaboration.ErrForbidden,
	}},
	{agentruntime.ErrRuntimeToolCollaborationLimitReached, []error{
		collaborationrun.ErrConcurrencyLimit, collaborationrun.ErrTotalDelegationLimit, collaborationrun.ErrTokenBudget,
		collaborationrun.ErrCostBudget, collaborationrun.ErrWindowLimit, collaborationrun.ErrReworkLimit,
		collaborationrun.ErrContinuationLimit,
	}},
	{agentruntime.ErrRuntimeToolStateChanged, []error{
		collaborationrun.ErrConflict, collaborationrun.ErrIdempotencyConflict, collaborationrun.ErrTargetMismatch,
		collaborationrun.ErrFenceMismatch, collaborationrun.ErrLeaseHeld, collaborationrun.ErrLeaseExpired,
		collaborationrun.ErrAlreadyDispatched, collaborationrun.ErrAlreadyConsumed, collaborationrun.ErrExecutionUnverifiable,
		collaboration.ErrConflict,
	}},
	{agentruntime.ErrRuntimeToolResourceNotFound, []error{collaborationrun.ErrNotFound, collaboration.ErrNotFound}},
	{agentruntime.ErrRuntimeToolMemberNotReady, []error{employee.ErrNotReady, collaboration.ErrPersonalCredentialRequired}},
	{agentruntime.ErrRuntimeToolInvalidArguments, []error{collaborationrun.ErrInvalid, collaboration.ErrInvalid}},
	{agentruntime.ErrRuntimeToolDependencyUnavailable, []error{
		collaborationrun.ErrAuthorityDependency, collaborationrun.ErrRootAuthorityUnavailable,
		collaborationrun.ErrTargetUnavailable, collaborationrun.ErrEnforcementUnavailable,
		collaboration.ErrAgentUnavailable, collaboration.ErrExecutionUnavailable,
		collaboration.ErrExecutionBindingRequired, collaboration.ErrMemoryUnavailable,
	}},
}

// RuntimeToolFailure 把协作领域的固定 Go 错误身份映射为 Agent Runtime 的恢复类别。
// 只有这里登记的类别会保留固定指引；其余错误原样返回，由 RuntimeTool.Execute
// 折叠成通用失败，包装中的原始参数、依赖错误和自由文本不会出站。
func RuntimeToolFailure(err error) error {
	if err == nil {
		return nil
	}
	for _, mapping := range runtimeToolFailureMappings {
		for _, cause := range mapping.causes {
			if errors.Is(err, cause) {
				return mapping.target
			}
		}
	}
	return err
}
