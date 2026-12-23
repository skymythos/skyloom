package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

// FinalizeCollaboration 将主角色最终续接结果更新到原回复；不创建人类 Turn 或推理。
func (s *Store) FinalizeCollaboration(ctx context.Context, ws, conv string, q api.CollaborationFinalization) error {
	if !validID(q.RootID) || !validID(q.TurnID) || !validID(q.SessionID) || !validID(q.InvocationID) {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c, err := s.conversation(ctx, tx, ws, conv)
	if err != nil {
		return err
	}
	key := "auto-final:" + q.RootID
	var prior string
	err = tx.QueryRowContext(ctx, `SELECT digest FROM commands WHERE workspace=? AND key=?`, ws, key).Scan(&prior)
	fingerprint := digest([]any{conv, q})
	if err == nil {
		if prior != fingerprint {
			return ErrConflict
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	memberRaw, member, err := s.readMember(ctx, tx, "member", q.SessionID)
	if err != nil {
		return err
	}
	if member.UserID != s.owner || member.WorkspaceID != ws || member.ConversationID != conv || member.Status != "ready" {
		return ErrForbidden
	}
	var result struct {
		LastInvocationID, LastOutput string
		LastContent                  []contentv1.Part `json:"lastContent"`
		TurnID                       string           `json:"_invocationTurnId"`
	}
	if json.Unmarshal(memberRaw, &result) != nil || result.LastInvocationID != q.InvocationID || result.TurnID != q.TurnID {
		return ErrConflict
	}
	var turnRaw, sourceRaw, replyRaw []byte
	if err = tx.QueryRowContext(ctx, `SELECT t.document,m.document FROM turns t JOIN messages m ON m.id=json_extract(t.document,'$.messageId') WHERE t.id=? AND t.conversation=?`, q.TurnID, conv).Scan(&turnRaw, &sourceRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var turn api.Turn
	var source, reply api.Message
	if json.Unmarshal(turnRaw, &turn) != nil || json.Unmarshal(sourceRaw, &source) != nil {
		return ErrInvalid
	}
	if turn.UserID != s.owner || turn.WorkspaceID != ws || turn.Status != "succeeded" || source.Role != "user" || source.Action != "role_agent_dispatch" || source.Recipient == nil || source.Recipient.SessionID != q.SessionID {
		return ErrForbidden
	}
	if c.ContextStartAt != nil && turn.CreatedAt.Before(*c.ContextStartAt) {
		return ErrForbidden
	}
	if err = tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, q.TurnID+"-reply", conv).Scan(&replyRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if json.Unmarshal(replyRaw, &reply) != nil || reply.Sender == nil || reply.Sender.SessionID != q.SessionID {
		return ErrForbidden
	}
	now := time.Now().UTC()
	reply.Text = result.LastOutput
	reply.Content = textContent(result.LastOutput)
	if result.LastContent != nil {
		reply.Content = chatcontent.Clone(result.LastContent)
		reply.Text = chatcontent.Text(reply.Content)
	}
	reply.DeliveredAt = &now
	var ordinal int64
	if err = tx.QueryRowContext(ctx, `SELECT ordinal FROM messages WHERE id=? AND conversation=?`, reply.ID, conv).Scan(&ordinal); err != nil {
		return err
	}
	if err = writeMessageUpdate(ctx, tx, &turn, reply, ordinal, now); err != nil {
		return err
	}
	turn.Revision++
	turn.NextEventSequence++
	turn.UpdatedAt = now
	turn.CompletedAt = &now
	if _, err = appendEvent(ctx, tx, conv, api.Event{TurnID: turn.ID, Sequence: turn.NextEventSequence - 1, Type: "collaboration.completed", Data: encode(map[string]string{"rootId": q.RootID, "invocationId": q.InvocationID, "sessionId": q.SessionID}), OccurredAt: now}); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(turn), turn.ID); err != nil {
		return err
	}
	c.UpdatedAt = now
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(c), conv); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO commands(workspace,key,digest,response) VALUES(?,?,?,'{}')`, ws, key, fingerprint); err != nil {
		return err
	}
	return tx.Commit()
}
