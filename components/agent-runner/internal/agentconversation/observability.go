package agentconversation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

const observabilitySchema = 1

// outbox 只保存 Turn 引用与版本。触发器与权威事实同事务提交，重启和漏轮询均可重放。
var observabilityDDL = []string{
	`CREATE TABLE IF NOT EXISTS observability_outbox (
		turn TEXT PRIMARY KEY REFERENCES turns(id),
		revision INTEGER NOT NULL DEFAULT 1,
		acked_revision INTEGER NOT NULL DEFAULT 0,
		polled_at INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TRIGGER IF NOT EXISTS observability_turn_insert AFTER INSERT ON turns BEGIN
		INSERT INTO observability_outbox(turn) VALUES(NEW.id) ON CONFLICT(turn) DO UPDATE SET revision=revision+1;
	END`,
	`CREATE TRIGGER IF NOT EXISTS observability_turn_status AFTER UPDATE ON turns
		WHEN NEW.status<>OLD.status OR json_extract(NEW.document,'$.completedAt') IS NOT json_extract(OLD.document,'$.completedAt')
			OR json_extract(NEW.document,'$.stoppedAt') IS NOT json_extract(OLD.document,'$.stoppedAt')
	BEGIN
		INSERT INTO observability_outbox(turn) VALUES(NEW.id) ON CONFLICT(turn) DO UPDATE SET revision=revision+1;
	END`,
	`CREATE TRIGGER IF NOT EXISTS observability_turn_event AFTER INSERT ON events
		WHEN json_valid(NEW.document) AND json_extract(NEW.document,'$.type')='agent.acp'
			AND json_extract(NEW.document,'$.data.kind') IN ('usage','tool')
	BEGIN
		INSERT INTO observability_outbox(turn) VALUES(NEW.turn) ON CONFLICT(turn) DO UPDATE SET revision=revision+1;
	END`,
	`CREATE TRIGGER IF NOT EXISTS observability_conversation_deleted AFTER UPDATE OF deleted ON conversations
		WHEN NEW.deleted<>OLD.deleted
	BEGIN
		UPDATE observability_outbox SET revision=revision+1
		WHERE turn IN (SELECT id FROM turns WHERE conversation=NEW.id);
	END`,
}

func (s *Store) initObservability(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range observabilityDDL {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	// 旧库迁移先补所有已有 Turn；只补缺失引用，不能重置已确认版本。
	if _, err = tx.ExecContext(ctx, `INSERT INTO observability_outbox(turn) SELECT id FROM turns WHERE true ON CONFLICT(turn) DO NOTHING`); err != nil {
		return err
	}
	var epoch string
	err = tx.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key='observability_source_epoch'`).Scan(&epoch)
	if errors.Is(err, sql.ErrNoRows) {
		var seed [16]byte
		if _, err = rand.Read(seed[:]); err != nil {
			return err
		}
		epoch = hex.EncodeToString(seed[:])
		_, err = tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES('observability_source_epoch',?)`, epoch)
	}
	if err != nil || epoch == "" {
		return errors.Join(err, ErrInvalid)
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.sourceEpoch = epoch
	return nil
}

