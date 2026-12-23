package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// CloneProfileReader 读取已认证用户的个人资料，不接受来自请求体的用户标识。
type CloneProfileReader interface {
	GetAccountProfile(context.Context, identity.Principal) (identity.AccountProfile, error)
}

func (a *Application) SetCloneProfileReader(reader CloneProfileReader) error {
	if a == nil || reader == nil {
		return ErrInvalid
	}
	a.cloneProfiles = reader
	return nil
}

// resolveCloneBudget 保留队列已冻结的预算；新任务的 0 设置继承安装点配置。
// 例如冻结 30m 始终返回 30m；资料读取失败则返回错误，不伪装成默认值。
func (a *Application) resolveCloneBudget(ctx context.Context, principal identity.Principal, frozen string) (clonebudget.Budget, error) {
	if frozen != "" {
		return clonebudget.ParseBudget(frozen)
	}
	if a.cloneProfiles != nil {
		profile, err := a.cloneProfiles.GetAccountProfile(ctx, principal)
		if err != nil {
			return clonebudget.Budget{}, err
		}
		if profile.GitCloneTimeoutMinutes < 0 || profile.GitCloneTimeoutMinutes > 1440 {
			return clonebudget.Budget{}, ErrInvalid
		}
		if profile.GitCloneTimeoutMinutes > 0 {
			return clonebudget.Budget{Total: time.Duration(profile.GitCloneTimeoutMinutes) * time.Minute}, nil
		}
	}
	return clonebudget.LoadBudget()
}

