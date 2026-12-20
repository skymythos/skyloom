package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// wakeIntakeStatus 表示个人沙箱冷态唤醒暂存项的状态。
type wakeIntakeStatus string

const (
	wakeIntakePending    wakeIntakeStatus = "pending"
	wakeIntakeHandingOff wakeIntakeStatus = "handing_off"
	wakeIntakeHandedOff  wakeIntakeStatus = "handed_off"
	wakeIntakeCanceled   wakeIntakeStatus = "canceled"
	wakeIntakeFailed     wakeIntakeStatus = "failed"
)

// wakeIntakeRecord 是控制面短期暂存的个人沙箱唤醒排队记录。
// 它只在沙箱未就绪窗口保存请求元数据，投递完成后尽快清理，绝不写入 workspace_chat_*。
type wakeIntakeRecord struct {
	ID                string            `json:"id"`
	UserID            string            `json:"userId"`
	WorkspaceID       string            `json:"workspaceId"`
	ConversationID    string            `json:"conversationId"`
	MessageID         string            `json:"messageId"`
	TurnID            string            `json:"turnId"`
	IdempotencyKey    string            `json:"idempotencyKey"`
	RequestSHA256     string            `json:"requestSha256"`
	IsNewConversation bool              `json:"isNewConversation"`
	IsMainInput       bool              `json:"isMainInput"`
	Status            wakeIntakeStatus  `json:"status"`
	Revision          uint64            `json:"revision"`
	AttemptCount      int               `json:"attemptCount"`
	NextAttemptAt     time.Time         `json:"nextAttemptAt"`
	FailureCode       string            `json:"failureCode,omitempty"`
	FailureMessage    string            `json:"failureMessage,omitempty"`
	ChannelBotName    string            `json:"channelBotName,omitempty"`
	Request           SubmitTurnRequest `json:"request"`
	Acceptance        Acceptance        `json:"acceptance"`
	CreatedAt         time.Time         `json:"createdAt"`
	UpdatedAt         time.Time         `json:"updatedAt"`
}

type wakeIntakeStorage interface {
	InsertIntake(context.Context, wakeIntakeRecord) (wakeIntakeRecord, error)
	FindIntakeByIdempotency(context.Context, string, string, string) (wakeIntakeRecord, error)
	ListConversationIntakes(context.Context, string, string, string) ([]wakeIntakeRecord, error)
	ListPendingNewConversations(context.Context, string, string) ([]Conversation, error)
	HasCachedOrIntakeConversation(context.Context, string, string, string) (Conversation, bool, bool, error)
	CancelPendingTurn(context.Context, string, string, string, string, uint64, time.Time) (Turn, Event, error)
	RecoverStaleHandingOff(context.Context, time.Time, time.Time) error
	ClaimNextPending(context.Context, time.Time) (wakeIntakeRecord, bool, error)
	MarkHandedOff(context.Context, string, time.Time) error
	ReschedulePending(context.Context, string, time.Time, int, string, time.Time) error
	MarkFailed(context.Context, string, string, string, time.Time) error
	FailConversationPending(context.Context, string, string, string, string, string, time.Time) error
	CleanupTerminal(context.Context, time.Time) error
	SaveCachedConversations(context.Context, string, string, []Conversation, time.Time) error
	UpsertCachedConversations(context.Context, string, string, []Conversation, time.Time) error
	RemoveCachedConversations(context.Context, string, string, []string, time.Time) error
	LoadCachedConversations(context.Context, string, string) ([]Conversation, bool, error)
	SaveCachedProjects(context.Context, string, string, json.RawMessage, time.Time) error
	UpsertCachedProject(context.Context, string, string, json.RawMessage, time.Time) error
	RemoveCachedProject(context.Context, string, string, string, time.Time) error
	LoadCachedProjects(context.Context, string, string) (json.RawMessage, bool, error)
	SaveCachedProjectThreads(context.Context, string, string, string, json.RawMessage, time.Time) error
	UpsertCachedProjectThread(context.Context, string, string, string, json.RawMessage, time.Time) error
	RenameCachedProjectThread(context.Context, string, string, string, string, string, time.Time) error
	LoadCachedProjectThreads(context.Context, string, string, string) (json.RawMessage, bool, error)
	RemoveCachedProjectThreads(context.Context, string, string, string, time.Time) error
}