// PendingObservability 在一个 SQLite 事务内读取最多 20 个待确认版本并推进轮询水位。
// 例如 N 被轮询而未确认时，其他待处理 Turn 下轮有机会先返回。
func (s *Store) PendingObservability(ctx context.Context) ([]api.ObservabilitySnapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	refs, err := pendingObservabilityRefs(ctx, tx)
	if err != nil {
		return nil, err
	}
	result := make([]api.ObservabilitySnapshot, 0, len(refs))
	for _, ref := range refs {
		value, readErr := s.observabilitySnapshot(ctx, tx, ref)
		if readErr != nil {
			return nil, readErr
		}
		result = append(result, value)
	}
	if err = markObservabilityPolled(ctx, tx, refs); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

type observabilityRef struct {
	turn     string
	revision uint64
}

func pendingObservabilityRefs(ctx context.Context, tx *sql.Tx) ([]observabilityRef, error) {
	rows, err := tx.QueryContext(ctx, `SELECT o.turn,o.revision FROM observability_outbox o
		JOIN turns t ON t.id=o.turn JOIN conversations c ON c.id=t.conversation
		WHERE o.revision>o.acked_revision
		ORDER BY o.polled_at,o.rowid LIMIT 20`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	refs := []observabilityRef{}
	for rows.Next() {
		var ref observabilityRef
		if err = rows.Scan(&ref.turn, &ref.revision); err != nil {
			break
		}
		refs = append(refs, ref)
	}
	if err == nil {
		err = rows.Err()
	}
	return refs, err
}

func markObservabilityPolled(ctx context.Context, tx *sql.Tx, refs []observabilityRef) error {
	if len(refs) == 0 {
		return nil
	}
	var next int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(polled_at),0)+1 FROM observability_outbox`).Scan(&next); err != nil {
		return err
	}
	for _, ref := range refs {
		if _, err := tx.ExecContext(ctx, `UPDATE observability_outbox SET polled_at=? WHERE turn=?`, next, ref.turn); err != nil {
			return err
		}
	}
	return nil
}

// AckObservability 确认当前 owner/scope/epoch 对应的不超过现存版本的水位；N 的 ack 不会覆盖 N+1。
func (s *Store) AckObservability(ctx context.Context, ws, conv, turn string, ack api.ObservabilityAck) error {
	if !validID(ws) || !validID(conv) || !validID(turn) || ack.Revision == 0 || ack.SourceEpoch == "" {
		return ErrInvalid
	}
	if ack.SourceEpoch != s.sourceEpoch {
		return ErrConflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = checkObservabilityAck(ctx, tx, ws, conv, turn, ack.Revision); err != nil {
		return err
	}
	return tx.Commit()
}

func checkObservabilityAck(ctx context.Context, tx *sql.Tx, ws, conv, turn string, ackRevision uint64) error {
	var revision, acknowledged uint64
	err := tx.QueryRowContext(ctx, `SELECT o.revision,o.acked_revision FROM observability_outbox o
		JOIN turns t ON t.id=o.turn JOIN conversations c ON c.id=t.conversation
		WHERE o.turn=? AND t.conversation=? AND c.workspace=?`, turn, conv, ws).Scan(&revision, &acknowledged)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if ackRevision > revision {
		return ErrConflict
	}
	if ackRevision > acknowledged {
		if _, err = tx.ExecContext(ctx, `UPDATE observability_outbox SET acked_revision=? WHERE turn=? AND acked_revision<?`, ackRevision, turn, ackRevision); err != nil {
			return err
		}
	}
	return nil
}

// ObservabilityBinding 在明确 workspace+conversation 范围内读取含软删行的最小归属信息。
// 普通 Binding/Locate 仍拒绝软删会话；例如删除后的正确范围返回 Deleted=true，错误 workspace 返回 not_found。
func (s *Store) ObservabilityBinding(ctx context.Context, ws, conv string) (api.ObservabilityBinding, error) {
	if !validID(ws) || !validID(conv) {
		return api.ObservabilityBinding{}, ErrInvalid
	}
	var value api.ObservabilityBinding
	value.UserID = s.owner
	err := s.db.QueryRowContext(ctx, `SELECT workspace,id,json_extract(document,'$.type'),deleted
		FROM conversations WHERE workspace=? AND id=?`, ws, conv).
		Scan(&value.WorkspaceID, &value.ConversationID, &value.Type, &value.Deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return api.ObservabilityBinding{}, ErrNotFound
	}
	if err != nil {
		return api.ObservabilityBinding{}, err
	}
	return value, nil
}

func (s *Store) observabilitySnapshot(ctx context.Context, tx *sql.Tx, ref observabilityRef) (api.ObservabilitySnapshot, error) {
	var turnRaw, conversationRaw []byte
	var deleted bool
	err := tx.QueryRowContext(ctx, `SELECT t.document,c.document,c.deleted FROM turns t JOIN conversations c ON c.id=t.conversation WHERE t.id=?`, ref.turn).Scan(&turnRaw, &conversationRaw, &deleted)
	if err != nil {
		return api.ObservabilitySnapshot{}, err
	}
	var turn api.Turn
	var conversation api.Conversation
	if json.Unmarshal(turnRaw, &turn) != nil || json.Unmarshal(conversationRaw, &conversation) != nil {
		return api.ObservabilitySnapshot{}, ErrInvalid
	}
	result := api.ObservabilitySnapshot{SchemaVersion: observabilitySchema, SourceEpoch: s.sourceEpoch,
		Revision: ref.revision, WorkspaceID: conversation.WorkspaceID, ConversationID: conversation.ID,
		TurnID: turn.ID, RunID: api.ObservabilityRunID(conversation.WorkspaceID, turn.ID),
		RuntimeID: conversation.RuntimeID, Status: turn.Status, SourceDeleted: deleted,
		CreatedAt: turn.CreatedAt, EndedAt: turn.CompletedAt}
	// 运行中取消先提交业务终态，原生执行退出后才有真正的结束时刻。
	if turn.Status == "canceled" {
		result.EndedAt = turn.StoppedAt
	}
	var model struct {
		ProviderID, ModelID string
		Pricing             llmcost.Snapshot
	}
	if len(turn.Model) > 0 && json.Unmarshal(turn.Model, &model) != nil {
		return result, ErrInvalid
	}
	result.ProviderID, result.ModelID = model.ProviderID, model.ModelID
	if err = readObservabilityTiming(ctx, tx, &result); err != nil {
		return result, err
	}
	if err := fillObservabilityUsage(ctx, tx, &result, turn); err != nil {
		return result, err
	}
	return result, fillObservationFacts(ctx, tx, &result, turn, model.Pricing)
}

func readObservabilityTiming(ctx context.Context, tx *sql.Tx, value *api.ObservabilitySnapshot) error {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT json_extract(document,'$.occurredAt') FROM events
		WHERE turn=? AND json_extract(document,'$.type')='turn.running' ORDER BY sequence LIMIT 1`, value.TurnID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	value.StartedAt, err = time.Parse(time.RFC3339Nano, raw)
	return err
}

func fillObservabilityUsage(ctx context.Context, tx *sql.Tx, value *api.ObservabilitySnapshot, turn api.Turn) error {
	if err := validateObservabilityNativeData(ctx, tx, turn.ID); err != nil {
		return err
	}
	var cost api.RuntimeCost
	var tokens api.ProjectTokenUsage
	if err := accumulateTurnUsage(ctx, tx, turn, analyticsWindow{}, &cost, &tokens); err != nil {
		return err
	}
	finishCost(&cost)
	value.InputTokens, value.OutputTokens = tokens.InputTokens, tokens.OutputTokens
	value.ReasoningTokens = tokens.ReasoningTokens
	value.CacheReadTokens, value.CacheWriteTokens = tokens.CacheReadTokens, tokens.CacheWriteTokens
	value.UsageKnown = tokens.Status == "complete"
	value.CostKnown = cost.Status == "complete"
	if cost.KnownAmountUSD != nil {
		value.EstimatedCostUSD = *cost.KnownAmountUSD
	}
	return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
		SELECT DISTINCT json_extract(document,'$.data.toolId') AS id FROM events
		WHERE turn=? AND json_extract(document,'$.type')='agent.acp'
			AND json_extract(document,'$.data.kind')='tool' AND COALESCE(json_extract(document,'$.data.toolId'),'')<>''
	)`, turn.ID).Scan(&value.ToolCalls)
}

// 原生帧应为结构化元数据；坏 schema 不能被 usage 查询静默跳过并确认。
func validateObservabilityNativeData(ctx context.Context, tx *sql.Tx, turn string) error {
	var malformed int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE turn=? AND CASE
		WHEN json_valid(document) THEN json_extract(document,'$.type')='agent.acp'
			AND COALESCE(json_type(document,'$.data'),'')<>'object'
		ELSE 1 END`, turn).Scan(&malformed)
	if err != nil {
		return err
	}
	if malformed > 0 {
		return ErrInvalid
	}
	return nil
}
