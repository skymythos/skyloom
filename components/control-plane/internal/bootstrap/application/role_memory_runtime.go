package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

// roleMemoryRuntime 是 Control Plane 内唯一的角色记忆权威：<FUSION_MEMORY_ROOT>/roles，
// 与个人记忆、项目记忆同一 PVC、同一进程、同一单写根。开发机与 Runner 只收有界冻结上下文。
type roleMemoryRuntime struct {
	contributions *rolememory.Contributions
	store         *rolememory.Store
	scopes        collaboration.ConversationScopeResolver
	// output 用当前 owner/角色/项目/Release/受众权威授权结果读取，不依赖已清理的冻结回执。
	output collaboration.RoleOutputAuthorizer
}

type roleMemoryDependencies struct {
	sessions interface {
		GetSession(context.Context, string) (collaboration.Session, error)
	}
	principals interface {
		ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
	}
	users interface {
		FindUserByID(context.Context, string) (identity.User, error)
	}
	workspaces interface {
		CanUseWorkspaceOrganization(context.Context, string) error
	}
	marketplace collaboration.Marketplace
	chat        *workspaceagent.Application
	groups      sharedGroupReader
}

// newRoleMemoryRuntime 在缺任一真实权威时拒绝构造：没有默认放行，也没有回退到旧记忆。
func newRoleMemoryRuntime(memory *projectMemoryRuntime, deps roleMemoryDependencies) (roleMemoryRuntime, error) {
	if memory == nil || !deps.valid() {
		return roleMemoryRuntime{}, errors.New("role memory requires project memory runtime and real authorities")
	}
	scopes := roleConversationScopes{chat: learningConversationHistory{deps.chat}, groups: deps.groups}
	groups := groupRoleMemoryAccess{groups: deps.groups}
	authority, err := collaboration.NewRoleMemoryAuthority(collaboration.RoleMemoryAuthorityConfig{
		Sessions: deps.sessions, Principals: deps.principals, Users: deps.users, Workspaces: deps.workspaces, Marketplace: deps.marketplace,
		Conversations: scopes, Projects: roleProjectAccess{chat: deps.chat}, Groups: groups,
	})
	if err != nil {
		return roleMemoryRuntime{}, fmt.Errorf("create role memory authority: %w", err)
	}
	store, err := rolememory.Open(rolememory.Config{Backend: memory.backend, Records: memory.records, Authorizer: authority, Groups: groups, Invocations: authority, InvocationAuthorizer: authority})
	if err != nil {
		return roleMemoryRuntime{}, fmt.Errorf("open role memory: %w", err)
	}
	if !store.InvocationAuthorizationConfigured() {
		return roleMemoryRuntime{}, errors.New("role memory invocation authorization is mandatory")
	}
	return roleMemoryRuntime{store: store, scopes: scopes, output: authority}, nil
}

// roleConversationScopes 从 conversation 权威解析 owner/workspace/project/受众。
// 受众只在满足“本人 agent_session、无渠道/协作 Bot 绑定”时证明为 owner 私有；
// 其余（含未来群/渠道）保留为空，由 collaboration 失败关闭，不会被推断成个人记忆。
type roleConversationScopes struct {
	chat   learningConversationReader
	groups sharedGroupReader
}

func (r roleConversationScopes) ResolveConversationScope(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (collaboration.ConversationScope, error) {
	detail, err := r.chat.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return collaboration.ConversationScope{}, mapChatError(err)
	}
	conversation := detail.Conversation
	if conversation.ID != conversationID || conversation.WorkspaceID != workspaceID {
		return collaboration.ConversationScope{}, collaboration.ErrForbidden
	}
	scope := collaboration.ConversationScope{OwnerUserID: conversation.UserID, WorkspaceID: conversation.WorkspaceID, ConversationID: conversation.ID, ProjectID: conversation.ProjectID}
	groupID, shared, groupErr := currentConversationGroup(ctx, principal, r.groups, detail)
	if shared {
		if groupErr != nil {
			return collaboration.ConversationScope{}, mapGroupRoleError(groupErr)
		}
		scope.Audience, scope.AudienceID = collaboration.ConversationAudienceShared, groupID
		return scope, nil
	}
	if conversation.Type == workspaceagent.ConversationTypeAgentSession && conversation.UserID == principal.SubjectID {
		scope.Audience = collaboration.ConversationAudienceOwnerPrivate
	}
	return scope, nil
}

// roleProjectAccess 通过 owner 自己的项目权威确认项目仍存在且未归档。
type roleProjectAccess struct{ chat *workspaceagent.Application }

