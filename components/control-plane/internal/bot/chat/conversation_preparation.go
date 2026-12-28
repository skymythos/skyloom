package workspaceagent

import (
	"context"
	"errors"
	"net/url"
	"path"
	"slices"
	"strings"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ErrConversationNotReady 表示必需仓库仍在准备或准备失败，提交不得创建 Turn。
var ErrConversationNotReady = errors.New("conversation required resources are not ready")

type ConversationPreparation struct {
	State     string                            `json:"state"`
	Resources []ConversationPreparationResource `json:"resources"`
}

type ConversationPreparationResource struct {
	ID        string                                         `json:"id"`
	Kind      string                                         `json:"kind"`
	Name      string                                         `json:"name"`
	State     string                                         `json:"state"`
	Path      string                                         `json:"path,omitempty"`
	ErrorCode string                                         `json:"errorCode,omitempty"`
	Job       *RepositoryCloneJob                            `json:"job,omitempty"`
	Progress  *conversationworkspace.RepositoryCloneProgress `json:"progress,omitempty"`
}

// GetConversationPreparation 只读取调用者拥有的 Agent Session；读取故障返回错误，不伪装为空列表。
func (a *Application) GetConversationPreparation(ctx context.Context, principal iam.Principal, ws, conv string) (ConversationPreparation, error) {
	ctx, closeScope := conversationworkspace.WithRequestScope(ctx)
	defer closeScope()
	conversation, err := a.preparationConversation(ctx, principal, ws, conv)
	if err != nil {
		if errors.Is(err, ErrNotFound) || isTransientWakeHandoffError(err) {
			return a.wakeHandoffPreparation(ctx, principal, ws, conv, err)
		}
		return ConversationPreparation{}, err
	}
	if err = a.checkPreparationWorkspace(ctx, principal, conversation); err != nil {
		if isTransientWakeHandoffError(err) {
			return a.wakeHandoffPreparation(ctx, principal, ws, conv, err)
		}
		return ConversationPreparation{}, err
	}
	repositories, err := a.conversationRepositoryPreparation(ctx, principal, conversation)
	if err != nil {
		if isTransientWakeHandoffError(err) {
			return a.wakeHandoffPreparation(ctx, principal, ws, conv, err)
		}
		return ConversationPreparation{}, err
	}
	environment := ConversationPreparationResource{ID: "environment", Kind: "environment", Name: "environment", State: "ready"}
	directory := ConversationPreparationResource{ID: "workspace", Kind: "workspace", Name: "workspace", State: "ready"}
	return aggregateConversationPreparation(append([]ConversationPreparationResource{environment, directory}, repositories...)), nil
}

// wakeHandoffPreparation 在个人沙箱刚就绪但 SandboxWakeWorker 尚未完成转交的短暂窗口内返回 preparing，避免前端误判 404/不可用。
func (a *Application) wakeHandoffPreparation(ctx context.Context, principal iam.Principal, ws, conv string, cause error) (ConversationPreparation, error) {
	if a == nil || a.wakeStore == nil {
		return ConversationPreparation{}, cause
	}
	intakes, err := a.wakeStore.ListConversationIntakes(ctx, principal.SubjectID, ws, conv)
	if err != nil {
		return ConversationPreparation{}, cause
	}
	active, ok := firstActiveWakeIntake(intakes)
	if !ok {
		return ConversationPreparation{}, cause
	}
	envReady, allow, err := a.wakePreparationSandboxState(ctx, principal)
	if err != nil {
		return ConversationPreparation{}, err
	}
	if !allow {
		return ConversationPreparation{}, cause
	}
	wakeConv := a.enrichColdWakeConversation(ctx, principal.SubjectID, ws, active.Acceptance.Conversation)
	if err := a.validateWakePreparationTarget(ctx, principal, ws, conv, wakeConv); err != nil {
		return ConversationPreparation{}, err
	}
	return wakePreparingStatus(envReady), nil
}

func (a *Application) wakePreparationSandboxState(ctx context.Context, principal iam.Principal) (envReady, allow bool, err error) {
	if a.sandboxCoordinator == nil {
		return true, true, nil
	}
	snapshot, stateErr := a.sandboxCoordinator.PersonalSandboxState(ctx, principal)
	if errors.Is(stateErr, ErrSandboxRecoveryRequired) || snapshot.RecoveryRequired {
		return false, false, ErrSandboxRecoveryRequired
	}
	if stateErr == nil && snapshot.Exists && snapshot.Stopped {
		return false, false, nil
	}
	return stateErr == nil && snapshot.Ready && snapshot.Healthy, true, nil
}

func (a *Application) validateWakePreparationTarget(ctx context.Context, principal iam.Principal, ws, conv string, wakeConv Conversation) error {
	if wakeConv.Type != "" && wakeConv.Type != ConversationTypeAgentSession {
		return ErrCapabilityUnavailable
	}
	if a.ValidateRuntimeTarget != nil {
		return a.ValidateRuntimeTarget(ctx, principal, ws, conv, wakeConv.ProjectID)
	}
	return nil
}

func wakePreparingStatus(envReady bool) ConversationPreparation {
	envState, wsState := "running", "pending"
	if envReady {
		envState, wsState = "ready", "running"
	}
	return ConversationPreparation{
		State: "preparing",
		Resources: []ConversationPreparationResource{
			{ID: "environment", Kind: "environment", Name: "environment", State: envState},
			{ID: "workspace", Kind: "workspace", Name: "workspace", State: wsState},
		},
	}
}

func firstActiveWakeIntake(intakes []wakeIntakeRecord) (wakeIntakeRecord, bool) {
	for _, item := range intakes {
		if item.Status == wakeIntakePending || item.Status == wakeIntakeHandingOff {
			return item, true
		}
	}
	return wakeIntakeRecord{}, false
}

func (a *Application) preparationConversation(ctx context.Context, principal iam.Principal, ws, conv string) (Conversation, error) {
	if a == nil || a.turns == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(ws) {
		return Conversation{}, ErrForbidden
	}
	if strings.TrimSpace(ws) == "" || strings.TrimSpace(conv) == "" {
		return Conversation{}, ErrInvalid
	}
	binding, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, conv)
	if err != nil {
		return Conversation{}, err
	}
	if binding.WorkspaceID != ws {
		return Conversation{}, ErrNotFound
	}
	if binding.Type != ConversationTypeAgentSession {
		return Conversation{}, ErrCapabilityUnavailable
	}
	return binding, nil
}

