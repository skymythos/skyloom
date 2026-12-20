package collaboration

import (
	"context"
	"errors"
	"fmt"
	"sync"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
)

// RoleMemoryAuthorityConfig 声明真实权威。全部必填：任何一项缺失都不构造，不存在默认放行。
type RoleMemoryAuthorityConfig struct {
	// Sessions 是执行意图与执行归属的权威（会话仓储）。
	Sessions interface {
		GetSession(context.Context, string) (Session, error)
	}
	// Principals 重新解析 owner 当前的 IAM 视图（账号 active、workspace 成员关系）。
	Principals interface {
		ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
	}
	// Users 只用于把 ResolveActivePrincipal 折叠的“认证失败”还原成可区分的事实：
	// 用户确实不存在或已停用才是撤权；读取失败（临时故障）不是撤权，必须保留原执行并可重试。
	Users interface {
		FindUserByID(context.Context, string) (identity.User, error)
	}
	// Workspaces 核对 workspace 所属组织当前仍可使用。
	Workspaces interface {
		CanUseWorkspaceOrganization(context.Context, string) error
	}
	// Marketplace 是资产权威：Agent 当前可读、处于 active，且冻结 Release 的 ID 与摘要真实存在。
	Marketplace Marketplace
	// Conversations 重新核对 conversation 的 owner/workspace/project。
	Conversations ConversationScopeResolver
	// Projects 核对项目当前仍对 owner 可用；项目级 Scope 必须经它授权。
	Projects ProjectAccess
	Groups   rolememory.GroupAuthorizer
	// Employees 可选：核对通过长期员工目录加入协作的成员（含自有可培养副本与只读雇佣实例）。
	Employees EmployeeResolver
}

// ProjectAccess 核对 owner 在 workspace 内对项目的当前权限。
type ProjectAccess interface {
	AuthorizeProject(ctx context.Context, principal identity.Principal, workspaceID, projectID string) error
}

// RoleMemoryAuthority 同时实现 rolememory 的 Scope 授权、调用授权与终态证据端口。
type RoleMemoryAuthority struct {
	config    RoleMemoryAuthorityConfig
	mu        sync.RWMutex
	employees EmployeeResolver
}

func NewRoleMemoryAuthority(config RoleMemoryAuthorityConfig) (*RoleMemoryAuthority, error) {
	if config.Sessions == nil || config.Principals == nil || config.Users == nil || config.Workspaces == nil || config.Marketplace == nil || config.Conversations == nil || config.Projects == nil {
		return nil, ErrInvalid
	}
	return &RoleMemoryAuthority{config: config, employees: config.Employees}, nil
}

// SetEmployeeResolver 在服务装配阶段接入员工目录授权端口。
func (a *RoleMemoryAuthority) SetEmployeeResolver(resolve EmployeeResolver) error {
	if a == nil || resolve == nil {
		return ErrInvalid
	}
	a.mu.Lock()
	a.employees = resolve
	a.mu.Unlock()
	return nil
}

func (a *RoleMemoryAuthority) employeeResolver() EmployeeResolver {
	a.mu.RLock()
	resolve := a.employees
	a.mu.RUnlock()
	return resolve
}

var (
	_ rolememory.Authorizer           = (*RoleMemoryAuthority)(nil)
	_ rolememory.InvocationAuthorizer = (*RoleMemoryAuthority)(nil)
	_ rolememory.InvocationStates     = (*RoleMemoryAuthority)(nil)
)

