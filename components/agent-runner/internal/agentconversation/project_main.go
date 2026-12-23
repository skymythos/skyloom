package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func validProjectKind(kind string) bool {
	return kind == "" || kind == "project" || kind == "repository"
}

// isProjectKind 兼容旧仓库分组和空 kind，统一固定主会话的创建、绑定和删除约束。
func isProjectKind(kind string) bool { return validProjectKind(kind) }

func samePreparedProjectRole(existing, requested api.Conversation, project api.Project) bool {
	if existing.ProjectRole == requested.ProjectRole {
		return true
	}
	return requested.ProjectRole == "main" && existing.ProjectRole == "" && existing.ThreadID == "" && project.MainConversationID == existing.ID
}

func bindProjectMain(ctx context.Context, tx *sql.Tx, project api.Project, conversation api.Conversation) (api.Project, error) {
	if conversation.ProjectRole == "discussion" || conversation.ProjectID != project.ID || conversation.WorkspaceID != project.WorkspaceID || conversation.ThreadID != "" {
		return project, ErrConflict
	}
	if project.MainConversationID != "" {
		if project.MainConversationID != conversation.ID {
			return project, ErrConflict
		}
		return project, nil
	}
	project.MainConversationID = conversation.ID
	project.Revision++
	project.UpdatedAt = time.Now().UTC()
	_, err := tx.ExecContext(ctx, `UPDATE projects SET document=? WHERE id=? AND workspace=?`, encode(project), project.ID, project.WorkspaceID)
	return project, err
}

func (s *Store) bindMainConversation(ctx context.Context, tx *sql.Tx, q api.Request) (api.Project, error) {
	var input struct {
		ConversationID string `json:"conversationId"`
	}
	if json.Unmarshal(q.Value, &input) != nil || !validID(input.ConversationID) {
		return api.Project{}, ErrInvalid
	}
	fingerprint := threadFingerprint(q)
	if response, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, fingerprint); err != nil {
		return api.Project{}, err
	} else if replay {
		var project api.Project
		err = json.Unmarshal(response, &project)
		return project, err
	}
	project, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, false)
	if err != nil {
		return project, err
	}
	conversation, err := s.conversation(ctx, tx, q.WorkspaceID, input.ConversationID)
	if err != nil {
		return project, err
	}
	project, err = bindProjectMain(ctx, tx, project, conversation)
	if err != nil {
		return project, err
	}
	if err = s.bindDiscussionParents(ctx, tx, conversation); err != nil {
		return project, err
	}
	if err = saveProjectCommand(ctx, tx, q, fingerprint, project); err != nil {
		return project, err
	}
	return project, tx.Commit()
}
