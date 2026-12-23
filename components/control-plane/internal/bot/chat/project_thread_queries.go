package workspaceagent

import (
	"context"
	"encoding/json"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

func (a *Application) listProjectThreadTool(ctx context.Context, principal iam.Principal, turn Turn, scope projectThreadScope) (json.RawMessage, error) {
	return a.recallProjectWorkDirectory(ctx, principal, turn, scope, projectWorkRecallArguments{Limit: projectWorkRecallPageLimit})
}

func (a *Application) projectThreadDetailTool(ctx context.Context, principal iam.Principal, turn Turn, thread api.Thread) (json.RawMessage, error) {
	detail, err := a.GetConversation(ctx, principal, turn.WorkspaceID, thread.ID)
	if err != nil {
		return nil, err
	}
	if detail.Conversation.ThreadID != thread.ID || detail.Conversation.ProjectID != thread.ProjectID || detail.Conversation.ParentConversationID != turn.ConversationID {
		return nil, ErrForbidden
	}
	var local api.Detail
	if err := convertLocal(detail, &local); err != nil {
		return nil, err
	}
	return sessiontools.ProjectThreadDetail(thread, local)
}