func (a *Application) checkPreparationWorkspace(ctx context.Context, principal iam.Principal, conversation Conversation) error {
	if a.isPGAuthorityActive() && conversation.ProjectID == "" {
		return nil
	}
	if a.workspace == nil {
		return ErrCapabilityUnavailable
	}
	if a.ValidateRuntimeTarget != nil {
		if err := a.ValidateRuntimeTarget(ctx, principal, conversation.WorkspaceID, conversation.ID, conversation.ProjectID); err != nil {
			return err
		}
	}
	workspace, err := a.prepareProjectWorkspace(ctx, principal, conversation.WorkspaceID, conversation.ID, conversation.ProjectID)
	if err != nil {
		return err
	}
	if workspace.Path == "" || workspace.EnvironmentGeneration == 0 {
		return conversationworkspace.ErrUnavailable
	}
	if conversation.EnvironmentGeneration != 0 && workspace.EnvironmentGeneration != conversation.EnvironmentGeneration {
		return ErrExecutionEnvironment
	}
	return nil
}

func aggregateConversationPreparation(resources []ConversationPreparationResource) ConversationPreparation {
	result := ConversationPreparation{State: "ready", Resources: resources}
	for _, resource := range resources {
		if resource.State == "failed" {
			result.State = "failed"
			return result
		}
		if resource.State != "ready" {
			result.State = "preparing"
		}
	}
	return result
}