// ConversationCloneBudget 授权后为同步 HTTP 请求确定外层和 Runner 共用的预算。
func (a *Application) ConversationCloneBudget(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (clonebudget.Budget, error) {
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return clonebudget.Budget{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession || detail.Conversation.ProjectID != "" || detail.Conversation.ThreadID != "" {
		return clonebudget.Budget{}, ErrCapabilityUnavailable
	}
	return a.resolveCloneBudget(ctx, principal, "")
}

func (a *Application) ListConversationFiles(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, scope conversationworkspace.Scope) (conversationworkspace.FileList, error) {
	if a == nil || a.workspace == nil {
		return conversationworkspace.FileList{}, conversationworkspace.ErrUnavailable
	}
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return conversationworkspace.FileList{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return conversationworkspace.FileList{}, ErrCapabilityUnavailable
	}
	if detail.Conversation.ThreadID == "" {
		if _, err := a.workspace.Prepare(ctx, principal, workspaceID, conversationID); err != nil {
			return conversationworkspace.FileList{}, err
		}
	}
	return a.workspace.ListFiles(ctx, principal, workspaceID, conversationID, scope)
}

func (a *Application) ReadConversationFile(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, scope conversationworkspace.Scope, filePath string, offset int64, limit int) (conversationworkspace.FileChunk, error) {
	if a == nil || a.workspace == nil {
		return conversationworkspace.FileChunk{}, conversationworkspace.ErrUnavailable
	}
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return conversationworkspace.FileChunk{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return conversationworkspace.FileChunk{}, ErrCapabilityUnavailable
	}
	if detail.Conversation.ThreadID == "" {
		if _, err := a.workspace.Prepare(ctx, principal, workspaceID, conversationID); err != nil {
			return conversationworkspace.FileChunk{}, err
		}
	}
	return a.workspace.ReadFile(ctx, principal, workspaceID, conversationID, scope, filePath, offset, limit)
}

func (a *Application) ListConversationRepositories(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (conversationworkspace.RepositoryList, error) {
	reviewer, err := a.conversationRepositoryReviewer(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return conversationworkspace.RepositoryList{}, err
	}
	return reviewer.ListRepositories(ctx, principal, workspaceID, conversationID)
}

func (a *Application) ConversationRepositoryChanges(ctx context.Context, principal identity.Principal, workspaceID, conversationID, repository string) (conversationworkspace.RepositoryChanges, error) {
	reviewer, err := a.conversationRepositoryReviewer(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return conversationworkspace.RepositoryChanges{}, err
	}
	return reviewer.RepositoryChanges(ctx, principal, workspaceID, conversationID, repository)
}

func (a *Application) ConversationRepositoryDiff(ctx context.Context, principal identity.Principal, workspaceID, conversationID, repository, filePath string) (conversationworkspace.RepositoryDiff, error) {
	reviewer, err := a.conversationRepositoryReviewer(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return conversationworkspace.RepositoryDiff{}, err
	}
	return reviewer.RepositoryDiff(ctx, principal, workspaceID, conversationID, repository, filePath)
}

func (a *Application) conversationRepositoryReviewer(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (conversationRepositoryReviewer, error) {
	if a == nil || a.workspace == nil {
		return nil, conversationworkspace.ErrUnavailable
	}
	reviewer, ok := a.workspace.(conversationRepositoryReviewer)
	if !ok {
		return nil, conversationworkspace.ErrUnavailable
	}
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return nil, ErrCapabilityUnavailable
	}
	if detail.Conversation.ThreadID == "" {
		if _, err := a.workspace.Prepare(ctx, principal, workspaceID, conversationID); err != nil {
			return nil, err
		}
	}
	return reviewer, nil
}

func (a *Application) CloneConversationRepository(ctx context.Context, principal identity.Principal, request conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error) {
	if a == nil || a.workspace == nil {
		return conversationworkspace.RepositoryCloneResult{}, conversationworkspace.ErrUnavailable
	}
	detail, err := a.GetConversation(ctx, principal, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return conversationworkspace.RepositoryCloneResult{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession || detail.Conversation.ProjectID != "" || detail.Conversation.ThreadID != "" {
		return conversationworkspace.RepositoryCloneResult{}, ErrCapabilityUnavailable
	}
	budget, err := a.resolveCloneBudget(ctx, principal, request.BudgetTotal)
	if err != nil {
		return conversationworkspace.RepositoryCloneResult{}, err
	}
	request.BudgetTotal = budget.Total.String()
	if _, err = a.workspace.Prepare(ctx, principal, request.WorkspaceID, request.ConversationID); err != nil {
		return conversationworkspace.RepositoryCloneResult{}, err
	}
	return a.cloneAuthorizedRepository(ctx, principal, request)
}

func (a *Application) cloneAuthorizedRepository(ctx context.Context, principal identity.Principal, request conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error) {
	credential := conversationworkspace.RepositoryCloneCredential{}
	var err error
	if strings.HasPrefix(request.URL, "http://") || strings.HasPrefix(request.URL, "https://") {
		if a.repositoryCredentials == nil {
			if request.ConnectorID != "" {
				return conversationworkspace.RepositoryCloneResult{}, conversationworkspace.ErrCloneAuthentication
			}
		} else {
			credential, err = a.repositoryCredentials.ResolveRepositoryCloneCredential(ctx, principal.SubjectID, request.URL, request.ConnectorID)
			if err != nil {
				return conversationworkspace.RepositoryCloneResult{}, err
			}
		}
	} else if request.ConnectorID != "" {
		return conversationworkspace.RepositoryCloneResult{}, conversationworkspace.ErrInvalid
	}
	return a.workspace.CloneRepository(ctx, principal, request, credential)
}

func assistantFeatureFromAcceptance(acceptance Acceptance) AssistantFeature {
	for _, event := range acceptance.Events {
		if event.Type != EventTurnAccepted {
			continue
		}
		var payload struct {
			AssistantFeature AssistantFeature `json:"assistantFeature"`
		}
		if json.Unmarshal(event.Data, &payload) == nil {
			return payload.AssistantFeature
		}
	}
	return ""
}

func validAgentRuntime(runtimeID string) bool { _, ok := agentruntime.Lookup(runtimeID); return ok }

func matchesPreparedConversationReplay(existing Conversation, subjectID string, request PrepareConversationRequest) bool {
	if existing.Type != ConversationTypeAgentSession || existing.UserID != subjectID {
		return false
	}
	if request.RuntimeID != "" && existing.RuntimeID != request.RuntimeID {
		return false
	}
	return existing.ProjectID == request.ProjectID &&
		sameRepositoryBindings(existing.Repositories, request.Repositories) &&
		sameLocalDirectoryBindings(existing.LocalDirectories, request.LocalDirectories)
}

func runtimeSupportsWorkMode(runtimeID string, mode WorkMode) bool {
	descriptor, ok := agentruntime.LookupChatRuntime(runtimeID)
	if !ok {
		return false
	}
	for _, supported := range descriptor.WorkModes {
		if supported.ID == string(mode) {
			return true
		}
	}
	return false
}

func allowsPreparedRuntimeSwitch(conversation Conversation, projectRole string, zeroTurns bool) bool {
	if !zeroTurns || conversation.Type != ConversationTypeAgentSession {
		return false
	}
	if conversation.ThreadID != "" || conversation.ParentConversationID != "" || projectRole == "main" {
		return false
	}
	return conversation.ProjectID == "" || conversation.ProjectRole == "discussion"
}

func bindExistingConversationRuntime(request *SubmitTurnRequest, conversation, boundConversation *Conversation, zeroTurns bool) error {
	if conversation.RuntimeID == "" {
		return nil
	}
	if request.RuntimeID == "" || request.RuntimeID == conversation.RuntimeID {
		request.RuntimeID = conversation.RuntimeID
		return nil
	}
	if !allowsPreparedRuntimeSwitch(*conversation, request.ProjectRole, zeroTurns) {
		return ErrConflict
	}
	conversation.RuntimeID = request.RuntimeID
	boundConversation.RuntimeID = request.RuntimeID
	return nil
}

func runtimeForModelProtocol(protocol modelconfig.ModelProtocol) (string, bool) {
	descriptor, ok := agentruntime.Default(runnerv1.ModelProtocol(protocol))
	return descriptor.RuntimeID, ok
}

func sameRequestedModel(lock ModelLock, requested *ModelRef) bool {
	return requested == nil || strings.TrimSpace(requested.GatewayID) == lock.GatewayID && strings.TrimSpace(requested.Model) == lock.LogicalModel
}

func canManageActionModeWorkspace(principal identity.Principal, workspaceID string) bool {
	if principal.HasRole(identity.RoleSystemAdmin) {
		return true
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == identity.WorkspaceAdmin {
			return true
		}
	}
	return false
}

func sameRequestedDesignSession(left, right *DesignSession) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return (right.ID == "" || left.ID == right.ID) && left.AssetKind == right.AssetKind && left.AssetName == right.AssetName && left.BaseRevision == right.BaseRevision
}

func resolveSandboxSubscriptionRuntime(requested, bound, gatewayID string) string {
	if gatewayID == agentbotv1.QwenSubscriptionGatewayID {
		return sandboxSubscriptionRuntime
	}
	if requested != "" {
		return requested
	}
	if bound != "" {
		return bound
	}
	return "pi"
}

func validConversationProjectRole(role, project string) bool {
	return role == "" || (role == "main" || role == "discussion") && project != ""
}
