package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/threadwait"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func receiptText(s string) string {
	return boundedReceiptText(s, "\n[回执摘要已截断；完整结果请通过 role_agent_members/status 或产物文件读取]")
}

func boundedReceiptText(s, suffix string) string {
	const limit = 3000
	if len(s) <= limit {
		return s
	}
	s = s[:limit]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + suffix
}

func (s *Store) recordCollaborationReceipt(ctx context.Context, tx *sql.Tx, old, next []byte) error {
	var before, after struct {
		ID, WorkspaceID, ConversationID, Status, LastInvocationID, LastInvocationTurnID, LastOutput, LastFailureCode string
		LocalTurn                                                                                                    string `json:"_invocationTurnId"`
		Agent                                                                                                        struct {
			DisplayName string `json:"displayName"`
		} `json:"agent"`
	}
	if json.Unmarshal(old, &before) != nil || json.Unmarshal(next, &after) != nil {
		return ErrInvalid
	}
	if (before.Status != "working" && before.Status != "input_required") || (after.Status != "ready" && after.Status != "failed" && after.Status != "input_required") {
		return nil
	}
	if after.LastInvocationID == "" || after.LastInvocationID != before.LastInvocationID {
		return ErrInvalid
	}
	source := after.LastInvocationTurnID
	if source == "" {
		source = after.LocalTurn
	}
	// 旧环境未记录委派来源时保留成员结果，不能猜测被唤醒的轮次。
	if source == "" {
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE id=? AND conversation=?`, source, after.ConversationID).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return ErrInvalid
	}
	id := "receipt-" + digest([]string{after.ID, after.LastInvocationID})
	r := api.CollaborationReceipt{ID: id, WorkspaceID: after.WorkspaceID, ConversationID: after.ConversationID, SessionID: after.ID, InvocationID: after.LastInvocationID, SourceTurnID: source, DisplayName: after.Agent.DisplayName, Status: after.Status, Text: receiptText(after.LastOutput), FailureCode: after.LastFailureCode, CreatedAt: time.Now().UTC()}
	_, err := tx.ExecContext(ctx, `INSERT INTO collaboration_receipts(id,conversation,document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING`, id, after.ConversationID, encode(r))
	if err != nil {
		return err
	}
	return threadwait.OnReceiptRecordedTx(ctx, tx, r)
}

func (s *Store) batchSourceTurns(ctx context.Context, tx *sql.Tx, c api.Conversation, batch api.CollaborationBatch) ([]api.Turn, error) {
	sources := make([]api.Turn, 0, len(batch.Receipts))
	for _, receipt := range batch.Receipts {
		source, err := s.turn(ctx, tx, c.WorkspaceID, c.ID, receipt.SourceTurnID)
		if err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, nil
}

func collaborationBatchRoot(sources []api.Turn) string {
	var root string
	for index, source := range sources {
		candidate := source.CollaborationRootTurnID
		if candidate == "" {
			candidate = source.ID
		}
		if index == 0 {
			root = candidate
			continue
		}
		if root != candidate {
			return ""
		}
	}
	return root
}

func collaborationThreadSource(generation uint64, sources []api.Turn) (string, string, bool) {
	if len(sources) == 0 {
		return "", "", false
	}
	first := sources[0]
	if first.ThreadSourceTurnID == "" || first.ExecutionGeneration != generation {
		return "", "", false
	}
	for _, source := range sources[1:] {
		if source.ExecutionGeneration != generation || source.ThreadSourceTurnID != first.ThreadSourceTurnID || source.ThreadSourceMessageID != first.ThreadSourceMessageID {
			return "", "", false
		}
	}
	return first.ThreadSourceTurnID, first.ThreadSourceMessageID, true
}

// collaborationIdle 在投递前与接纳事务内共用，关闭轮询与用户操作之间的竞态。
func (s *Store) collaborationIdle(ctx context.Context, tx *sql.Tx, conv string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE conversation=? AND status IN ('queued','running')`, conv).Scan(&n)
	if err != nil || n != 0 {
		return false, err
	}
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM events WHERE turn=(SELECT id FROM turns WHERE conversation=? ORDER BY ordinal DESC LIMIT 1) AND (json_extract(document,'$.type')='question.requested' OR (json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind') IN ('question','input_required')))`, conv).Scan(&n)
	if err != nil || n != 0 {
		return false, err
	}
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM collaboration WHERE conversation=? AND kind='recommendation' AND json_extract(document,'$.status')='pending'`, conv).Scan(&n)
	if err != nil || n != 0 {
		return false, err
	}
	// 动作提案需要用户确认，不能用回执绕过。
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM collaboration WHERE kind='proposal' AND conversation=? AND json_extract(document,'$.status')='pending'`, conv).Scan(&n)
	return n == 0, err
}

func (s *Store) receiptAllowed(ctx context.Context, tx *sql.Tx, c api.Conversation, r api.CollaborationReceipt) (bool, error) {
	allowed, err := s.projectReceiptAllowed(ctx, tx, c, r)
	if err != nil || !allowed {
		return false, err
	}
	var ordinal int64
	var b []byte
	err = tx.QueryRowContext(ctx, `SELECT ordinal,document FROM turns WHERE id=? AND conversation=?`, r.SourceTurnID, c.ID).Scan(&ordinal, &b)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var source api.Turn
	if json.Unmarshal(b, &source) != nil {
		return false, ErrInvalid
	}
	var barrier int64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT ordinal FROM collaboration_stops WHERE conversation=?),0)`, c.ID).Scan(&barrier)
	if err != nil {
		return false, err
	}
	return ordinal > barrier && (source.Status != "canceled" || source.MainInputStop) && (c.ContextStartAt == nil || !source.CreatedAt.Before(*c.ContextStartAt)), nil
}

func (s *Store) projectReceiptAllowed(ctx context.Context, tx *sql.Tx, c api.Conversation, r api.CollaborationReceipt) (bool, error) {
	if r.Kind != "project_thread" {
		return true, nil
	}
	th, err := s.thread(ctx, tx, c.WorkspaceID, r.SessionID)
	if err != nil {
		return false, err
	}
	if th.ExecutionGeneration != r.ExecutionGeneration || th.RequirementsRevision != r.RequirementsRevision || th.WorkItemID != r.WorkItemID {
		return false, nil
	}
	if r.Status == "attention_required" {
		return s.threadAttentionAllowed(ctx, tx, c, th, r)
	}
	return true, nil
}

// PendingCollaboration 从 owner 专属 SQLite 取出空闲会话的稳定批次。
// 批次不消耗回执，只有接纳新 Turn 的同一事务才标记 delivered。
func (s *Store) PendingCollaboration(ctx context.Context) ([]api.CollaborationBatch, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT c.document FROM conversations c JOIN collaboration_receipts r ON r.conversation=c.id WHERE c.deleted=0 AND r.disposition='pending' ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	var conversations []api.Conversation
	for rows.Next() {
		var b []byte
		var c api.Conversation
		if err = rows.Scan(&b); err != nil {
			rows.Close()
			return nil, err
		}
		if json.Unmarshal(b, &c) != nil {
			rows.Close()
			return nil, ErrInvalid
		}
		conversations = append(conversations, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := []api.CollaborationBatch{}
	for _, c := range conversations {
		if c.UserID != s.owner {
			return nil, ErrForbidden
		}
		idle, e := s.collaborationIdle(ctx, tx, c.ID)
		if e != nil {
			return nil, e
		}
		if !idle {
			continue
		}
		// 排除停止、清理上下文之前的回执；它们仍作为审计数据保存。
		rr, e := tx.QueryContext(ctx, `SELECT document FROM collaboration_receipts WHERE conversation=? AND disposition='pending' ORDER BY rowid`, c.ID)
		if e != nil {
			return nil, e
		}
		var receipts []api.CollaborationReceipt
		for rr.Next() {
			var b []byte
			var r api.CollaborationReceipt
			if e = rr.Scan(&b); e != nil {
				rr.Close()
				return nil, e
			}
			if json.Unmarshal(b, &r) != nil {
				rr.Close()
				return nil, ErrInvalid
			}
			receipts = append(receipts, r)
		}
		e = rr.Err()
		rr.Close()
		if e != nil {
			return nil, e
		}
		for _, r := range receipts {
			allowed, e := s.receiptAllowed(ctx, tx, c, r)
			if e != nil {
				return nil, e
			}
			if !allowed {
				if _, e = tx.ExecContext(ctx, `UPDATE collaboration_receipts SET disposition='suppressed' WHERE id=?`, r.ID); e != nil {
					return nil, e
				}
			}
		}
		if e = regroupSuppressedCollaboration(ctx, tx, c.ID); e != nil {
			return nil, e
		}
		if receipts, e = threadwait.FilterReadyReceiptsTx(ctx, tx, c.ID, receipts); e != nil {
			return nil, e
		}
		var saved []byte
		e = tx.QueryRowContext(ctx, `SELECT b.document FROM collaboration_batches b WHERE b.conversation=? AND b.turn='' AND EXISTS(SELECT 1 FROM collaboration_receipts r WHERE r.batch=b.id AND r.disposition='pending') ORDER BY b.rowid LIMIT 1`, c.ID).Scan(&saved)
		if e == nil {
			var b api.CollaborationBatch
			if json.Unmarshal(saved, &b) != nil {
				return nil, ErrInvalid
			}
			out = append(out, b)
			continue
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
		batch := api.CollaborationBatch{WorkspaceID: c.WorkspaceID, ConversationID: c.ID}
		ids := []string{}
		for _, r := range receipts {
			allowed, e := s.receiptAllowed(ctx, tx, c, r)
			if e != nil {
				return nil, e
			}
			if !allowed || !collaborationReceiptGroupMatches(batch, r) {
				continue
			}
			batch.Receipts = append(batch.Receipts, r)
			if len(batch.Prompt()) > 30<<10 {
				batch.Receipts = batch.Receipts[:len(batch.Receipts)-1]
				break
			}
			ids = append(ids, r.ID)
			if len(ids) == 3 {
				break
			} // 将 JSON 回执和控制文本保持在单条输入上限内。
		}
		if len(ids) == 0 {
			continue
		}
		batch.ID = "batch-" + digest(ids)
		if _, e = tx.ExecContext(ctx, `INSERT INTO collaboration_batches(id,conversation,document) VALUES(?,?,?)`, batch.ID, c.ID, encode(batch)); e != nil {
			return nil, e
		}
		for _, id := range ids {
			if _, e = tx.ExecContext(ctx, `UPDATE collaboration_receipts SET batch=? WHERE id=? AND disposition='pending'`, batch.ID, id); e != nil {
				return nil, e
			}
		}
		out = append(out, batch)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) consumeCollaborationBatch(ctx context.Context, tx *sql.Tx, c api.Conversation, id, turn, text string) error {
	idle, err := s.collaborationIdle(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	if !idle {
		return ErrActive
	}
	var saved []byte
	err = tx.QueryRowContext(ctx, `SELECT document FROM collaboration_batches WHERE id=? AND conversation=? AND turn=''`, id, c.ID).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	var b api.CollaborationBatch
	if json.Unmarshal(saved, &b) != nil || strings.TrimSpace(text) != b.Prompt() {
		return ErrInvalid
	}
	for _, r := range b.Receipts {
		allowed, e := s.receiptAllowed(ctx, tx, c, r)
		if e != nil {
			return e
		}
		if !allowed {
			return ErrConflict
		}
		result, e := tx.ExecContext(ctx, `UPDATE collaboration_receipts SET disposition='delivered' WHERE id=? AND batch=? AND disposition='pending'`, r.ID, id)
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return ErrConflict
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE collaboration_batches SET turn=? WHERE id=? AND turn=''`, turn, id)
	return err
}

