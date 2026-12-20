package collaboration

import (
	"context"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// AutomaticTarget 只证明本人已经确认的 managed 成员当前仍可执行，不创建成员或执行意图。
// 角色、release、运行绑定与机器分别查询其权威；任何一项变化都不能继承旧根的授权。
func (s *Service) AutomaticTarget(ctx context.Context, p identity.Principal, workspaceID, conversationID, sessionID string) (Session, ExecutionTarget, error) {
	ctx = identity.WithPrincipal(ctx, p)
	if s == nil || s.executionTargets == nil || !p.CanAccessWorkspace(workspaceID) {
		return Session{}, ExecutionTarget{}, ErrForbidden
	}
	current, err := s.repository.GetSession(ctx, sessionID)
	if err != nil {
		return Session{}, ExecutionTarget{}, err
	}
	if current.UserID != p.SubjectID || current.WorkspaceID != workspaceID || current.ConversationID != conversationID || current.Status == SessionLeft || current.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole || current.Agent.AssetID == "" || current.ExecutionBinding == nil || !current.ExecutionBinding.Valid() {
		return Session{}, ExecutionTarget{}, ErrForbidden
	}
	if err = s.conversations.AuthorizeRoleAgentConversation(ctx, p, workspaceID, conversationID); err != nil {
		return Session{}, ExecutionTarget{}, err
	}
	lock, err := s.PublishedManagedRelease(ctx, p, workspaceID, current.Agent.AssetID, current.Agent.ReleaseID)
	if err != nil {
		return Session{}, ExecutionTarget{}, err
	}
	if lock.ReleaseID != current.Agent.ReleaseID || lock.ReleaseDigest != current.Agent.ReleaseDigest || lock.ExecutionKind != current.Agent.ExecutionKind {
		return Session{}, ExecutionTarget{}, ErrConflict
	}
	if err = s.validateManagedLock(ctx, p, current); err != nil {
		return Session{}, ExecutionTarget{}, err
	}
	target, err := s.executionTargets.ResolveExecutionTarget(ctx, p, workspaceID, conversationID)
	if err != nil {
		return Session{}, ExecutionTarget{}, err
	}
	if current.ExecutionTarget != nil && *current.ExecutionTarget != target {
		return Session{}, ExecutionTarget{}, ErrConflict
	}
	ctx = WithPinnedExecutionTarget(ctx, target)
	if s.validateExecutionBinding == nil {
		return Session{}, ExecutionTarget{}, ErrExecutionBindingRequired
	}
	if err = s.validateExecutionBinding(ctx, p, workspaceID, *current.ExecutionBinding); err != nil {
		return Session{}, ExecutionTarget{}, err
	}
	if (target.Kind == ExecutionTargetMachine) != (current.ExecutionBinding.LocalCLI != nil) {
		return Session{}, ExecutionTarget{}, ErrUnsupportedBinding
	}
	return current, target, nil
}
