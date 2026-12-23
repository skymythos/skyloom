package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func contextResetKey(userID, workspaceID, idempotencyKey string) string {
	return userID + "\x00" + workspaceID + "\x00" + idempotencyKey
}

func contextResetLockKey(userID, workspaceID, idempotencyKey string) string {
	digest := sha256.Sum256([]byte(contextResetKey(userID, workspaceID, idempotencyKey)))
	return hex.EncodeToString(digest[:])
}

func (r *PostgresRepository) CleanContext(ctx context.Context, userID, workspaceID, conversationID, idempotencyKey string, now time.Time) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(conversationID) == "" || strings.TrimSpace(idempotencyKey) == "" {
		return ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = scanConversation(tx.QueryRow(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL FOR UPDATE`, conversationID, userID, workspaceID)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, contextResetLockKey(userID, workspaceID, idempotencyKey)); err != nil {
		return err
	}
	var existingConversationID string
	err = tx.QueryRow(ctx, `SELECT conversation_id FROM workspace_chat_context_resets WHERE user_id=$1 AND workspace_id=$2 AND idempotency_key=$3`, userID, workspaceID, idempotencyKey).Scan(&existingConversationID)
	if err == nil {
		if existingConversationID != conversationID {
			return ErrIdempotencyConflict
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_turns WHERE conversation_id=$1 AND status IN ('queued','running'))`, conversationID).Scan(&active); err != nil {
		return err
	}
	if active {
		return ErrTurnActive
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_chat_conversations SET context_start_at=$2,updated_at=$2 WHERE id=$1`, conversationID, now); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_chat_context_resets(user_id,workspace_id,idempotency_key,conversation_id,reset_at) VALUES($1,$2,$3,$4,$5)`, userID, workspaceID, idempotencyKey, conversationID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (r *PostgresRepository) ForkConversation(ctx context.Context, c Conversation, messages []Message) (Conversation, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Conversation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = scanConversation(tx.QueryRow(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL FOR UPDATE`, c.ParentConversationID, c.UserID, c.WorkspaceID)); err != nil {
		return Conversation{}, err
	}
	// A deterministic child identity serializes retries, including retries on another source.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, c.ID); err != nil {
		return Conversation{}, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_chat_conversations WHERE id=$1)`, c.ID).Scan(&exists); err != nil {
		return Conversation{}, err
	}
	if exists {
		existing, readErr := scanConversation(tx.QueryRow(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE id=$1 AND deleted_at IS NULL`, c.ID))
		if readErr != nil {
			return Conversation{}, ErrConflict
		}
		if existing.ParentConversationID != c.ParentConversationID || existing.ParentMessageID != c.ParentMessageID {
			return Conversation{}, ErrIdempotencyConflict
		}
		return existing, nil
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,agent_bot_id,agent_bot_revision,environment_generation,created_at,updated_at,parent_conversation_id,parent_message_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, c.ID, c.UserID, c.WorkspaceID, c.Type, c.Title, c.ActionMode, c.ActionModeRevision, c.AgentBotID, c.AgentBotRevision, c.EnvironmentGeneration, c.CreatedAt, c.UpdatedAt, c.ParentConversationID, c.ParentMessageID); err != nil {
		return Conversation{}, err
	}
	var prevDelivered time.Time
	for _, m := range messages {
		content, contentErr := contentJSON(m)
		if contentErr != nil {
			return Conversation{}, contentErr
		}
		deliveredAt := nextMonotonicDeliveredAt(prevDelivered, m.CreatedAt)
		prevDelivered = deliveredAt
		if _, err = tx.Exec(ctx, `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,action,created_at,delivered_at,skill_references,message_reference,content,content_revision) VALUES($1,$2,$3,$4,'',$5,$6,$7,$8,$9,$10)`, m.ID, c.ID, m.Role, m.Text, m.CreatedAt, deliveredAt, skillReferencesJSON(m.SkillReferences), m.MessageReference, content, m.ContentRevision); err != nil {
			return Conversation{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Conversation{}, err
	}
	return c, nil
}

func (r *PostgresRepository) ImportConversation(ctx context.Context, c Conversation, messages []Message) (Conversation, error) {
	if c.ProjectID != "" {
		return Conversation{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Conversation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, c.ID); err != nil {
		return Conversation{}, err
	}
	if existing, found, err := lookupImportedPGConversation(ctx, tx, c); err != nil || found {
		return existing, err
	}
	if err = insertImportedPGConversationAndMessages(ctx, tx, c, messages); err != nil {
		return Conversation{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Conversation{}, err
	}
	return c, nil
}

func lookupImportedPGConversation(ctx context.Context, tx pgx.Tx, c Conversation) (Conversation, bool, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_chat_conversations WHERE id=$1)`, c.ID).Scan(&exists); err != nil {
		return Conversation{}, false, err
	}
	if !exists {
		return Conversation{}, false, nil
	}
	existing, readErr := scanConversation(tx.QueryRow(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE id=$1 AND deleted_at IS NULL`, c.ID))
	if readErr != nil || existing.UserID != c.UserID || existing.WorkspaceID != c.WorkspaceID {
		return Conversation{}, false, ErrConflict
	}
	return existing, true, nil
}

func insertImportedPGConversationAndMessages(ctx context.Context, tx pgx.Tx, c Conversation, messages []Message) error {
	if _, err := tx.Exec(ctx, `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,agent_bot_id,agent_bot_revision,environment_generation,runtime_id,assistant_features,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, c.ID, c.UserID, c.WorkspaceID, c.Type, c.Title, c.ActionMode, c.ActionModeRevision, c.AgentBotID, c.AgentBotRevision, c.EnvironmentGeneration, c.RuntimeID, assistantFeatureStrings(c.AssistantFeatures), c.CreatedAt, c.UpdatedAt); err != nil {
		return err
	}
	var prevDelivered time.Time
	for _, m := range messages {
		content, contentErr := contentJSON(m)
		if contentErr != nil {
			return contentErr
		}
		deliveredAt := nextMonotonicDeliveredAt(prevDelivered, m.CreatedAt)
		prevDelivered = deliveredAt
		if _, err := tx.Exec(ctx, `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,action,created_at,delivered_at,skill_references,message_reference,content,content_revision) VALUES($1,$2,$3,$4,'',$5,$6,$7,$8,$9,$10)`, m.ID, c.ID, m.Role, m.Text, m.CreatedAt, deliveredAt, skillReferencesJSON(m.SkillReferences), m.MessageReference, content, m.ContentRevision); err != nil {
			return err
		}
	}
	return nil
}