func (r roleProjectAccess) AuthorizeProject(ctx context.Context, principal identity.Principal, workspaceID, projectID string) error {
	raw, err := r.chat.ProjectOperation(ctx, principal, api.Request{Operation: "project.get", WorkspaceID: workspaceID, ProjectID: projectID})
	if err != nil {
		return mapChatError(err)
	}
	return verifyProjectFact(raw, principal.SubjectID, workspaceID, projectID)
}

// verifyProjectFact 严格解码 Runner 的 project.get 合同。没有权威事实（{}、null、空 ID、
// 未知字段之外的错误 owner/workspace/project）都不是授权证明。
func verifyProjectFact(raw json.RawMessage, ownerID, workspaceID, projectID string) error {
	var project api.Project
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&project) != nil || project.ID == "" || project.ID != projectID || project.UserID == "" || project.UserID != ownerID || project.WorkspaceID != workspaceID || project.Archived {
		return collaboration.ErrForbidden
	}
	return nil
}

func mapChatError(err error) error {
	switch {
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrWorkspaceMismatch), errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		return collaboration.ErrForbidden
	case errors.Is(err, workspaceagent.ErrNotFound):
		return collaboration.ErrNotFound
	default:
		return err
	}
}

func managedMemoryContext(memory *collaboration.FrozenMemory) *managedrole.MemoryContext {
	if memory == nil {
		return nil
	}
	return &managedrole.MemoryContext{
		Version: managedrole.MemoryContextVersion, Policy: memory.Policy,
		OwnerID: memory.Frame.OwnerID, AgentID: memory.Frame.AgentID, ReleaseID: memory.Frame.Release.ReleaseID, ReleaseDigest: memory.Frame.Release.ReleaseDigest,
		WorkspaceID: memory.Frame.WorkspaceID, ProjectID: memory.Frame.ProjectID,
		AudienceKind: string(memory.Frame.Audience.Kind), AudienceID: memory.Frame.Audience.ID,
		BindingDigest: memory.BindingDigest, SnapshotDigest: memory.SnapshotDigest, TextDigest: memory.TextDigest, Text: memory.Text,
	}
}

// 用户已有的工作流学习暂停同样覆盖角色贡献，不在角色后台绕过。
type roleContributionLearning struct {
	memory interface {
		Overview(context.Context, identity.Principal) (personalmemory.Overview, error)
	}
}

func (r roleContributionLearning) WorkflowLearningPaused(ctx context.Context, p identity.Principal) (bool, error) {
	overview, err := r.memory.Overview(ctx, p)
	if err != nil {
		return false, err
	}
	return overview.Settings.WorkflowLearningPaused, nil
}

// ResolveMemorySelection 只将当前权威会话映射到原 owner/project/audience。
// 偏好始终属于本人；群业务范围必须另外通过 Store 的当前共享授权。
func (r roleConversationScopes) ResolveMemorySelection(ctx context.Context, p identity.Principal, q rolememory.Selection) (rolememory.Scope, error) {
	scope := rolememory.Scope{AgentID: q.AgentID, Kind: q.Kind, Audience: rolememory.Audience{Kind: rolememory.AudienceUser, ID: p.SubjectID}}
	if q.Kind == rolememory.KindPreference {
		if q.WorkspaceID != "" || q.ConversationID != "" {
			return scope, rolememory.ErrInvalid
		}
		return scope, nil
	}
	if q.Kind != rolememory.KindBusiness || q.WorkspaceID == "" {
		return scope, rolememory.ErrInvalid
	}
	if q.ConversationID == "" {
		scope.WorkspaceID = q.WorkspaceID
		// workspace 私有条目由 Store 再核对当前 IAM/角色；没有会话就不能选择项目或群。
		return scope, nil
	}
	current, err := r.ResolveConversationScope(ctx, p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		if errors.Is(err, collaboration.ErrForbidden) || errors.Is(err, collaboration.ErrNotFound) {
			return scope, rolememory.ErrForbidden
		}
		return scope, rolememory.ErrUnavailable
	}
	if current.OwnerUserID != p.SubjectID || current.WorkspaceID != q.WorkspaceID || current.ConversationID != q.ConversationID {
		return scope, rolememory.ErrForbidden
	}
	scope.WorkspaceID, scope.ProjectID = current.WorkspaceID, current.ProjectID
	switch current.Audience {
	case collaboration.ConversationAudienceOwnerPrivate:
	case collaboration.ConversationAudienceShared:
		if current.AudienceID == "" {
			return scope, rolememory.ErrForbidden
		}
		scope.Audience = rolememory.Audience{Kind: rolememory.AudienceGroup, ID: current.AudienceID}
	default:
		return scope, rolememory.ErrForbidden
	}
	return scope, nil
}

func (d roleMemoryDependencies) valid() bool {
	return d.sessions != nil && d.principals != nil && d.users != nil && d.workspaces != nil && d.marketplace != nil && d.chat != nil
}
