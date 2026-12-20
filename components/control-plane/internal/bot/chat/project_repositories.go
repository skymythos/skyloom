package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/google/uuid"
)

func (a *Application) authorizeRepositoryProject(ctx context.Context, principal iam.Principal, workspaceID, projectID string, write bool) error {
	_, err := a.repositoryProject(ctx, principal, workspaceID, projectID, write)
	return err
}

func (a *Application) repositoryProject(ctx context.Context, principal iam.Principal, workspaceID, projectID string, write bool) (api.Project, error) {
	if !a.canAccessRepositoryProject(principal, workspaceID, projectID) {
		return api.Project{}, ErrForbidden
	}
	raw, err := a.ProjectOperation(ctx, principal, api.Request{Operation: "project.get", WorkspaceID: workspaceID, ProjectID: projectID})
	if err != nil {
		return api.Project{}, err
	}
	var project api.Project
	if json.Unmarshal(raw, &project) != nil || project.ID != projectID || project.WorkspaceID != workspaceID {
		return project, ErrInvalid
	}
	if write && project.Archived {
		return project, ErrConflict
	}
	return project, nil
}

func (a *Application) canAccessRepositoryProject(principal iam.Principal, workspaceID, projectID string) bool {
	return a != nil && principal.SubjectID != "" && principal.CanAccessWorkspace(workspaceID) && strings.TrimSpace(projectID) != ""
}

// StartProjectRepositoryClone 将一次请求排入用户项目目录；同一 requestId 重试返回原任务，归档项目拒绝新任务。
func (a *Application) StartProjectRepositoryClone(ctx context.Context, principal iam.Principal, request RepositoryCloneStartRequest) (RepositoryCloneJob, error) {
	if a == nil {
		return RepositoryCloneJob{}, ErrInvalid
	}
	if a.repositoryCloneJobs == nil {
		return RepositoryCloneJob{}, conversationworkspace.ErrUnavailable
	}
	request.WorkspaceID, request.ProjectID, request.RequestID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ProjectID), strings.TrimSpace(request.RequestID)
	if !validProjectCloneRequest(request) {
		return RepositoryCloneJob{}, ErrInvalid
	}
	destination, err := conversationworkspace.RepositoryCloneDirectory(request.RepositoryCloneRequest)
	if err != nil {
		return RepositoryCloneJob{}, ErrInvalid
	}
	if err = a.authorizeRepositoryProject(ctx, principal, request.WorkspaceID, request.ProjectID, true); err != nil {
		return RepositoryCloneJob{}, err
	}
	machineID := ""
	if a.ValidateProjectTarget != nil {
		err = a.ValidateProjectTarget(ctx, principal, request.WorkspaceID, request.ProjectID)
		if err != nil {
			return RepositoryCloneJob{}, err
		}
	}
	budget, err := a.resolveCloneBudget(ctx, principal, "")
	if err != nil {
		return RepositoryCloneJob{}, err
	}
	now := time.Now().UTC()
	record, err := a.repositoryCloneJobs.CreateRepositoryClone(ctx, repositoryCloneRecord{
		RepositoryCloneJob: RepositoryCloneJob{ID: uuid.NewString(), Path: "repositories/" + destination, State: RepositoryCloneQueued, CreatedAt: now, UpdatedAt: now},
		WorkspaceID:        request.WorkspaceID, ProjectID: request.ProjectID, MachineID: machineID, UserID: principal.SubjectID,
		RequestID: request.RequestID, RequestSHA256: repositoryCloneDigest(request), URL: request.URL, Branch: request.Branch,
		Directory: request.Directory, ConnectorID: request.ConnectorID, DestinationKey: destination, BudgetTotal: budget.Total.String(),
	}, 20)
	if err != nil {
		return RepositoryCloneJob{}, err
	}
	return repositoryCloneJob(record), nil
}

// ListProjectRepositoryClones 校验当前项目权限后返回当前执行环境的持久化任务。
func (a *Application) ListProjectRepositoryClones(ctx context.Context, principal iam.Principal, workspaceID, projectID string) ([]RepositoryCloneJob, error) {
	if a == nil || a.repositoryCloneJobs == nil {
		return nil, conversationworkspace.ErrUnavailable
	}
	if err := a.authorizeRepositoryProject(ctx, principal, workspaceID, projectID, false); err != nil {
		return nil, err
	}
	machineID := ""
	if a.ValidateProjectTarget != nil {
		err := a.ValidateProjectTarget(ctx, principal, workspaceID, projectID)
		if err != nil {
			return nil, err
		}
	}
	records, err := a.repositoryCloneJobs.ListProjectRepositoryClones(ctx, principal.SubjectID, workspaceID, projectID, machineID)
	if err != nil {
		return nil, err
	}
	jobs := make([]RepositoryCloneJob, len(records))
	for i := range records {
		jobs[i] = repositoryCloneJob(records[i])
	}
	return jobs, nil
}

