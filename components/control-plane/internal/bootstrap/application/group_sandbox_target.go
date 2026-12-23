package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type groupExecutionTargets struct {
	router   groupSandboxRouter
	fallback collaboration.ExecutionTargetResolver
}

func (r groupExecutionTargets) ResolveExecutionTarget(ctx context.Context, p iam.Principal, workspace, conversation string) (collaboration.ExecutionTarget, error) {
	groupID, err := r.router.groupID(ctx, p, api.Request{WorkspaceID: workspace, ConversationID: conversation})
	if err != nil {
		return collaboration.ExecutionTarget{}, err
	}
	if groupID == "" {
		return r.fallback.ResolveExecutionTarget(ctx, p, workspace, conversation)
	}
	access, err := r.router.runtime.Acquire(ctx, groupID, p.SubjectID)
	if err != nil {
		return collaboration.ExecutionTarget{}, err
	}
	defer func() { _ = r.router.runtime.Release(ctx, groupID, access.LeaseID) }()
	return collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetCloud, OwnerID: p.SubjectID, EnvironmentID: access.EnvironmentID, Generation: access.Generation}, nil
}

func (x groupChatExecution) executionTarget(ctx context.Context, p iam.Principal, q grouphttp.ExecuteRequest) (collaboration.ExecutionTarget, func(), error) {
	if x.sandboxes == nil {
		target, err := x.targets.ResolveExecutionTarget(ctx, p, q.WorkspaceID, q.ConversationID)
		return target, func() {}, err
	}
	access, err := x.sandboxes.Acquire(ctx, q.GroupChatID, p.SubjectID)
	if err != nil {
		return collaboration.ExecutionTarget{}, func() {}, err
	}
	// Target.OwnerID is the executing principal; the lifecycle Access.OwnerID
	// separately identifies the GroupChat that owns the runtime and volume.
	target := collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetCloud,
		OwnerID: p.SubjectID, EnvironmentID: access.EnvironmentID, Generation: access.Generation}
	return target, (groupSandboxRouter{runtime: x.sandboxes}).keepLease(ctx, access, p.SubjectID), nil
}
