package conversationpg

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// PostgresStore 基于控制面 PostgreSQL 与 S3 BlobSink 实现多副本一致的对话权威存储。
type PostgresStore struct {
	pool  *pgxpool.Pool
	blobs transcriptstore.BlobSink
}

// NewPostgresStore 使用控制面 PG 连接池和 S3 BlobSink 构造对话权威存储。
func NewPostgresStore(pool *pgxpool.Pool, blobs transcriptstore.BlobSink) *PostgresStore {
	return &PostgresStore{pool: pool, blobs: blobs}
}

// Pool 返回底层 PG 连接池，供多副本 SSE 订阅方建立 LISTEN 通道。
func (s *PostgresStore) Pool() *pgxpool.Pool {
	if s == nil {
		return nil
	}
	return s.pool
}

// Migrate 按字典序幂等执行全部 agentconversation PG 表结构迁移。
func (s *PostgresStore) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		rawSQL, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, string(rawSQL)); err != nil {
			return err
		}
	}
	return nil
}

// UpsertConversation 幂等写入会话记录。
func (s *PostgresStore) UpsertConversation(ctx context.Context, conv Conversation) error {
	if strings.TrimSpace(conv.UserID) == "" || strings.TrimSpace(conv.ID) == "" {
		return ErrInvalid
	}
	const stmt = `
INSERT INTO ac_conversations (user_id, workspace_id, id, document, deleted, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id, id)
DO UPDATE SET document = EXCLUDED.document, deleted = EXCLUDED.deleted, updated_at = EXCLUDED.updated_at`
	_, err := s.pool.Exec(ctx, stmt, conv.UserID, conv.WorkspaceID, conv.ID, nonEmptyJSON(conv.Document), conv.Deleted, utcOrNow(conv.UpdatedAt))
	return err
}