// repositoryCloneJob 从持久化请求恢复可编辑输入，不改变历史记录。
// 例如省略 directory 的 repo.git 返回实际目标 repo；带凭据或无效目录的历史记录不返回 retryInput。
func repositoryCloneJob(record repositoryCloneRecord) RepositoryCloneJob {
	job := record.RepositoryCloneJob
	job.RetryInput = nil
	request := conversationworkspace.RepositoryCloneRequest{URL: record.URL, Branch: record.Branch, Directory: record.DestinationKey, ConnectorID: record.ConnectorID}
	directory, err := conversationworkspace.RepositoryCloneDirectory(request)
	if err != nil || (record.ProjectID == "" && record.ConversationID == "") || record.Path != "repositories/"+directory {
		return job
	}
	job.RetryInput = &RepositoryCloneRetryInput{URL: request.URL, Directory: directory, Branch: request.Branch, ConnectorID: request.ConnectorID}
	return job
}

// ListProjectRepositories 从当前项目的实际运行目录读取 Git 仓库，不从任务状态推断仓库存在。
func (a *Application) ListProjectRepositories(ctx context.Context, principal iam.Principal, workspaceID, projectID string) (conversationworkspace.RepositoryList, error) {
	if a == nil || a.workspace == nil {
		return conversationworkspace.RepositoryList{}, conversationworkspace.ErrUnavailable
	}
	project, err := a.repositoryProject(ctx, principal, workspaceID, projectID, false)
	if err != nil {
		return conversationworkspace.RepositoryList{}, err
	}
	result, err := a.actualProjectRepositories(ctx, principal, workspaceID, projectID)
	result.DetachedRepositories = append([]string(nil), project.DetachedRepositories...)
	return result, err
}

func (a *Application) actualProjectRepositories(ctx context.Context, principal iam.Principal, workspaceID, projectID string) (conversationworkspace.RepositoryList, error) {
	lister, ok := a.workspace.(interface {
		ListProjectRepositories(context.Context, iam.Principal, string, string) (conversationworkspace.RepositoryList, error)
	})
	if !ok {
		return conversationworkspace.RepositoryList{}, ErrCapabilityUnavailable
	}
	return lister.ListProjectRepositories(ctx, principal, workspaceID, projectID)
}

// CloneProjectRepository 在后台执行前重新校验项目权限与归档状态，然后写入项目共享目录。
func (a *Application) cloneProjectRepository(ctx context.Context, principal iam.Principal, request conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error) {
	if a == nil || a.workspace == nil || request.ConversationID != "" {
		return conversationworkspace.RepositoryCloneResult{}, ErrInvalid
	}
	if err := a.authorizeRepositoryProject(ctx, principal, request.WorkspaceID, request.ProjectID, true); err != nil {
		return conversationworkspace.RepositoryCloneResult{}, err
	}
	return a.cloneAuthorizedRepository(ctx, principal, request)
}

func (a *Application) CloneProjectRepository(ctx context.Context, p iam.Principal, q conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error) {
	if a == nil {
		return conversationworkspace.RepositoryCloneResult{}, ErrInvalid
	}
	if err := a.authorizeRepositoryProject(ctx, p, q.WorkspaceID, q.ProjectID, true); err != nil {
		return conversationworkspace.RepositoryCloneResult{}, err
	}
	budget, err := a.resolveCloneBudget(ctx, p, q.BudgetTotal)
	if err != nil {
		return conversationworkspace.RepositoryCloneResult{}, err
	}
	q.BudgetTotal = budget.Total.String()
	bounded, cancel := context.WithTimeout(ctx, budget.JobTimeout())
	defer cancel()
	return a.cloneProjectRepository(bounded, p, q)
}

func validProjectCloneRequest(q RepositoryCloneStartRequest) bool {
	return q.ConversationID == "" && q.RequestID != "" && len(q.RequestID) <= 128 && !strings.ContainsAny(q.RequestID, "\x00\r\n")
}
