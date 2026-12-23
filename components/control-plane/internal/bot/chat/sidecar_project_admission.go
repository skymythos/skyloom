package workspaceagent

import (
	"context"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// withSidecarParentBinding 在运行前重查父会话归属；实际项目准入由 Runner 本地保证。
func (a *Application) withSidecarParentBinding(ctx context.Context, p identity.Principal, q SidecarSendRequest, project string, run func(context.Context) error) error {
	if project == "" {
		return run(ctx)
	}
	current, err := a.GetConversation(ctx, p, q.WorkspaceID, q.ParentConversationID)
	if err != nil {
		return err
	}
	if current.Conversation.ProjectID != project {
		return ErrConflict
	}
	return run(ctx)
}