// GetConversation 按用户与会话 ID 读取单条记录。
func (s *PostgresStore) GetConversation(ctx context.Context, userID, conversationID string) (Conversation, error) {
	const stmt = `SELECT user_id, workspace_id, id, document, deleted, updated_at FROM ac_conversations WHERE user_id = $1 AND id = $2`
	var conv Conversation
	err := s.pool.QueryRow(ctx, stmt, userID, conversationID).Scan(&conv.UserID, &conv.WorkspaceID, &conv.ID, &conv.Document, &conv.Deleted, &conv.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	return conv, err
}

// ListConversations 按更新时间倒序列出用户在目标工作区的未删除会话。
func (s *PostgresStore) ListConversations(ctx context.Context, userID, workspaceID string) ([]Conversation, error) {
	const stmt = `
SELECT user_id, workspace_id, id, document, deleted, updated_at
FROM ac_conversations
WHERE user_id = $1 AND workspace_id = $2 AND deleted = FALSE
ORDER BY updated_at DESC`
	rows, err := s.pool.Query(ctx, stmt, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Conversation
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.UserID, &c.WorkspaceID, &c.ID, &c.Document, &c.Deleted, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertMessage 写入消息并在正文超过 64 KiB 时自动卸载至 S3。
func (s *PostgresStore) UpsertMessage(ctx context.Context, msg Message) error {
	inline, blobKey, err := offloadLargeJSON(ctx, s.blobs, msg.UserID, "messages", msg.ID, msg.Document)
	if err != nil {
		return err
	}
	const stmt = `
INSERT INTO ac_messages (user_id, id, conversation_id, ordinal, document, blob_key, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, id)
DO UPDATE SET ordinal = EXCLUDED.ordinal, document = EXCLUDED.document, blob_key = EXCLUDED.blob_key`
	_, err = s.pool.Exec(ctx, stmt, msg.UserID, msg.ID, msg.ConversationID, msg.Ordinal, inline, blobKey, utcOrNow(msg.CreatedAt))
	return err
}

// ListMessages 按序号升序读取消息并自动回水 S3 大正文。
func (s *PostgresStore) ListMessages(ctx context.Context, userID, conversationID string) ([]Message, error) {
	const stmt = `
SELECT user_id, id, conversation_id, ordinal, document, blob_key, created_at
FROM ac_messages WHERE user_id = $1 AND conversation_id = $2 ORDER BY ordinal ASC`
	rows, err := s.pool.Query(ctx, stmt, userID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.UserID, &m.ID, &m.ConversationID, &m.Ordinal, &m.Document, &m.BlobKey, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Document, err = hydrateLargeJSON(ctx, s.blobs, out[i].Document, out[i].BlobKey); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AdmitTurn 在事务内对会话行加 FOR UPDATE 锁，保证多副本控制面下同一会话最多存在一个活跃轮次。
func (s *PostgresStore) AdmitTurn(ctx context.Context, turn Turn) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedID string
	if err := tx.QueryRow(ctx, `SELECT id FROM ac_conversations WHERE user_id = $1 AND id = $2 FOR UPDATE`, turn.UserID, turn.ConversationID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var activeCount int
	if err := tx.QueryRow(ctx, `
SELECT COUNT(*) FROM ac_turns
WHERE user_id = $1 AND conversation_id = $2 AND id <> $3
  AND status IN ('queued','running','waiting','waiting_permission','waiting_question')`,
		turn.UserID, turn.ConversationID, turn.ID).Scan(&activeCount); err != nil {
		return err
	}
	if activeCount > 0 {
		return ErrTurnActive
	}
	const upsert = `
INSERT INTO ac_turns (user_id, id, conversation_id, workspace_id, status, document, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, id)
DO UPDATE SET status = EXCLUDED.status, document = EXCLUDED.document, updated_at = EXCLUDED.updated_at`
	if _, err := tx.Exec(ctx, upsert, turn.UserID, turn.ID, turn.ConversationID, turn.WorkspaceID, turn.Status, nonEmptyJSON(turn.Document), utcOrNow(turn.UpdatedAt)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpsertTurn 幂等写入或更新轮次记录。
func (s *PostgresStore) UpsertTurn(ctx context.Context, turn Turn) error {
	const stmt = `
INSERT INTO ac_turns (user_id, id, conversation_id, workspace_id, status, document, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, id)
DO UPDATE SET status = EXCLUDED.status, document = EXCLUDED.document, updated_at = EXCLUDED.updated_at`
	_, err := s.pool.Exec(ctx, stmt, turn.UserID, turn.ID, turn.ConversationID, turn.WorkspaceID, turn.Status, nonEmptyJSON(turn.Document), utcOrNow(turn.UpdatedAt))
	return err
}

// ListTurns 列出目标会话的全部轮次记录。
func (s *PostgresStore) ListTurns(ctx context.Context, userID, conversationID string) ([]Turn, error) {
	const stmt = `SELECT user_id, id, conversation_id, workspace_id, status, document, updated_at FROM ac_turns WHERE user_id = $1 AND conversation_id = $2 ORDER BY id ASC`
	return queryMappedRows(ctx, s.pool, stmt, []any{userID, conversationID}, func(rows pgx.Rows) (Turn, error) {
		var t Turn
		err := rows.Scan(&t.UserID, &t.ID, &t.ConversationID, &t.WorkspaceID, &t.Status, &t.Document, &t.UpdatedAt)
		return t, err
	})
}

// AppendEvent 追加流式事件并通过 pg_notify 通知其他控制面副本。
func (s *PostgresStore) AppendEvent(ctx context.Context, ev Event) error {
	inline, blobKey, err := offloadLargeJSON(ctx, s.blobs, ev.UserID, "events", ev.ID, ev.Payload)
	if err != nil {
		return err
	}
	const stmt = `
INSERT INTO ac_events (user_id, id, conversation_id, turn_id, seq, kind, payload, blob_key, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id, id) DO NOTHING`
	if _, err := s.pool.Exec(ctx, stmt, ev.UserID, ev.ID, ev.ConversationID, ev.TurnID, ev.Seq, ev.Kind, inline, blobKey, utcOrNow(ev.CreatedAt)); err != nil {
		return err
	}
	notifyPayload, _ := json.Marshal(map[string]any{"user_id": ev.UserID, "conversation_id": ev.ConversationID, "seq": ev.Seq})
	_, _ = s.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, EventNotifyChannel, string(notifyPayload))
	return nil
}

// AppendEventSequenced 在事务内对会话行加锁分配单调递增 seq，追加事件并广播 pg_notify。
func (s *PostgresStore) AppendEventSequenced(ctx context.Context, ev Event) (Event, error) {
	inline, blobKey, err := offloadLargeJSON(ctx, s.blobs, ev.UserID, "events", ev.ID, ev.Payload)
	if err != nil {
		return Event{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Event{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedID string
	if err := tx.QueryRow(ctx, `SELECT id FROM ac_conversations WHERE user_id = $1 AND id = $2 FOR UPDATE`, ev.UserID, ev.ConversationID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Event{}, ErrNotFound
		}
		return Event{}, err
	}
	if ev.Seq <= 0 {
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM ac_events WHERE user_id = $1 AND conversation_id = $2`, ev.UserID, ev.ConversationID).Scan(&ev.Seq); err != nil {
			return Event{}, err
		}
	}
	ev.CreatedAt = utcOrNow(ev.CreatedAt)
	const stmt = `
INSERT INTO ac_events (user_id, id, conversation_id, turn_id, seq, kind, payload, blob_key, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id, id) DO NOTHING`
	if _, err := tx.Exec(ctx, stmt, ev.UserID, ev.ID, ev.ConversationID, ev.TurnID, ev.Seq, ev.Kind, inline, blobKey, ev.CreatedAt); err != nil {
		return Event{}, err
	}
	notifyPayload, _ := json.Marshal(map[string]any{"user_id": ev.UserID, "conversation_id": ev.ConversationID, "seq": ev.Seq})
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, EventNotifyChannel, string(notifyPayload)); err != nil {
		return Event{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// UpsertAuxiliary 幂等写入会话附属记录。
func (s *PostgresStore) UpsertAuxiliary(ctx context.Context, rec AuxiliaryRecord) error {
	if strings.TrimSpace(rec.UserID) == "" || strings.TrimSpace(rec.TableKind) == "" || strings.TrimSpace(rec.RecordID) == "" {
		return ErrInvalid
	}
	const stmt = `
INSERT INTO ac_auxiliary_records (user_id, workspace_id, table_kind, record_id, parent_id, document, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, table_kind, record_id)
DO UPDATE SET workspace_id = EXCLUDED.workspace_id, parent_id = EXCLUDED.parent_id, document = EXCLUDED.document, updated_at = EXCLUDED.updated_at`
	_, err := s.pool.Exec(ctx, stmt, rec.UserID, rec.WorkspaceID, rec.TableKind, rec.RecordID, rec.ParentID, nonEmptyJSON(rec.Document), utcOrNow(rec.UpdatedAt))
	return err
}

// GetAuxiliary 读取单条会话附属记录。
func (s *PostgresStore) GetAuxiliary(ctx context.Context, userID, tableKind, recordID string) (AuxiliaryRecord, error) {
	const stmt = `
SELECT user_id, workspace_id, table_kind, record_id, parent_id, document, updated_at
FROM ac_auxiliary_records WHERE user_id = $1 AND table_kind = $2 AND record_id = $3`
	var rec AuxiliaryRecord
	err := s.pool.QueryRow(ctx, stmt, userID, tableKind, recordID).Scan(&rec.UserID, &rec.WorkspaceID, &rec.TableKind, &rec.RecordID, &rec.ParentID, &rec.Document, &rec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AuxiliaryRecord{}, ErrNotFound
	}
	return rec, err
}

// ListAuxiliaryByParent 列出指定父对象下的全部会话附属记录。
func (s *PostgresStore) ListAuxiliaryByParent(ctx context.Context, userID, tableKind, parentID string) ([]AuxiliaryRecord, error) {
	const stmt = `
SELECT user_id, workspace_id, table_kind, record_id, parent_id, document, updated_at
FROM ac_auxiliary_records WHERE user_id = $1 AND table_kind = $2 AND parent_id = $3 ORDER BY updated_at ASC, record_id ASC`
	return queryMappedRows(ctx, s.pool, stmt, []any{userID, tableKind, parentID}, func(rows pgx.Rows) (AuxiliaryRecord, error) {
		var rec AuxiliaryRecord
		err := rows.Scan(&rec.UserID, &rec.WorkspaceID, &rec.TableKind, &rec.RecordID, &rec.ParentID, &rec.Document, &rec.UpdatedAt)
		return rec, err
	})
}

// ListEvents 按 seq 增量读取会话事件并回水大载荷。
func (s *PostgresStore) ListEvents(ctx context.Context, userID, conversationID string, afterSeq int64) ([]Event, error) {
	const stmt = `
SELECT user_id, id, conversation_id, turn_id, seq, kind, payload, blob_key, created_at
FROM ac_events WHERE user_id = $1 AND conversation_id = $2 AND seq > $3 ORDER BY seq ASC`
	rows, err := s.pool.Query(ctx, stmt, userID, conversationID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var ev Event
		if err := rows.Scan(&ev.UserID, &ev.ID, &ev.ConversationID, &ev.TurnID, &ev.Seq, &ev.Kind, &ev.Payload, &ev.BlobKey, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Payload, err = hydrateLargeJSON(ctx, s.blobs, out[i].Payload, out[i].BlobKey); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UpsertProject 幂等写入工作区项目记录。
func (s *PostgresStore) UpsertProject(ctx context.Context, p Project) error {
	const stmt = `
INSERT INTO ac_projects (user_id, workspace_id, id, document, archived, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id, id)
DO UPDATE SET document = EXCLUDED.document, archived = EXCLUDED.archived, updated_at = EXCLUDED.updated_at`
	_, err := s.pool.Exec(ctx, stmt, p.UserID, p.WorkspaceID, p.ID, nonEmptyJSON(p.Document), p.Archived, utcOrNow(p.UpdatedAt))
	return err
}

// UpsertProjectThread 幂等写入工作台内 git worktree 项目线程元数据。
func (s *PostgresStore) UpsertProjectThread(ctx context.Context, th ProjectThread) error {
	const stmt = `
INSERT INTO ac_project_threads (user_id, workspace_id, id, project_id, worktree_branch, document, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, id)
DO UPDATE SET worktree_branch = EXCLUDED.worktree_branch, document = EXCLUDED.document, updated_at = EXCLUDED.updated_at`
	_, err := s.pool.Exec(ctx, stmt, th.UserID, th.WorkspaceID, th.ID, th.ProjectID, th.WorktreeBranch, nonEmptyJSON(th.Document), utcOrNow(th.UpdatedAt))
	return err
}

// ListProjectThreads 列出指定项目的全部线程记录。
func (s *PostgresStore) ListProjectThreads(ctx context.Context, userID, projectID string) ([]ProjectThread, error) {
	const stmt = `SELECT user_id, workspace_id, id, project_id, worktree_branch, document, updated_at FROM ac_project_threads WHERE user_id = $1 AND project_id = $2 ORDER BY id ASC`
	return queryMappedRows(ctx, s.pool, stmt, []any{userID, projectID}, func(rows pgx.Rows) (ProjectThread, error) {
		var th ProjectThread
		err := rows.Scan(&th.UserID, &th.WorkspaceID, &th.ID, &th.ProjectID, &th.WorktreeBranch, &th.Document, &th.UpdatedAt)
		return th, err
	})
}

func queryMappedRows[T any](ctx context.Context, pool *pgxpool.Pool, stmt string, args []any, scan func(pgx.Rows) (T, error)) ([]T, error) {
	rows, err := pool.Query(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpsertGroupProjection 幂等写入群聊上下文投影。
func (s *PostgresStore) UpsertGroupProjection(ctx context.Context, gp GroupProjection) error {
	const stmt = `
INSERT INTO ac_group_projections (user_id, consumer_id, group_id, topic_id, generation, revision, applied_seq, snapshot_json, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id, consumer_id, group_id, topic_id)
DO UPDATE SET generation = EXCLUDED.generation, revision = EXCLUDED.revision, applied_seq = EXCLUDED.applied_seq, snapshot_json = EXCLUDED.snapshot_json, updated_at = EXCLUDED.updated_at`
	_, err := s.pool.Exec(ctx, stmt, gp.UserID, gp.ConsumerID, gp.GroupID, gp.TopicID, gp.Generation, gp.Revision, gp.AppliedSeq, nonEmptyJSON(gp.SnapshotJSON), utcOrNow(gp.UpdatedAt))
	return err
}

// UpsertArchivedMetadata 幂等写入会话归档记录。
func (s *PostgresStore) UpsertArchivedMetadata(ctx context.Context, am ArchivedMetadata) error {
	const stmt = `
INSERT INTO ac_session_metadata_archive (user_id, kind, identity, payload, archived_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, kind, identity)
DO UPDATE SET payload = EXCLUDED.payload, archived_at = EXCLUDED.archived_at`
	_, err := s.pool.Exec(ctx, stmt, am.UserID, am.Kind, am.Identity, nonEmptyJSON(am.Payload), utcOrNow(am.ArchivedAt))
	return err
}

// GetCutover 查询工作区从 SQLite 切流至 PG 的当前状态。
func (s *PostgresStore) GetCutover(ctx context.Context, userID, workspaceID string) (CutoverRecord, bool, error) {
	const stmt = `SELECT user_id, workspace_id, generation, source_sqlite_sha256, cutover_state, migrated_at, updated_at FROM ac_cutover_state WHERE user_id = $1 AND workspace_id = $2`
	var rec CutoverRecord
	var state string
	err := s.pool.QueryRow(ctx, stmt, userID, workspaceID).Scan(&rec.UserID, &rec.WorkspaceID, &rec.Generation, &rec.SourceSHA256, &state, &rec.MigratedAt, &rec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return CutoverRecord{}, false, nil
	}
	if err != nil {
		return CutoverRecord{}, false, err
	}
	rec.State = CutoverState(state)
	return rec, true, nil
}

// SaveCutover 写入或推进工作区的离线切流状态。
func (s *PostgresStore) SaveCutover(ctx context.Context, rec CutoverRecord) error {
	const stmt = `
INSERT INTO ac_cutover_state (user_id, workspace_id, generation, source_sqlite_sha256, cutover_state, migrated_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (user_id, workspace_id)
DO UPDATE SET generation = EXCLUDED.generation, source_sqlite_sha256 = EXCLUDED.source_sqlite_sha256, cutover_state = EXCLUDED.cutover_state, migrated_at = EXCLUDED.migrated_at, updated_at = EXCLUDED.updated_at`
	_, err := s.pool.Exec(ctx, stmt, rec.UserID, rec.WorkspaceID, rec.Generation, rec.SourceSHA256, string(rec.State), rec.MigratedAt, utcOrNow(rec.UpdatedAt))
	return err
}

func nonEmptyJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return raw
}

func utcOrNow(ts time.Time) time.Time {
	if ts.IsZero() {
		return time.Now().UTC()
	}
	return ts.UTC()
}