func (a *Application) conversationRepositoryPreparation(ctx context.Context, principal iam.Principal, conversation Conversation) ([]ConversationPreparationResource, error) {
	if conversation.ThreadID != "" {
		return a.threadRepositoryPreparation(ctx, principal, conversation)
	}
	if conversation.ProjectID != "" {
		return a.projectRepositoryPreparation(ctx, principal, conversation)
	}
	if len(conversation.Repositories) == 0 {
		return []ConversationPreparationResource{}, nil
	}
	reviewer, ok := a.workspace.(interface {
		ListRepositories(context.Context, iam.Principal, string, string) (conversationworkspace.RepositoryList, error)
	})
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	actual, err := reviewer.ListRepositories(ctx, principal, conversation.WorkspaceID, conversation.ID)
	if err != nil {
		return nil, err
	}
	if a.repositoryCloneJobs == nil {
		return nil, ErrCapabilityUnavailable
	}
	jobs, err := a.repositoryCloneJobs.ListRepositoryClones(ctx, principal.SubjectID, conversation.WorkspaceID, conversation.ID)
	if err != nil {
		return nil, err
	}
	return repositoryPreparationResources(conversation.Repositories, actual, jobs)
}

func (a *Application) projectRepositoryPreparation(ctx context.Context, principal iam.Principal, conversation Conversation) ([]ConversationPreparationResource, error) {
	ws, projectID := conversation.WorkspaceID, conversation.ProjectID
	project, err := a.repositoryProject(ctx, principal, ws, projectID, false)
	if err != nil {
		return nil, err
	}
	if project.UserID != principal.SubjectID {
		return nil, ErrForbidden
	}
	bindings := requiredProjectBindings(project)
	if len(bindings) == 0 {
		return []ConversationPreparationResource{}, nil
	}
	actual, err := a.actualProjectRepositories(ctx, principal, ws, projectID)
	if err != nil {
		return nil, err
	}
	if a.repositoryCloneJobs == nil {
		return nil, ErrCapabilityUnavailable
	}
	jobs, err := a.repositoryCloneJobs.ListProjectRepositoryClones(ctx, principal.SubjectID, ws, projectID, "")
	if err != nil {
		return nil, err
	}
	return repositoryPreparationResources(bindings, actual, jobs)
}

func requiredProjectBindings(project api.Project) []api.RepositoryBinding {
	var bindings []api.RepositoryBinding
	for _, binding := range project.Repositories {
		if slices.Contains(project.DetachedRepositories, binding.Directory) {
			continue
		}
		bindings = append(bindings, binding)
	}
	return bindings
}

// Thread 的仓库集合与项目 Context 在创建时冻结，后续项目 detach/clone 状态不能改变它。
func (a *Application) threadRepositoryPreparation(ctx context.Context, principal iam.Principal, conversation Conversation) ([]ConversationPreparationResource, error) {
	if conversation.ThreadID != conversation.ID || conversation.ProjectID == "" {
		return nil, ErrConflict
	}
	thread, err := a.loadProjectThread(ctx, principal, conversation.WorkspaceID, conversation.ProjectID, conversation.ThreadID)
	if err != nil {
		return nil, err
	}
	if thread.ParentConversationID != conversation.ParentConversationID {
		return nil, ErrConflict
	}
	if len(thread.Repositories) == 0 {
		return []ConversationPreparationResource{}, nil
	}
	reviewer, ok := a.workspace.(interface {
		ListRepositories(context.Context, iam.Principal, string, string) (conversationworkspace.RepositoryList, error)
	})
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	actual, err := reviewer.ListRepositories(ctx, principal, conversation.WorkspaceID, conversation.ID)
	if err != nil {
		return nil, err
	}
	return threadPreparationResources(thread, actual)
}

