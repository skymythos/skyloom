package workspaceagent

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type nativeThreadLoopResolver interface {
	NativeThreadLoopAllowed(context.Context, iam.Principal, Turn) (bool, error)
}

// NativeThreadLoopAllowed 只读取权威绑定与 Runner 派生能力，不从用户正文推断角色。
// 执行 Thread 且父会话身份一致返回服务端能力；旧 Runner 缺字段返回 false。
// 身份失配或读取故障返回错误，不降级为根据 ThreadID 猜测；不创建执行或扩大工具权限。
func (a *Application) NativeThreadLoopAllowed(ctx context.Context, principal iam.Principal, turn Turn) (bool, error) {
	if _, shared := sharedGroupContext(ctx); shared || !nativeThreadLoopTurn(turn) || a == nil || a.turns == nil {
		return false, nil
	}
	binding, ready, err := a.nativeThreadLoopBinding(ctx, principal, turn)
	if err != nil || !ready {
		return false, err
	}
	thread, err := a.loadProjectThread(ctx, principal, turn.WorkspaceID, binding.ProjectID, binding.ThreadID)
	if err != nil {
		return false, err
	}
	if !thread.NativeLoopAllowed || thread.Kind != "execution" {
		return false, nil
	}
	return a.nativeThreadLoopParent(ctx, principal, turn, binding, thread.ParentConversationID)
}

func (a *Application) nativeThreadLoopBinding(ctx context.Context, principal iam.Principal, turn Turn) (Conversation, bool, error) {
	if !validThreadPrincipal(principal, turn) {
		return Conversation{}, false, ErrForbidden
	}
	binding, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, turn.ConversationID)
	if err != nil {
		return binding, false, err
	}
	if binding.ID != turn.ConversationID || !validThreadParent(binding, principal, turn, "") {
		return binding, false, ErrForbidden
	}
	if !nativeThreadBindingCandidate(binding) {
		return binding, false, nil
	}
	if binding.ThreadID != binding.ID {
		return binding, false, ErrForbidden
	}
	return binding, true, nil
}

func nativeThreadBindingCandidate(binding Conversation) bool {
	return binding.Type == ConversationTypeAgentSession && binding.ProjectID != "" && binding.ThreadID != "" && binding.ProjectRole == ""
}

func (a *Application) nativeThreadLoopParent(ctx context.Context, principal iam.Principal, turn Turn, binding Conversation, parentID string) (bool, error) {
	if parentID == "" || parentID != binding.ParentConversationID || parentID == binding.ID {
		return false, ErrForbidden
	}
	parent, err := a.turns.GetConversationBinding(ctx, principal.SubjectID, parentID)
	if err != nil {
		return false, err
	}
	if !validNativeLoopParent(parent, principal, turn, binding.ProjectID, parentID) {
		return false, ErrForbidden
	}
	project, err := a.threadToolProject(ctx, principal, turn.WorkspaceID, binding.ProjectID)
	if err != nil {
		return false, err
	}
	if project.MainConversationID != parent.ID {
		return false, ErrForbidden
	}
	return true, nil
}

func validNativeLoopParent(parent Conversation, principal iam.Principal, turn Turn, project, id string) bool {
	return parent.ID == id && validThreadParent(parent, principal, turn, project) && parent.ThreadID == "" && parent.Type == ConversationTypeAgentSession && parent.ProjectRole != "discussion"
}

func nativeThreadLoopTurn(turn Turn) bool {
	return normalizedWorkMode(turn.WorkMode) != WorkModePlan && turn.CollaborationRootTurnID == "" && turn.PersonalMemorySnapshotID != SharedContextSnapshotID
}

func (w *Worker) nativeThreadLoopAllowed(ctx context.Context, principal iam.Principal, turn Turn, coordinator bool) (bool, error) {
	if coordinator || !nativeThreadLoopTurn(turn) {
		return false, nil
	}
	resolver, ok := w.config.ProjectTools.(nativeThreadLoopResolver)
	if !ok {
		return false, nil
	}
	return resolver.NativeThreadLoopAllowed(ctx, principal, turn)
}
