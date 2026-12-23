package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
)

func (a *roleAutoRuntime) authorizeManagement(ctx context.Context, p identity.Principal, workspace, conversation string) (identity.Principal, error) {
	live, err := a.authority.owner(ctx, p.SubjectID, workspace)
	if err != nil {
		return identity.Principal{}, err
	}
	c, err := a.authority.chat.GetConversation(ctx, live, workspace, conversation)
	if err != nil {
		return identity.Principal{}, err
	}
	if c.Conversation.ID != conversation || c.Conversation.WorkspaceID != workspace || c.Conversation.UserID != live.SubjectID {
		return identity.Principal{}, collaborationrun.ErrForbidden
	}
	return live, nil
}
func (a *roleAutoRuntime) ListRuns(ctx context.Context, p identity.Principal, workspace, conversation string) ([]collaborationrun.RunStatus, error) {
	p, err := a.authorizeManagement(ctx, p, workspace, conversation)
	if err != nil {
		return nil, err
	}
	return a.repo.ListStatus(ctx, p.SubjectID, workspace, conversation)
}
func (a *roleAutoRuntime) ControlRun(ctx context.Context, p identity.Principal, q roleimhttp.RunControl) error {
	p, err := a.authorizeManagement(ctx, p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return err
	}
	root, err := a.repo.GetRoot(ctx, q.RootID)
	if err != nil {
		return err
	}
	if root.OwnerUserID != p.SubjectID || root.WorkspaceID != q.WorkspaceID || root.ConversationID != q.ConversationID {
		return collaborationrun.ErrForbidden
	}
	switch q.Action {
	case "cancel":
		// 取消是单向安全收束：旧界面也可以取消，但不能据旧 revision 恢复运行。
		_, err = a.service.CancelRoot(ctx, p, root.ID, "owner_requested")
	case "pause":
		_, err = a.repo.SetPaused(ctx, root.ID, p.SubjectID, q.Revision, true)
	case "resume":
		verdict, e := a.authority.CheckAuthority(ctx, root)
		if e != nil {
			return e
		}
		if !verdict.Valid {
			return collaborationrun.ErrForbidden
		}
		_, err = a.repo.SetPaused(ctx, root.ID, p.SubjectID, q.Revision, false)
	default:
		return collaborationrun.ErrInvalid
	}
	return err
}

var _ roleimhttp.Runs = (*roleAutoRuntime)(nil)
