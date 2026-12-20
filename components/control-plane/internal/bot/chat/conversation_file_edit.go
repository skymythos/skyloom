package workspaceagent

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

type conversationFileEditor interface {
	EditFile(context.Context, identity.Principal, conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error)
}

type conversationFileEditController interface {
	GetEditControl(context.Context, identity.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	AcquireEditControl(context.Context, identity.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	RenewEditControl(context.Context, identity.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	ReleaseEditControl(context.Context, identity.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	GetFileEditStatus(context.Context, identity.Principal, workspaceedit.StatusRequest) (workspaceedit.FileEditResult, error)
	ReconcileFileEdit(context.Context, identity.Principal, workspaceedit.ReconcileRequest) (workspaceedit.FileEditResult, error)
}

func (a *Application) EditConversationFile(ctx context.Context, principal identity.Principal, value conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error) {
	if a == nil || a.workspace == nil {
		return conversationworkspace.FileEditResult{}, conversationworkspace.ErrUnavailable
	}
	// 每次写入重新验证会话所属用户及 Workspace 授权，目录路径不能代替权限。
	if err := a.authorizeConversationFileEdit(ctx, principal, value.WorkspaceID, value.ConversationID); err != nil {
		return conversationworkspace.FileEditResult{}, err
	}
	editor, ok := a.workspace.(conversationFileEditor)
	if !ok {
		return conversationworkspace.FileEditResult{}, conversationworkspace.ErrUnavailable
	}
	return editor.EditFile(ctx, principal, value)
}

func (a *Application) authorizeConversationFileEdit(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) error {
	if a == nil || a.workspace == nil {
		return conversationworkspace.ErrUnavailable
	}
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return ErrCapabilityUnavailable
	}
	return nil
}

func (a *Application) GetConversationFileEditControl(ctx context.Context, principal identity.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	if err := a.authorizeConversationFileEdit(ctx, principal, value.WorkspaceID, value.ConversationID); err != nil {
		return workspaceedit.Control{}, err
	}
	editor, ok := a.workspace.(conversationFileEditController)
	if !ok {
		return workspaceedit.Control{}, conversationworkspace.ErrUnavailable
	}
	return editor.GetEditControl(ctx, principal, value)
}

func (a *Application) AcquireConversationFileEditControl(ctx context.Context, principal identity.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	if err := a.authorizeConversationFileEdit(ctx, principal, value.WorkspaceID, value.ConversationID); err != nil {
		return workspaceedit.Control{}, err
	}
	editor, ok := a.workspace.(conversationFileEditController)
	if !ok {
		return workspaceedit.Control{}, conversationworkspace.ErrUnavailable
	}
	return editor.AcquireEditControl(ctx, principal, value)
}

func (a *Application) RenewConversationFileEditControl(ctx context.Context, principal identity.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	if err := a.authorizeConversationFileEdit(ctx, principal, value.WorkspaceID, value.ConversationID); err != nil {
		return workspaceedit.Control{}, err
	}
	editor, ok := a.workspace.(conversationFileEditController)
	if !ok {
		return workspaceedit.Control{}, conversationworkspace.ErrUnavailable
	}
	return editor.RenewEditControl(ctx, principal, value)
}

func (a *Application) ReleaseConversationFileEditControl(ctx context.Context, principal identity.Principal, value workspaceedit.ControlRequest) (workspaceedit.Control, error) {
	if err := a.authorizeConversationFileEdit(ctx, principal, value.WorkspaceID, value.ConversationID); err != nil {
		return workspaceedit.Control{}, err
	}
	editor, ok := a.workspace.(conversationFileEditController)
	if !ok {
		return workspaceedit.Control{}, conversationworkspace.ErrUnavailable
	}
	return editor.ReleaseEditControl(ctx, principal, value)
}

func (a *Application) GetConversationFileEditStatus(ctx context.Context, principal identity.Principal, value workspaceedit.StatusRequest) (workspaceedit.FileEditResult, error) {
	if err := a.authorizeConversationFileEdit(ctx, principal, value.WorkspaceID, value.ConversationID); err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	editor, ok := a.workspace.(conversationFileEditController)
	if !ok {
		return workspaceedit.FileEditResult{}, conversationworkspace.ErrUnavailable
	}
	return editor.GetFileEditStatus(ctx, principal, value)
}

func (a *Application) ReconcileConversationFileEdit(ctx context.Context, principal identity.Principal, value workspaceedit.ReconcileRequest) (workspaceedit.FileEditResult, error) {
	if err := a.authorizeConversationFileEdit(ctx, principal, value.WorkspaceID, value.ConversationID); err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	editor, ok := a.workspace.(conversationFileEditController)
	if !ok {
		return workspaceedit.FileEditResult{}, conversationworkspace.ErrUnavailable
	}
	return editor.ReconcileFileEdit(ctx, principal, value)
}
