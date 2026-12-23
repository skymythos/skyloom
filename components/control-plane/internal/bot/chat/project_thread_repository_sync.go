package workspaceagent

import (
	"context"
	"encoding/json"
	"slices"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectRepositorySyncer interface {
	SyncProjectRepository(context.Context, iam.Principal, conversationworkspace.RepositoryCloneRequest, conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositorySyncResult, error)
}

func (a *Application) syncThreadRepositories(ctx context.Context, principal iam.Principal, request api.Request) error {
	var input api.ThreadCreate
	if json.Unmarshal(request.Value, &input) != nil {
		return ErrInvalid
	}
	project, err := a.repositoryProject(ctx, principal, request.WorkspaceID, request.ProjectID, true)
	if err != nil {
		return err
	}
	bindings, err := threadRepositorySyncBindings(project, input.Repositories)
	if err != nil || len(bindings) == 0 {
		return err
	}
	if project.UserID != principal.SubjectID {
		return ErrForbidden
	}
	if err = a.requireThreadSyncReady(ctx, principal, request, input.ParentConversationID, bindings); err != nil {
		return err
	}
	branch, err := api.ProjectBaseBranch(project.Instructions)
	if err != nil {
		return ErrInvalid
	}
	return a.syncBoundThreadRepositories(ctx, principal, request, branch, bindings)
}

func (a *Application) syncBoundThreadRepositories(ctx context.Context, principal iam.Principal, request api.Request, branch string, bindings []api.RepositoryBinding) error {
	syncer, ok := a.workspace.(projectRepositorySyncer)
	if !ok {
		return ErrCapabilityUnavailable
	}
	if a.repositoryCredentials == nil {
		return conversationworkspace.ErrCloneAuthentication
	}
	for _, binding := range bindings {
		if binding.ConnectorID == "" {
			return conversationworkspace.ErrCloneAuthentication
		}
		credential, resolveErr := a.repositoryCredentials.ResolveRepositoryCloneCredential(ctx, principal.SubjectID, binding.RepositoryURL, binding.ConnectorID)
		if resolveErr != nil {
			return resolveErr
		}
		_, err := syncer.SyncProjectRepository(ctx, principal, conversationworkspace.RepositoryCloneRequest{
			WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID,
			URL: binding.RepositoryURL, ConnectorID: binding.ConnectorID, Directory: binding.Directory, Branch: branch,
		}, credential)
		if err != nil {
			return err
		}
	}
	return nil
}

// nil 继承关联集合，显式空数组不选仓库；无绑定的旧 checkout 缺少可信远端和凭据引用，不能静默使用旧 HEAD。
func threadRepositorySyncBindings(project api.Project, selected []string) ([]api.RepositoryBinding, error) {
	if err := validateDispatchRepositoryScope(project, selected); err != nil {
		return nil, err
	}
	available := requiredProjectBindings(project)
	if selected == nil {
		return available, nil
	}
	bindings := make([]api.RepositoryBinding, 0, len(selected))
	for _, directory := range selected {
		index := slices.IndexFunc(available, func(binding api.RepositoryBinding) bool { return binding.Directory == directory })
		if index < 0 {
			return nil, ErrCapabilityUnavailable
		}
		bindings = append(bindings, available[index])
	}
	return bindings, nil
}

func (a *Application) requireThreadSyncReady(ctx context.Context, principal iam.Principal, request api.Request, parentID string, bindings []api.RepositoryBinding) error {
	parent, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, parentID)
	if err != nil {
		return err
	}
	if parent.UserID != principal.SubjectID || parent.WorkspaceID != request.WorkspaceID || parent.ProjectID != request.ProjectID || parent.ThreadID != "" {
		return ErrForbidden
	}
	return a.requireThreadSyncCheckoutsReady(ctx, principal, request, bindings)
}

func (a *Application) requireThreadSyncCheckoutsReady(ctx context.Context, principal iam.Principal, request api.Request, bindings []api.RepositoryBinding) error {
	actual, err := a.actualProjectRepositories(ctx, principal, request.WorkspaceID, request.ProjectID)
	if err != nil {
		return err
	}
	if a.repositoryCloneJobs == nil {
		return ErrCapabilityUnavailable
	}
	jobs, err := a.repositoryCloneJobs.ListProjectRepositoryClones(ctx, principal.SubjectID, request.WorkspaceID, request.ProjectID, "")
	if err != nil {
		return err
	}
	resources, err := repositoryPreparationResources(bindings, actual, jobs)
	if err != nil {
		return err
	}
	if aggregateConversationPreparation(resources).State != "ready" {
		return ErrConversationNotReady
	}
	return nil
}