// AcknowledgeCollaboration 只确认完全一致的现存批次，不接受正文或新的执行指令。
func (s *Store) AcknowledgeCollaboration(ctx context.Context, ws, conv string, ack api.CollaborationAcknowledgement) error {
	if !validID(ack.BatchID) || !validID(ack.ReceiverID) || len(ack.ReceiptIDs) == 0 || len(ack.ReceiptIDs) > 3 {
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
	var raw []byte
	var receiver string
	if err = tx.QueryRowContext(ctx, `SELECT document,turn FROM collaboration_batches WHERE id=? AND conversation=?`, ack.BatchID, conv).Scan(&raw, &receiver); err != nil {
		return err
	}
	var batch api.CollaborationBatch
	if json.Unmarshal(raw, &batch) != nil || batch.WorkspaceID != ws || batch.ConversationID != conv || len(batch.Receipts) != len(ack.ReceiptIDs) {
		return ErrConflict
	}
	if !sameCollaborationReceiptSet(batch.Receipts, ack.ReceiptIDs) {
		return ErrConflict
	}
	marker := "coordinator:" + ack.ReceiverID
	if receiver != "" {
		if receiver != marker {
			return ErrConflict
		}
		return tx.Commit()
	}
	if err = s.consumeCollaborationBatch(ctx, tx, c, ack.BatchID, marker, batch.Prompt()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) HasPendingCollaboration(ctx context.Context, ws, conv string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = s.conversation(ctx, tx, ws, conv); err != nil {
		return false, err
	}
	var pending bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration_receipts WHERE conversation=? AND disposition='pending')`, conv).Scan(&pending); err != nil {
		return false, err
	}
	return pending, tx.Commit()
}

func (s *Store) stopCollaboration(ctx context.Context, tx *sql.Tx, conv string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO collaboration_stops(conversation,ordinal) SELECT ?,COALESCE(MAX(ordinal),0) FROM turns WHERE conversation=? ON CONFLICT(conversation) DO UPDATE SET ordinal=MAX(ordinal,excluded.ordinal)`, conv, conv)
	return err
}
