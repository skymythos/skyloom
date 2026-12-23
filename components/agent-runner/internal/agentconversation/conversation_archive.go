package agentconversation

import (
	"context"
	"database/sql"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const conversationPreviewMaxRunes = 120

// Archive toggles Archived on a standalone Quick Chat conversation so only
// independent agent_session records can move between active and archived views.
func (s *Store) Archive(ctx context.Context, workspace, id string, archived bool) (api.Conversation, error) {
	if !validID(workspace) || !validID(id) {
		return api.Conversation{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Conversation{}, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := s.archiveUpdateTx(ctx, tx, workspace, id, archived)
	if err != nil {
		return api.Conversation{}, err
	}
	if err = tx.Commit(); err != nil {
		return api.Conversation{}, err
	}
	if archived {
		if err = s.stopClosedSidecars(ctx, workspace, "", id); err != nil {
			return api.Conversation{}, err
		}
	}
	return c, nil
}

func (s *Store) archiveUpdateTx(ctx context.Context, tx *sql.Tx, workspace, id string, archived bool) (api.Conversation, error) {
	c, err := s.conversation(ctx, tx, workspace, id)
	if err != nil {
		return api.Conversation{}, err
	}
	if !isQuickChatConversation(c) {
		return api.Conversation{}, ErrConflict
	}
	if c.Archived != archived {
		c.Archived = archived
		c.UpdatedAt = time.Now().UTC()
		stored := c
		stored.LastMessagePreview = ""
		clearDerivedConversationFields(&stored)
		if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(stored), id); err != nil {
			return api.Conversation{}, err
		}
	}
	status, preview, err := s.conversationSummaryFields(ctx, tx, id)
	if err != nil {
		return api.Conversation{}, err
	}
	status.apply(&c)
	c.LastMessagePreview = preview
	return c, nil
}

func isQuickChatConversation(c api.Conversation) bool {
	return c.Type == "agent_session" && c.ProjectID == "" && c.ThreadID == ""
}

func (s *Store) conversationSummaryFields(ctx context.Context, tx *sql.Tx, conversationID string) (conversationStatusProjection, string, error) {
	status, err := readConversationStatus(ctx, tx, conversationID)
	if err != nil {
		return conversationStatusProjection{}, "", err
	}
	var preview string
	err = tx.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT CAST(json_extract(m.document,'$.text') AS TEXT)
			FROM messages m
			WHERE m.conversation=? AND COALESCE(trim(CAST(json_extract(m.document,'$.text') AS TEXT)),'')<>''
			ORDER BY m.ordinal DESC LIMIT 1), '')`, conversationID).Scan(&preview)
	if err != nil {
		return conversationStatusProjection{}, "", err
	}
	return status, trimConversationPreview(preview), nil
}

func trimConversationPreview(raw string) string {
	normalized := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	runes := []rune(normalized)
	if len(runes) <= conversationPreviewMaxRunes {
		return normalized
	}
	return string(runes[:conversationPreviewMaxRunes-1]) + "…"
}