func threadPreparationResources(thread api.Thread, actual conversationworkspace.RepositoryList) ([]ConversationPreparationResource, error) {
	resources := make([]ConversationPreparationResource, 0, len(thread.Repositories))
	for _, frozen := range thread.Repositories {
		resource, err := threadPreparationResource(frozen, thread.Context.Project.Repositories, actual)
		if err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}
	return resources, nil
}

func threadPreparationResource(frozen api.ThreadRepository, bindings []api.RepositoryBinding, actual conversationworkspace.RepositoryList) (ConversationPreparationResource, error) {
	if !validProjectRepositoryPath(frozen.Path) || frozen.Name != path.Base(frozen.Path) || !validProjectRepositoryPath(frozen.Name) {
		return ConversationPreparationResource{}, ErrInvalid
	}
	checkout := frozen.Name
	if frozen.Path != frozen.Name && strings.HasSuffix(strings.ReplaceAll(frozen.WorktreePath, `\`, "/"), "/repositories/"+frozen.Path) {
		checkout = frozen.Path
	}
	resource := ConversationPreparationResource{
		ID: path.Join("repositories", frozen.Path), Kind: "repository", Name: frozenThreadRepositoryName(frozen, bindings),
		Path: path.Join("repositories", checkout),
	}
	resource.State, resource.ErrorCode = threadCheckoutState(checkout, resource.Path, actual.Repositories)
	if actual.Truncated && resource.ErrorCode == "thread_worktree_missing" {
		return ConversationPreparationResource{}, ErrAgentServerUnavailable
	}
	return resource, nil
}

func frozenThreadRepositoryName(frozen api.ThreadRepository, bindings []api.RepositoryBinding) string {
	for _, binding := range bindings {
		if binding.Directory == frozen.Path {
			return safePreparationRepositoryURL(binding.RepositoryURL)
		}
	}
	return frozen.Name
}

func threadCheckoutState(name, path string, repositories []conversationworkspace.Repository) (string, string) {
	for _, checkout := range repositories {
		if checkout.Path != name && checkout.Path != path {
			continue
		}
		if strings.TrimSpace(checkout.Head) != "" {
			return "ready", ""
		}
		return "failed", "thread_head_unavailable"
	}
	return "failed", "thread_worktree_missing"
}

func repositoryPreparationResources(bindings []api.RepositoryBinding, actual conversationworkspace.RepositoryList, jobs []repositoryCloneRecord) ([]ConversationPreparationResource, error) {
	latest := latestCloneAttempts(jobs)
	resources := make([]ConversationPreparationResource, 0, len(bindings))
	for _, binding := range bindings {
		resource, err := repositoryPreparationResource(binding, actual, latest)
		if err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}
	return resources, nil
}

func latestCloneAttempts(jobs []repositoryCloneRecord) map[string]repositoryCloneRecord {
	latest := make(map[string]repositoryCloneRecord, len(jobs))
	for _, job := range jobs {
		old, found := latest[job.Path]
		if !found || newerCloneAttempt(job, old) {
			latest[job.Path] = job
		}
	}
	return latest
}

func repositoryPreparationResource(binding api.RepositoryBinding, actual conversationworkspace.RepositoryList, jobs map[string]repositoryCloneRecord) (ConversationPreparationResource, error) {
	if !validProjectRepositoryPath(binding.Directory) {
		return ConversationPreparationResource{}, ErrInvalid
	}
	fullPath := path.Join("repositories", binding.Directory)
	resource := ConversationPreparationResource{ID: fullPath, Kind: "repository", Name: safePreparationRepositoryURL(binding.RepositoryURL), Path: fullPath, State: "failed", ErrorCode: "repository_missing"}
	checkout := checkoutForBinding(actual, binding.Directory)
	if job, ok := jobs[fullPath]; ok {
		if job.URL != binding.RepositoryURL {
			resource.ErrorCode = "repository_binding_mismatch"
		} else {
			applyCloneAttempt(&resource, job, checkout, actual.CloneProgress)
		}
	} else if checkout {
		resource.State, resource.ErrorCode = "ready", ""
	}
	if actual.Truncated && !checkout && resource.ErrorCode == "repository_missing" {
		return ConversationPreparationResource{}, ErrAgentServerUnavailable
	}
	return resource, nil
}

func newerCloneAttempt(candidate, current repositoryCloneRecord) bool {
	if candidate.CreatedAt.Equal(current.CreatedAt) {
		return candidate.UpdatedAt.After(current.UpdatedAt) || candidate.UpdatedAt.Equal(current.UpdatedAt) && candidate.ID > current.ID
	}
	return candidate.CreatedAt.After(current.CreatedAt)
}

func checkoutForBinding(actual conversationworkspace.RepositoryList, directory string) bool {
	for _, repo := range actual.Repositories {
		if (repo.Path == directory || repo.Path == path.Join("repositories", directory)) && strings.TrimSpace(repo.Head) != "" {
			return true
		}
	}
	return false
}

func applyCloneAttempt(resource *ConversationPreparationResource, record repositoryCloneRecord, checkout bool, progress []conversationworkspace.RepositoryCloneProgress) {
	job := repositoryCloneJob(record)
	resource.Job = &job
	switch job.State {
	case RepositoryCloneQueued:
		resource.State, resource.ErrorCode = "pending", ""
	case RepositoryCloneRunning:
		resource.State, resource.ErrorCode = "running", ""
	case RepositoryCloneSucceeded:
		if checkout {
			resource.State, resource.ErrorCode = "ready", ""
		}
	case RepositoryCloneFailed, RepositoryCloneInterrupted:
		resource.ErrorCode = job.ErrorCode
		if resource.ErrorCode == "" {
			resource.ErrorCode = "repository_clone_failed"
		}
	default:
		resource.ErrorCode = "repository_clone_unknown"
	}
	if job.State == RepositoryCloneQueued || job.State == RepositoryCloneRunning {
		resource.Progress = cloneAttemptProgress(job, progress)
	}
}

func cloneAttemptProgress(job RepositoryCloneJob, progress []conversationworkspace.RepositoryCloneProgress) *conversationworkspace.RepositoryCloneProgress {
	for i := range progress {
		if progress[i].ID == job.ID && progress[i].Path == job.Path {
			return &progress[i]
		}
	}
	return nil
}

func safePreparationRepositoryURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "repository"
	}
	parsed.User, parsed.RawQuery, parsed.Fragment = nil, "", ""
	return parsed.String()
}

// 同一权威状态检查必需仓库；旧无绑定会话无需依赖 clone 队列。
func (a *Application) requireConversationRepositoriesReady(ctx context.Context, principal iam.Principal, request SubmitTurnRequest, bound ...Conversation) error {
	if request.ConversationType != ConversationTypeAgentSession {
		return nil
	}
	resources, err := a.requiredRepositoryPreparationResources(ctx, principal, request, bound...)
	if err != nil {
		return err
	}
	for _, resource := range resources {
		if resource.State != "ready" {
			return ErrConversationNotReady
		}
	}
	return nil
}

func (a *Application) requiredRepositoryPreparationResources(ctx context.Context, principal iam.Principal, request SubmitTurnRequest, bound ...Conversation) ([]ConversationPreparationResource, error) {
	if request.ConversationID == "" {
		if request.ProjectID == "" {
			return nil, nil
		}
		return a.projectRepositoryPreparation(ctx, principal, Conversation{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID})
	}
	if len(bound) > 0 && bound[0].ID == request.ConversationID {
		return a.conversationRepositoryPreparation(ctx, principal, bound[0])
	}
	binding, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, request.ConversationID)
	if err != nil {
		return nil, err
	}
	if binding.WorkspaceID != request.WorkspaceID {
		return nil, ErrNotFound
	}
	return a.conversationRepositoryPreparation(ctx, principal, binding)
}
