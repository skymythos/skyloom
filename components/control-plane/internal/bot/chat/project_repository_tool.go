package workspaceagent

import (
	"context"
	"encoding/json"
	"path"
	"strings"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectRepositoryToolResult struct {
	DetachedRepositories []string                                        `json:"detachedRepositories,omitempty"`
	Status               string                                          `json:"status"`
	Project              api.ProjectIdentity                             `json:"project"`
	Repositories         []conversationworkspace.Repository              `json:"repositories"`
	CloneProgress        []conversationworkspace.RepositoryCloneProgress `json:"cloneProgress,omitempty"`
	Truncated            bool                                            `json:"truncated"`
}

func (a *Application) projectRepositoriesTool(ctx context.Context, principal iam.Principal, workspace string, raw json.RawMessage) (json.RawMessage, error) {
	var request struct {
		ProjectID string `json:"projectId"`
		Query     string `json:"query"`
	}
	if json.Unmarshal(raw, &request) != nil {
		return nil, ErrInvalid
	}
	project, err := a.projectToolIdentity(ctx, principal, workspace, request.ProjectID)
	if err != nil {
		return nil, err
	}
	source, err := a.ListProjectRepositories(ctx, principal, workspace, request.ProjectID)
	if err != nil {
		return nil, err
	}
	pending, err := a.pendingProjectClones(ctx, principal, workspace, request.ProjectID)
	if err != nil {
		return nil, err
	}
	source.CloneProgress = mergeProjectCloneProgress(source.CloneProgress, pending)
	result, err := projectRepositoryProjection(project, source, strings.TrimSpace(request.Query))
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func (a *Application) projectToolIdentity(ctx context.Context, principal iam.Principal, workspace, id string) (api.ProjectIdentity, error) {
	raw, err := a.ProjectOperation(ctx, principal, api.Request{Operation: "project.get", WorkspaceID: workspace, ProjectID: id})
	if err != nil {
		return api.ProjectIdentity{}, err
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil || !validProjectRoot(project.RootPath) {
		return api.ProjectIdentity{}, ErrAgentServerUnavailable
	}
	if project.ID != id || project.WorkspaceID != workspace || project.UserID != principal.SubjectID {
		return api.ProjectIdentity{}, ErrForbidden
	}
	return api.ProjectIdentity{ID: project.ID, WorkspaceID: workspace, Name: project.Name, RootPath: project.RootPath, Revision: project.Revision, Archived: project.Archived}, nil
}

func validProjectRoot(root string) bool {
	return path.IsAbs(root) && path.Clean(root) == root && !strings.ContainsRune(root, '\x00')
}

// pendingProjectClones 包含尚未进入 Runtime 的排队任务，避免把暂未 checkout 误判为缺失。
func (a *Application) pendingProjectClones(ctx context.Context, principal iam.Principal, workspace, project string) ([]conversationworkspace.RepositoryCloneProgress, error) {
	if a.repositoryCloneJobs == nil {
		return nil, nil
	}
	jobs, err := a.ListProjectRepositoryClones(ctx, principal, workspace, project)
	if err != nil {
		return nil, err
	}
	var pending []conversationworkspace.RepositoryCloneProgress
	for _, job := range jobs {
		if job.State == RepositoryCloneQueued || job.State == RepositoryCloneRunning {
			pending = append(pending, conversationworkspace.RepositoryCloneProgress{ID: job.ID, Path: job.Path, Stage: job.State})
		}
	}
	return pending, nil
}

func mergeProjectCloneProgress(actual, pending []conversationworkspace.RepositoryCloneProgress) []conversationworkspace.RepositoryCloneProgress {
	seen := make(map[string]bool, len(actual))
	for _, progress := range actual {
		seen[progress.ID] = true
	}
	for _, progress := range pending {
		if !seen[progress.ID] {
			actual = append(actual, progress)
		}
	}
	return actual
}

// projectRepositoryProjection 仅按真实 checkout 名称和路径匹配；目录边界不允许越出项目。
// easy-filebeat -> repositories/easy-filebeat；查不到且仍在克隆/结果截断 -> incomplete。
func projectRepositoryProjection(project api.ProjectIdentity, source conversationworkspace.RepositoryList, query string) (projectRepositoryToolResult, error) {
	result := projectRepositoryToolResult{Project: project, Repositories: []conversationworkspace.Repository{}, CloneProgress: source.CloneProgress, Truncated: source.Truncated}
	for _, relative := range source.DetachedRepositories {
		if !validProjectRepositoryPath(relative) {
			return result, ErrAgentServerUnavailable
		}
		result.DetachedRepositories = append(result.DetachedRepositories, "repositories/"+relative)
	}
	for _, repository := range source.Repositories {
		relative := repository.Path
		if !validProjectRepositoryPath(relative) {
			return result, ErrAgentServerUnavailable
		}
		repository.Path = "repositories/" + relative
		if projectRepositoryMatches(project.RootPath, relative, repository, query) {
			result.Repositories = append(result.Repositories, repository)
		}
	}
	result.Status = projectRepositoryStatus(query, len(result.Repositories), source.Truncated || len(source.CloneProgress) > 0)
	return result, nil
}

func validProjectRepositoryPath(relative string) bool {
	return api.ValidRepositoryPath(relative)
}

func projectRepositoryMatches(root, relative string, repository conversationworkspace.Repository, query string) bool {
	return query == "" || strings.EqualFold(query, repository.Name) || query == relative || path.Clean(query) == repository.Path || path.Clean(query) == path.Join(root, repository.Path)
}

func projectRepositoryStatus(query string, count int, incomplete bool) string {
	switch {
	case incomplete:
		return "incomplete"
	case query == "":
		return "list"
	case count > 1:
		return "ambiguous"
	case count == 1:
		return "matched"
	default:
		return "not_found"
	}
}