// SandboxWakeStore 基于 PostgreSQL 管理个人沙箱唤醒暂存 Outbox 与轻量目录缓存。
type SandboxWakeStore struct {
	pool *pgxpool.Pool
}

// NewSandboxWakeStore 创建基于数据库连接池的唤醒暂存存储。
func NewSandboxWakeStore(pool *pgxpool.Pool) (*SandboxWakeStore, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &SandboxWakeStore{pool: pool}, nil
}

const wakeIntakeSelectColumns = `id, user_id, workspace_id, conversation_id, message_id, turn_id, idempotency_key,
	request_sha256, is_new_conversation, is_main_input, status, revision, attempt_count,
	next_attempt_at, failure_code, failure_message, channel_bot_name, request_json, preview_json, created_at, updated_at`

func scanWakeIntake(row scanner) (wakeIntakeRecord, error) {
	var record wakeIntakeRecord
	var status string
	var requestRaw, previewRaw []byte
	err := row.Scan(
		&record.ID, &record.UserID, &record.WorkspaceID, &record.ConversationID,
		&record.MessageID, &record.TurnID, &record.IdempotencyKey, &record.RequestSHA256,
		&record.IsNewConversation, &record.IsMainInput, &status, &record.Revision,
		&record.AttemptCount, &record.NextAttemptAt, &record.FailureCode, &record.FailureMessage,
		&record.ChannelBotName, &requestRaw, &previewRaw, &record.CreatedAt, &record.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return wakeIntakeRecord{}, ErrNotFound
		}
		return wakeIntakeRecord{}, err
	}
	record.Status = wakeIntakeStatus(status)
	record.ChannelBotName = CleanBotDisplayName(record.ChannelBotName)
	if err = json.Unmarshal(requestRaw, &record.Request); err != nil {
		return wakeIntakeRecord{}, err
	}
	if err = json.Unmarshal(previewRaw, &record.Acceptance); err != nil {
		return wakeIntakeRecord{}, err
	}
	return record, nil
}

// InsertIntake 幂等写入唤醒暂存记录；同幂等键摘要一致直接返回已有记录，摘要冲突返回 ErrIdempotencyConflict。
func (s *SandboxWakeStore) InsertIntake(ctx context.Context, record wakeIntakeRecord) (wakeIntakeRecord, error) {
	reqJSON, err := json.Marshal(record.Request)
	if err != nil {
		return wakeIntakeRecord{}, err
	}
	previewJSON, err := json.Marshal(record.Acceptance)
	if err != nil {
		return wakeIntakeRecord{}, err
	}
	channelBotName := CleanBotDisplayName(record.ChannelBotName)
	const query = `
INSERT INTO chat_sandbox_wake_intakes (
	id, user_id, workspace_id, conversation_id, message_id, turn_id,
	idempotency_key, request_sha256, is_new_conversation, is_main_input,
	status, revision, attempt_count, next_attempt_at, failure_code, failure_message,
	channel_bot_name, request_json, preview_json, created_at, updated_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
ON CONFLICT (user_id, workspace_id, idempotency_key) DO NOTHING
RETURNING ` + wakeIntakeSelectColumns
	inserted, err := scanWakeIntake(s.pool.QueryRow(ctx, query,
		record.ID, record.UserID, record.WorkspaceID, record.ConversationID, record.MessageID, record.TurnID,
		record.IdempotencyKey, record.RequestSHA256, record.IsNewConversation, record.IsMainInput,
		string(record.Status), record.Revision, record.AttemptCount, record.NextAttemptAt,
		record.FailureCode, record.FailureMessage, channelBotName, reqJSON, previewJSON, record.CreatedAt, record.UpdatedAt,
	))
	if err == nil {
		return inserted, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return wakeIntakeRecord{}, err
	}
	existing, findErr := s.FindIntakeByIdempotency(ctx, record.UserID, record.WorkspaceID, record.IdempotencyKey)
	if findErr != nil {
		return wakeIntakeRecord{}, findErr
	}
	if existing.RequestSHA256 != record.RequestSHA256 {
		return wakeIntakeRecord{}, ErrIdempotencyConflict
	}
	return existing, nil
}

// FindIntakeByIdempotency 按幂等键查询已登记的暂存项。
func (s *SandboxWakeStore) FindIntakeByIdempotency(ctx context.Context, userID, workspaceID, key string) (wakeIntakeRecord, error) {
	const query = `SELECT ` + wakeIntakeSelectColumns + ` FROM chat_sandbox_wake_intakes WHERE user_id=$1 AND workspace_id=$2 AND idempotency_key=$3`
	return scanWakeIntake(s.pool.QueryRow(ctx, query, userID, workspaceID, key))
}

