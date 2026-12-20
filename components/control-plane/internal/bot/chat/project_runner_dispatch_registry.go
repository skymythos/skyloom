package workspaceagent

import (
	"context"
	"encoding/json"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

// runnerDispatchRegistry 只保存归属和平台批准，不保存 Runner 的派发阶段或执行队列。
type runnerDispatchRegistry interface {
	ClaimRunnerDispatchAuthority(context.Context, native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, error)
	RunnerDispatchAuthority(context.Context, native.ProjectDispatchAuthority) (*native.ProjectDispatchAuthority, error)
	RunnerDispatchAuthorities(context.Context) ([]native.ProjectDispatchAuthority, error)
	RecordRunnerDispatchDecision(context.Context, native.ProjectDispatchAuthority, api.ProjectDispatchDecision) error
	ApplyRunnerDispatchDecision(context.Context, native.ProjectDispatchAuthority, api.ProjectDispatchDecision) error
	PendingRunnerDispatchDecisions(context.Context, native.ProjectDispatchAuthority, string) ([]api.ProjectDispatchDecision, error)
	RunnerDispatchDecisionReplay(context.Context, native.ProjectDispatchAuthority, api.ProjectDispatchDecision) (bool, error)
	RunnerDispatchApproved(context.Context, native.ProjectDispatchAuthority, api.ProjectDispatchOperation) (bool, error)
}

func runnerAuthorityKey(scope native.ProjectDispatchAuthority) string {
	return projectdispatch.ScopeKey(api.ProjectDispatchOperation{OrganizationID: scope.OrganizationID, UserID: scope.UserID, ProjectDispatchRequest: api.ProjectDispatchRequest{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ParentConversationID: scope.ParentConversationID}})
}

func runnerAuthorityOperation(scope native.ProjectDispatchAuthority) ProjectThreadDispatchOperation {
	return ProjectThreadDispatchOperation{OrganizationID: scope.OrganizationID, UserID: scope.UserID, ProjectThreadDispatchRequest: ProjectThreadDispatchRequest{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ParentConversationID: scope.ParentConversationID}}
}

func runnerDecisionKey(q api.ProjectDispatchDecision) (string, string) {
	digest := projectdispatch.Hash(q)
	if q.RequestID != "" {
		return q.RequestID, digest
	}
	return digest, digest
}

func runnerAuthorityJSON(scope native.ProjectDispatchAuthority) json.RawMessage {
	raw, _ := json.Marshal(scope)
	return raw
}