// currentOwner 重新解析 owner 的当前 IAM 视图。identity.Service 会把任意读取错误折叠成
// ErrAuthenticationFailed，所以这里只在用户被确认不存在或不再 active 时才判定撤权；
// 无法确认（读取故障、缺少端口）一律按依赖故障返回，不伪装成撤权，也不终结原执行。
func (a *RoleMemoryAuthority) currentOwner(ctx context.Context, principal identity.Principal) (identity.Principal, error) {
	fresh, err := a.config.Principals.ResolveActivePrincipal(ctx, principal.SubjectID)
	if err != nil {
		if !errors.Is(err, identity.ErrAuthenticationFailed) {
			return identity.Principal{}, fmt.Errorf("resolve owner: %w", err)
		}
		if a.config.Users == nil {
			return identity.Principal{}, fmt.Errorf("resolve owner: cannot distinguish revocation from a read failure: %w", err)
		}
		user, lookupErr := a.config.Users.FindUserByID(ctx, principal.SubjectID)
		switch {
		case errors.Is(lookupErr, identity.ErrNotFound):
			return identity.Principal{}, fmt.Errorf("%w: owner does not exist", rolememory.ErrForbidden)
		case lookupErr != nil:
			return identity.Principal{}, fmt.Errorf("resolve owner: %w", lookupErr)
		case user.Status != identity.UserActive:
			return identity.Principal{}, fmt.Errorf("%w: owner is not active", rolememory.ErrForbidden)
		default:
			return identity.Principal{}, fmt.Errorf("resolve owner: principal is unavailable: %w", err)
		}
	}
	if fresh.SubjectID != principal.SubjectID || fresh.Status != identity.UserActive {
		return identity.Principal{}, fmt.Errorf("%w: owner is not active", rolememory.ErrForbidden)
	}
	return fresh, nil
}

// currentAgent 返回 owner 当前可读且处于 active 的 managed 角色资产。
func (a *RoleMemoryAuthority) currentAgent(ctx context.Context, owner identity.Principal, agentID string) (assetlibrary.Asset, error) {
	asset, err := a.config.Marketplace.Get(ctx, owner, agentID)
	if err != nil {
		if errors.Is(err, assetlibrary.ErrForbidden) || errors.Is(err, assetlibrary.ErrNotFound) {
			return assetlibrary.Asset{}, fmt.Errorf("%w: agent is not readable", rolememory.ErrForbidden)
		}
		return assetlibrary.Asset{}, fmt.Errorf("resolve agent: %w", err)
	}
	if asset.ID != agentID || asset.Kind != assetlibrary.KindAgent || asset.Status != assetlibrary.StatusActive {
		return assetlibrary.Asset{}, fmt.Errorf("%w: agent is not active", rolememory.ErrForbidden)
	}
	return asset, nil
}

// authorizeRoleAgent 核对 Marketplace 角色资产或活跃员工成员（含只读雇佣与自有可培养副本）。
func (a *RoleMemoryAuthority) authorizeRoleAgent(ctx context.Context, owner identity.Principal, scope rolememory.Scope) error {
	if _, err := a.currentAgent(ctx, owner, scope.AgentID); err == nil {
		return nil
	} else if !errors.Is(err, rolememory.ErrForbidden) {
		return err
	}
	resolve := a.employeeResolver()
	if resolve == nil {
		return fmt.Errorf("%w: agent is not readable", rolememory.ErrForbidden)
	}
	lock, err := resolve(ctx, owner, scope.WorkspaceID, scope.AgentID)
	if err != nil {
		if isEmployeeAccessDenied(err) {
			return fmt.Errorf("%w: agent is not readable", rolememory.ErrForbidden)
		}
		return fmt.Errorf("resolve employee agent: %w", err)
	}
	if lock.IdentitySource != "employee" || lock.AssetID != scope.AgentID {
		return fmt.Errorf("%w: agent is not readable", rolememory.ErrForbidden)
	}
	return nil
}

func isEmployeeAccessDenied(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) ||
		errors.Is(err, employee.ErrNotFound) || errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotReady)
}

