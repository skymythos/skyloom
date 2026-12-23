package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"strings"
	"time"
)

func (s *Store) CleanContext(ctx context.Context, ws, id, key string) error {
	if key == "" {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c, err := s.conversation(ctx, tx, ws, id)
	if err != nil {
		return err
	}
	fingerprint := digest([]string{"clean", id})
	var prior string
	err = tx.QueryRowContext(ctx, `SELECT digest FROM commands WHERE workspace=? AND key=?`, ws, key).Scan(&prior)
	if err == nil {
		if prior == fingerprint {
			return nil
		}
		return ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var n int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE conversation=? AND status IN ('queued','running')`, id).Scan(&n)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrActive
	}
	now := time.Now().UTC()
	c.ContextStartAt = &now
	c.UpdatedAt = now
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(c), id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO commands(workspace,key,digest,response) VALUES(?,?,?,?)`, ws, key, fingerprint, encode(c)); err != nil {
		return err
	}
	if err = s.stopCollaboration(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Fork(ctx context.Context, ws string, value json.RawMessage) (api.Conversation, error) {
	var q struct {
		Child    api.Conversation
		Messages []api.Message
	}
	if json.Unmarshal(value, &q) != nil {
		return q.Child, ErrInvalid
	}
	c := q.Child
	clearDerivedConversationFields(&c)
	if c.Type != "agent_session" || c.UserID != s.owner || c.WorkspaceID != ws || !validID(c.ID) || c.ThreadID != "" {
		return c, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	parent, err := s.conversation(ctx, tx, ws, c.ParentConversationID)
	if err != nil {
		return c, err
	}
	if c.RuntimeID != parent.RuntimeID || c.ProjectID != parent.ProjectID || parent.ThreadID != "" {
		return c, ErrConflict
	}
	if c.ProjectID != "" {
		if _, err = s.project(ctx, tx, ws, c.ProjectID, false); err != nil {
			return c, err
		}
	}
	if c.ProjectID != "" {
		c.ProjectRole = "discussion"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, c.ID, ws, encode(c)); err != nil {
		return c, ErrConflict
	}
	if err = s.insertDiscussion(ctx, tx, c); err != nil {
		return c, err
	}
	for i, m := range q.Messages {
		if m.ConversationID != c.ID || !validID(m.ID) {
			return c, ErrInvalid
		}
		m.Ordinal = int64(i + 1)
		if _, err = tx.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?)`, m.ID, c.ID, encode(m), m.Ordinal); err != nil {
			return c, err
		}
	}
	return c, tx.Commit()
}

func (s *Store) callContextOp(ctx context.Context, q api.Request) (any, error) {
	switch q.Operation {
	case "context.clean":
		err := s.CleanContext(ctx, q.WorkspaceID, q.ConversationID, q.IdempotencyKey)
		return map[string]bool{"cleaned": err == nil}, err
	case "context.fork":
		return s.Fork(ctx, q.WorkspaceID, q.Value)
	case "context.import":
		return s.Import(ctx, q.WorkspaceID, q.Value)
	default:
		return nil, ErrInvalid
	}
}

func (s *Store) Import(ctx context.Context, ws string, value json.RawMessage) (api.Conversation, error) {
	c, msgs, err := s.decodeImportRequest(ws, value)
	if err != nil {
		return c, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer func() { _ = tx.Rollback() }()
	if existing, lookupErr := s.conversation(ctx, tx, ws, c.ID); lookupErr == nil {
		return existing, nil
	} else if !errors.Is(lookupErr, ErrNotFound) {
		return c, lookupErr
	}
	if err = s.prepareImportProject(ctx, tx, ws, &c); err != nil {
		return c, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, c.ID, ws, encode(c)); err != nil {
		return c, ErrConflict
	}
	if err = s.insertDiscussion(ctx, tx, c); err != nil {
		return c, err
	}
	if err = insertImportedMessages(ctx, tx, c.ID, msgs); err != nil {
		return c, err
	}
	return c, tx.Commit()
}

func (s *Store) decodeImportRequest(ws string, value json.RawMessage) (api.Conversation, []api.Message, error) {
	var q struct {
		Conversation api.Conversation
		Messages     []api.Message
	}
	if json.Unmarshal(value, &q) != nil {
		return q.Conversation, nil, ErrInvalid
	}
	c := q.Conversation
	clearDerivedConversationFields(&c)
	if c.Type != "agent_session" || c.UserID != s.owner || c.WorkspaceID != ws || !validID(c.ID) || c.ThreadID != "" || len(q.Messages) == 0 {
		return c, nil, ErrInvalid
	}
	return c, q.Messages, nil
}

func (s *Store) prepareImportProject(ctx context.Context, tx *sql.Tx, ws string, c *api.Conversation) error {
	if c.ProjectID == "" {
		return nil
	}
	if _, err := s.project(ctx, tx, ws, c.ProjectID, false); err != nil {
		return err
	}
	c.ProjectRole = "discussion"
	return nil
}

func insertImportedMessages(ctx context.Context, tx *sql.Tx, convID string, msgs []api.Message) error {
	for i, m := range msgs {
		if m.ConversationID != convID || !validID(m.ID) {
			return ErrInvalid
		}
		m.Ordinal = int64(i + 1)
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?)`, m.ID, convID, encode(m), m.Ordinal); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) EditQueued(ctx context.Context, ws, conv, id, text string, revision uint64) (api.Turn, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 32<<10 {
		return api.Turn{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Turn{}, err
	}
	defer tx.Rollback()
	if err = s.writableThread(ctx, tx, ws, conv); err != nil {
		return api.Turn{}, err
	}
	t, err := s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return t, err
	}
	if t.Status != "queued" || t.Revision != revision || t.RetrySourceTurnID != "" {
		return t, ErrConflict
	}
	var role string
	if err = tx.QueryRowContext(ctx, `SELECT json_extract(document,'$.role') FROM messages WHERE id=?`, t.MessageID).Scan(&role); err != nil {
		return t, err
	}
	if role != "user" {
		return t, ErrConflict
	}
	t.Text = text
	t.Revision++
	t.UpdatedAt = time.Now().UTC()
	if _, err = tx.ExecContext(ctx, `UPDATE messages SET document=json_set(document,'$.text',?) WHERE id=?`, text, t.MessageID); err != nil {
		return t, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(t), id); err != nil {
		return t, err
	}
	return t, tx.Commit()
}
