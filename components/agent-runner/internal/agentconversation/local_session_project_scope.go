package agentconversation

import (
	"context"
	"database/sql"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type localProjectScope struct {
	conversation api.Conversation
	project      api.Project
}

func (scope *localSessionTools) projectScope(ctx context.Context, turn api.Turn, name string) (localProjectScope, error) {
	if sharedSessionTurn(turn) {
		return localProjectScope{}, ErrForbidden
	}
	out, err := scope.loadProjectScope(ctx)
	if err != nil {
		return out, err
	}
	if projectThreadTool(name) && !projectMainSession(out) {
		return out, ErrForbidden
	}
	if projectThreadMutation(name) {
		if err = scope.authorizeProjectMutation(ctx, turn, out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (scope *localSessionTools) loadProjectScope(ctx context.Context) (localProjectScope, error) {
	var out localProjectScope
	q := scope.request
	tx, err := scope.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	out.conversation, err = scope.store.conversation(ctx, tx, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return out, err
	}
	if out.conversation.UserID != scope.store.owner || out.conversation.WorkspaceID != q.WorkspaceID || out.conversation.ProjectID == "" {
		return out, ErrForbidden
	}
	out.project, err = scope.store.project(ctx, tx, q.WorkspaceID, out.conversation.ProjectID, true)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func sharedSessionTurn(turn api.Turn) bool {
	if turn.PersonalMemorySnapshotID == "shared-context-v1:no-private-memory" {
		return true
	}
	if turn.Instructions != nil {
		for _, source := range turn.Instructions.Sources {
			if source.Kind == "group_context" {
				return true
			}
		}
	}
	return false
}
func projectMainSession(scope localProjectScope) bool {
	return scope.conversation.Type == "agent_session" && scope.conversation.ThreadID == "" && scope.project.Kind != "repository" && scope.project.MainConversationID == scope.conversation.ID
}
func projectThreadTool(name string) bool {
	switch name {
	case native.SessionToolProjectThreadGet, native.SessionToolProjectThreadDeliveryGet, native.SessionToolProjectThreadDeliveryCapture, native.SessionToolProjectThreadReview:
		return true
	case native.SessionToolProjectThreadDispatch, native.SessionToolProjectThreadDispatchGet, native.SessionToolProjectThreadDispatchStop:
		return true
	}
	return false
}
func projectThreadMutation(name string) bool {
	return name == native.SessionToolProjectThreadDeliveryCapture || name == native.SessionToolProjectThreadReview || name == native.SessionToolProjectThreadDispatchStop
}
func allowedProjectActionMode(mode string) bool {
	return mode == "automatic" || mode == "smart_approval"
}

func (scope *localSessionTools) authorizeProjectMutation(ctx context.Context, turn api.Turn, project localProjectScope) error {
	if turn.WorkMode == "plan" || project.project.Archived || !allowedProjectActionMode(project.conversation.ActionMode) {
		return ErrForbidden
	}
	mode, err := scope.store.TurnActionMode(ctx, turn.WorkspaceID, turn.ConversationID, turn.ID)
	if err != nil {
		return err
	}
	if mode != "" && !allowedProjectActionMode(mode) {
		return ErrForbidden
	}
	return nil
}

func (scope *localSessionTools) ownedProjectThread(ctx context.Context, project localProjectScope, id string) (api.Thread, error) {
	thread, err := scope.store.Thread(ctx, project.conversation.WorkspaceID, id)
	if err != nil {
		return thread, err
	}
	if thread.ProjectID != project.project.ID || thread.ParentConversationID != project.conversation.ID {
		return api.Thread{}, ErrForbidden
	}
	return thread, nil
}