// AuthorizeRoleMemory 是 Scope 级授权：owner 当前 active、Agent 当前可读且 active、workspace 与项目权限仍有效。
func (a *RoleMemoryAuthority) AuthorizeRoleMemory(ctx context.Context, principal identity.Principal, _ rolememory.Action, scope rolememory.Scope) error {
	if scope.Audience.Kind == rolememory.AudienceGroup {
		if a.config.Groups == nil {
			return rolememory.ErrForbidden
		}
		if err := a.config.Groups.AuthorizeGroupRoleMemory(ctx, principal, rolememory.ActionRead, scope); err != nil {
			return err
		}
	} else if scope.Audience.Kind != rolememory.AudienceUser || scope.Audience.ID != principal.SubjectID {
		return fmt.Errorf("%w: audience is not the owner", rolememory.ErrForbidden)
	}
	owner, err := a.currentOwner(ctx, principal)
	if err != nil {
		return err
	}
	if err = a.authorizeRoleAgent(ctx, owner, scope); err != nil {
		return err
	}
	return a.authorizeScopeAccess(ctx, owner, scope)
}

// authorizeScopeAccess 核对 workspace 成员关系、所属组织和项目当前仍对 owner 有效。
func (a *RoleMemoryAuthority) authorizeScopeAccess(ctx context.Context, owner identity.Principal, scope rolememory.Scope) error {
	var err error
	if scope.WorkspaceID != "" {
		if !owner.CanAccessWorkspace(scope.WorkspaceID) {
			return fmt.Errorf("%w: workspace access was revoked", rolememory.ErrForbidden)
		}
		if err = a.config.Workspaces.CanUseWorkspaceOrganization(ctx, scope.WorkspaceID); err != nil {
			if errors.Is(err, identity.ErrOrganizationInactive) || errors.Is(err, identity.ErrNotFound) {
				return fmt.Errorf("%w: workspace organization is unavailable", rolememory.ErrForbidden)
			}
			return fmt.Errorf("resolve workspace organization: %w", err)
		}
	}
	if scope.ProjectID != "" {
		if err = a.config.Projects.AuthorizeProject(ctx, owner, scope.WorkspaceID, scope.ProjectID); err != nil {
			if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
				return fmt.Errorf("%w: project is not available", rolememory.ErrForbidden)
			}
			return fmt.Errorf("authorize project: %w", err)
		}
	}
	return nil
}

// AuthorizeInvocation 证明 Frame 属于一个真实、已持久的执行意图：
//   - 会话仓储里该 invocation 是当前 Working invocation，且已持久了同一个 Frame；
//   - 会话 owner/workspace/Agent/固定 Release ID+摘要与 Frame 一致；
//   - 资产权威里该固定 Release 真实存在且摘要一致（不会用最新 Release 替代）；
//   - conversation 权威给出的 owner/workspace/project 与 Frame 一致。
func (a *RoleMemoryAuthority) AuthorizeInvocation(ctx context.Context, principal identity.Principal, _ rolememory.Action, claim rolememory.InvocationClaim) error {
	sessionID := sessionHint(ctx)
	if sessionID == "" {
		return fmt.Errorf("%w: no execution session", rolememory.ErrForbidden)
	}
	session, err := a.config.Sessions.GetSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
			return fmt.Errorf("%w: session is not available", rolememory.ErrForbidden)
		}
		return fmt.Errorf("read session: %w", err)
	}
	frame := claim.Frame
	intent := session.MemoryIntent
	if !invocationActive(session) || session.LastInvocationID != claim.InvocationID || !usesRoleMemory(session.Agent) ||
		!validMemoryIntent(intent, principal, session) || intent.Frame != frame {
		return fmt.Errorf("%w: invocation is not a persisted execution of this frame", rolememory.ErrForbidden)
	}
	owner, err := a.currentOwner(ctx, principal)
	if err != nil {
		return err
	}
	return a.authorizeFrameFacts(ctx, owner, session, frame)
}

