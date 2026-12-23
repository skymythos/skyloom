package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectMutationScope = environment.ProjectMutationScope

type projectPurgeRepository interface {
	projectPurgeReceipt(context.Context, projectMutationScope, string) (bool, error)
	finishProjectPurge(context.Context, projectMutationScope, string, []string) error
}

func projectScope(user, workspace, project string) projectMutationScope {
	return projectMutationScope{User: user, Workspace: workspace, Project: project}
}

func (a *Application) purgeProject(ctx context.Context, p iam.Principal, q api.Request) (json.RawMessage, error) {
	value, err := parseProjectPurge(q, p)
	if err != nil {
		return nil, err
	}
	repo, ok := a.dispatches.(projectPurgeRepository)
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	runner, ok := a.turns.repository.(projectRepository)
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	if err = a.validatePurgeEnvironment(ctx, p, q); err != nil {
		return nil, err
	}
	scope := projectScope(p.SubjectID, q.WorkspaceID, q.ProjectID)
	digest := dispatchHash([]any{q.IdempotencyKey, q.ExpectedRevision, value.ConfirmName})
	complete, err := repo.projectPurgeReceipt(ctx, scope, digest)
	if err != nil {
		return nil, err
	}
	result, _ := json.Marshal(api.ProjectPurgeResult{ProjectID: q.ProjectID, Purged: true})
	if complete {
		return result, nil
	}
	receipt, err := callProjectPurge(ctx, runner, p.SubjectID, q)
	if err != nil {
		return nil, err
	}
	if receipt.NotStarted {
		return nil, notStartedProjectPurgeError(receipt.Reason)
	}
	if err = repo.finishProjectPurge(ctx, scope, digest, receipt.ConversationIDs); err != nil {
		return nil, err
	}
	a.removeProjectDirectoryBestEffort(ctx, p.SubjectID, q.WorkspaceID, q.ProjectID, receipt.ConversationIDs)
	return result, nil
}

func parseProjectPurge(q api.Request, p iam.Principal) (api.ProjectPurgeRequest, error) {
	var value api.ProjectPurgeRequest
	if p.IsService() || q.ProjectID == "" || q.ExpectedRevision == 0 || strings.TrimSpace(q.IdempotencyKey) == "" {
		return value, ErrInvalid
	}
	if json.Unmarshal(q.Value, &value) != nil || strings.TrimSpace(value.ConfirmName) == "" {
		return value, ErrInvalid
	}
	return value, nil
}

func (a *Application) validatePurgeEnvironment(ctx context.Context, p iam.Principal, q api.Request) error {
	if a.ValidateProjectTarget == nil {
		return nil
	}
	return a.ValidateProjectTarget(ctx, p, q.WorkspaceID, q.ProjectID)
}

func callProjectPurge(ctx context.Context, runner projectRepository, user string, q api.Request) (api.ProjectPurgeResult, error) {
	var receipt api.ProjectPurgeResult
	raw, err := runner.CallProject(ctx, user, q)
	if err != nil {
		return receipt, err
	}
	if json.Unmarshal(raw, &receipt) != nil || receipt.ProjectID != q.ProjectID || receipt.Purged == receipt.NotStarted {
		return receipt, ErrAgentServerUnavailable
	}
	return receipt, nil
}

func notStartedProjectPurgeError(reason string) error {
	switch reason {
	case "conflict", "active", "preflight_failed":
		return ErrConflict
	case "invalid":
		return ErrInvalid
	case "unavailable":
		return ErrCapabilityUnavailable
	default:
		return ErrAgentServerUnavailable
	}
}