// ListConversationIntakes 按创建时间升序返回指定会话的唤醒暂存记录。
func (s *SandboxWakeStore) ListConversationIntakes(ctx context.Context, userID, workspaceID, conversationID string) ([]wakeIntakeRecord, error) {
	const query = `SELECT ` + wakeIntakeSelectColumns + ` FROM chat_sandbox_wake_intakes WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 ORDER BY created_at ASC, id ASC`
	rows, err := s.pool.Query(ctx, query, userID, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []wakeIntakeRecord
	for rows.Next() {
		item, scanErr := scanWakeIntake(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *SandboxWakeStore) ListPendingNewConversations(ctx context.Context, userID, workspaceID string) ([]Conversation, error) {
	const query = `
SELECT DISTINCT ON (conversation_id) preview_json, request_json
FROM chat_sandbox_wake_intakes
WHERE user_id=$1 AND workspace_id=$2 AND status IN ('pending','handing_off','failed')
ORDER BY conversation_id, created_at ASC`
	rows, err := s.pool.Query(ctx, query, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Conversation
	for rows.Next() {
		var raw, reqRaw []byte
		if scanErr := rows.Scan(&raw, &reqRaw); scanErr != nil {
			return nil, scanErr
		}
		var acceptance Acceptance
		if json.Unmarshal(raw, &acceptance) == nil && acceptance.Conversation.ID != "" {
			var req SubmitTurnRequest
			if isDefaultConversationTitle(acceptance.Conversation.Title) && json.Unmarshal(reqRaw, &req) == nil && strings.TrimSpace(req.Text) != "" {
				acceptance.Conversation.Title = title(req.Text)
			}
			result = append(result, acceptance.Conversation)
		}
	}
	return result, rows.Err()
}

// HasCachedOrIntakeConversation 检查会话 ID 是否已存在于用户的暂存记录或轻量目录缓存中，并报告缓存是否已初始化。
func (s *SandboxWakeStore) HasCachedOrIntakeConversation(ctx context.Context, userID, workspaceID, conversationID string) (Conversation, bool, bool, error) {
	intakes, err := s.ListConversationIntakes(ctx, userID, workspaceID, conversationID)
	if err != nil {
		return Conversation{}, false, false, err
	}
	if len(intakes) > 0 {
		return intakes[0].Acceptance.Conversation, true, true, nil
	}
	cached, cacheExists, err := s.LoadCachedConversations(ctx, userID, workspaceID)
	if err != nil || !cacheExists {
		return Conversation{}, false, cacheExists, err
	}
	for _, item := range cached {
		if item.ID == conversationID {
			return item, true, true, nil
		}
	}
	return Conversation{}, false, true, nil
}

// CancelPendingTurn 仅在记录仍处于 pending 时原子取消，避免与后台投递并发冲突。
func (s *SandboxWakeStore) CancelPendingTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string, expectedRevision uint64, now time.Time) (Turn, Event, error) {
	const query = `
UPDATE chat_sandbox_wake_intakes
SET status='canceled', revision=revision+1, updated_at=$6
WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND turn_id=$4 AND status='pending' AND ($5::bigint=0 OR revision=$5)
RETURNING ` + wakeIntakeSelectColumns
	record, err := scanWakeIntake(s.pool.QueryRow(ctx, query, userID, workspaceID, conversationID, turnID, expectedRevision, now))
	if err != nil {
		return Turn{}, Event{}, err
	}
	return canceledWakeResult(record, now)
}

func canceledWakeResult(record wakeIntakeRecord, now time.Time) (Turn, Event, error) {
	turn := record.Acceptance.Turn
	turn.Status = TurnCanceled
	turn.Revision = record.Revision
	turn.UpdatedAt = now
	turn.CompletedAt = &now
	payload, err := json.Marshal(struct {
		Status string `json:"status"`
	}{Status: "canceled"})
	if err != nil {
		return Turn{}, Event{}, err
	}
	event := Event{
		Cursor:     record.Revision,
		TurnID:     turn.ID,
		Sequence:   turn.NextEventSequence,
		Type:       EventTurnCanceled,
		Data:       payload,
		OccurredAt: now,
	}
	return turn, event, nil
}

type wakeTurnStatusPayload struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// RecoverStaleHandingOff 将进程异常中断遗留的 handing_off 记录重新置回 pending。
func (s *SandboxWakeStore) RecoverStaleHandingOff(ctx context.Context, staleBefore, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
UPDATE chat_sandbox_wake_intakes
SET status='pending', next_attempt_at=$2, updated_at=$2
WHERE status='handing_off' AND updated_at < $1`, staleBefore, now)
	return err
}

// ClaimNextPending 按同一用户同一会话严格 FIFO 抢占最早可投递记录。
func (s *SandboxWakeStore) ClaimNextPending(ctx context.Context, now time.Time) (wakeIntakeRecord, bool, error) {
	query := `
WITH candidate AS (
	SELECT i.id
	FROM chat_sandbox_wake_intakes i
	WHERE i.status = 'pending' AND i.next_attempt_at <= $1
	  AND NOT EXISTS (
		SELECT 1 FROM chat_sandbox_wake_intakes earlier
		WHERE earlier.user_id = i.user_id
		  AND earlier.workspace_id = i.workspace_id
		  AND earlier.conversation_id = i.conversation_id
		  AND earlier.status IN ('pending', 'handing_off')
		  AND (earlier.created_at < i.created_at OR (earlier.created_at = i.created_at AND earlier.id < i.id))
	  )
	ORDER BY i.created_at ASC, i.id ASC
	LIMIT 1
	FOR UPDATE OF i SKIP LOCKED
)
UPDATE chat_sandbox_wake_intakes target
SET status='handing_off', revision=target.revision+1, updated_at=$1
FROM candidate
WHERE target.id = candidate.id
RETURNING ` + prefixedWakeColumns("target")
	record, err := scanWakeIntake(s.pool.QueryRow(ctx, query, now))
	if errors.Is(err, ErrNotFound) {
		return wakeIntakeRecord{}, false, nil
	}
	if err != nil {
		return wakeIntakeRecord{}, false, err
	}
	return record, true, nil
}

func prefixedWakeColumns(alias string) string {
	parts := strings.Split(wakeIntakeSelectColumns, ",")
	for i := range parts {
		parts[i] = alias + "." + strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, ", ")
}

// MarkHandedOff 标记暂存记录已成功转交到个人沙箱 Runner。
func (s *SandboxWakeStore) MarkHandedOff(ctx context.Context, id string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
UPDATE chat_sandbox_wake_intakes
SET status='handed_off', revision=revision+1, updated_at=$2
WHERE id=$1`, id, now)
	return err
}

// ReschedulePending 释放暂存记录回 pending 并按退避时间重试。
func (s *SandboxWakeStore) ReschedulePending(ctx context.Context, id string, nextAttempt time.Time, attemptCount int, errMsg string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
UPDATE chat_sandbox_wake_intakes
SET status='pending', next_attempt_at=$2, attempt_count=$3, failure_message=$4, updated_at=$5
WHERE id=$1 AND status='handing_off'`, id, nextAttempt, attemptCount, errMsg, now)
	return err
}

// MarkFailed 将当前投递失败的暂存记录转为终态。
func (s *SandboxWakeStore) MarkFailed(ctx context.Context, id, code, message string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
UPDATE chat_sandbox_wake_intakes
SET status='failed', revision=revision+1, failure_code=$2, failure_message=$3, updated_at=$4
WHERE id=$1`, id, code, message, now)
	return err
}

// FailConversationPending 在首条排队列失败后中止同会话后续等待中的请求，防止悬挂或乱序执行。
func (s *SandboxWakeStore) FailConversationPending(ctx context.Context, userID, workspaceID, conversationID, code, message string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
UPDATE chat_sandbox_wake_intakes
SET status='failed', revision=revision+1, failure_code=$4, failure_message=$5, updated_at=$6
WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND status='pending'`,
		userID, workspaceID, conversationID, code, message, now)
	return err
}

// CleanupTerminal 清理超过保留期的终态暂存记录。
func (s *SandboxWakeStore) CleanupTerminal(ctx context.Context, olderThan time.Time) error {
	_, err := s.pool.Exec(ctx, `
DELETE FROM chat_sandbox_wake_intakes
WHERE status IN ('handed_off', 'canceled', 'failed') AND updated_at < $1`, olderThan)
	return err
}