// authorizeFrameFacts 核对 Frame 中不能由调用方任意填写的事实：Agent 当前可读且 active、固定 Release
// 的 ID 与摘要真实存在（不会用最新 Release 替代），以及 conversation 权威给出的 owner/workspace/
// project/受众与 Frame 一致。
func (a *RoleMemoryAuthority) authorizeFrameFacts(ctx context.Context, owner identity.Principal, session Session, frame rolememory.Frame) error {
	asset, err := a.currentAgent(ctx, owner, frame.AgentID)
	if err != nil {
		return err
	}
	pinned := false
	for _, release := range asset.Releases {
		if release.ID == frame.Release.ReleaseID {
			pinned = release.Digest == frame.Release.ReleaseDigest
			break
		}
	}
	if !pinned {
		return fmt.Errorf("%w: pinned release is not available", rolememory.ErrForbidden)
	}
	scope, err := a.config.Conversations.ResolveConversationScope(ctx, owner, session.WorkspaceID, session.ConversationID)
	if err != nil {
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
			return fmt.Errorf("%w: conversation is not available", rolememory.ErrForbidden)
		}
		return fmt.Errorf("resolve conversation scope: %w", err)
	}
	if scope.OwnerUserID != frame.OwnerID || scope.WorkspaceID != frame.WorkspaceID || scope.ConversationID != session.ConversationID || scope.ProjectID != frame.ProjectID || !scopeAudienceMatches(scope, frame.Audience) {
		return fmt.Errorf("%w: conversation scope changed", rolememory.ErrForbidden)
	}
	return nil
}

// AuthorizeRoleOutput 决定 owner 现在能否读取该 managed 会话中由私有记忆上下文产生的结果。
// 它不依赖冻结回执（终态后回执已清理，不能拿“回执不存在”当判据），而是重新核对当前
// owner/Agent/workspace/组织/项目/固定 Release/会话受众。撤权返回 rolememory.ErrForbidden，
// 其余依赖故障原样返回：调用方必须把未知视为不可读。
func (a *RoleMemoryAuthority) AuthorizeRoleOutput(ctx context.Context, principal identity.Principal, session Session) error {
	intent := session.MemoryIntent
	if !usesRoleMemory(session.Agent) || !validMemoryIntent(intent, principal, session) ||
		(intent.Frame.Audience.Kind != rolememory.AudienceGroup && (intent.Frame.Audience.Kind != rolememory.AudienceUser || intent.Frame.Audience.ID != principal.SubjectID)) {
		return fmt.Errorf("%w: output is not readable by this principal", rolememory.ErrForbidden)
	}
	frame := intent.Frame
	owner, err := a.currentOwner(ctx, principal)
	if err != nil {
		return err
	}
	if err = a.authorizeScopeAccess(ctx, owner, rolememory.Scope{AgentID: frame.AgentID, Audience: frame.Audience, WorkspaceID: frame.WorkspaceID, ProjectID: frame.ProjectID}); err != nil {
		return err
	}
	return a.authorizeFrameFacts(ctx, owner, session, frame)
}

// IsTerminal 只承认会话仓储中该 invocation 的持久终态证据（provenTerminal）。
// sessionHint 只是查找线索：会话当前不是该 invocation（未知、被取代）一律为 false；
// left、input_required、working、取消受理都不是远端终态。
func (a *RoleMemoryAuthority) IsTerminal(ctx context.Context, invocationID string) (bool, error) {
	sessionID := sessionHint(ctx)
	if sessionID == "" || invocationID == "" {
		return false, nil
	}
	session, err := a.config.Sessions.GetSession(ctx, sessionID)
	if err != nil {
		return false, err
	}
	return session.LastInvocationID == invocationID && provenTerminal(session), nil
}

func scopeAudienceMatches(scope ConversationScope, audience rolememory.Audience) bool {
	return (scope.Audience == ConversationAudienceOwnerPrivate && audience.Kind == rolememory.AudienceUser && audience.ID == scope.OwnerUserID) || (scope.Audience == ConversationAudienceShared && audience.Kind == rolememory.AudienceGroup && audience.ID != "" && audience.ID == scope.AudienceID)
}
