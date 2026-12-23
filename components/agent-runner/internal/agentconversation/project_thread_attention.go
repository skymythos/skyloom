package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	projectThreadCoordinationAction      = "project_thread_coordination"
	projectThreadSummaryAction           = "project_thread_summary"
	projectThreadFailedAction            = "project_thread_failed"
	projectThreadReviewedAction          = "project_thread_reviewed"
	projectThreadAttentionRequiredAction = "project_thread_attention"
)

func reservedProjectThreadAction(action string) bool {
	return action == "main_input" || action == "main_input_reply" || action == projectThreadCoordinationAction || action == projectThreadSummaryAction || projectThreadAttentionAction(action)
}

func projectThreadAttentionAction(action string) bool {
	return action == projectThreadFailedAction || action == projectThreadReviewedAction || action == projectThreadAttentionRequiredAction
}

// projectThreadCoordination 仅把固定主会话的纯 Thread 批次转入内部渠道。
// 输入已消费的权威批次：全为 project_thread → true；混合成员批次 → false，保留旧协作展示。
func (s *Store) projectThreadCoordination(ctx context.Context, tx *sql.Tx, c api.Conversation, batch api.CollaborationBatch) (bool, error) {
	if c.ProjectID == "" || len(batch.Receipts) == 0 {
		return false, nil
	}
	for _, receipt := range batch.Receipts {
		if !validThreadReceiptScope(receipt, c) {
			return false, nil
		}
	}
	project, err := s.project(ctx, tx, c.WorkspaceID, c.ProjectID, true)
	return err == nil && project.MainConversationID == c.ID, err
}

// projectThreadFailure 只投影已确认失败；正常运行、等待输入、取消和执行成功不产生关注消息。
// 失败 Turn → 一条幂等父会话事件；完整错误仍留在原 Thread，不复制执行报告。
func (s *Store) projectThreadFailure(ctx context.Context, tx *sql.Tx, turn api.Turn) error {
	// 自检暂停不是已确认失败；交由内部协调读取真实问题并走受管提问，不先广播一次失败。
	if turn.FailureCode == "thread_blocked" {
		return nil
	}
	thread, err := s.thread(ctx, tx, turn.WorkspaceID, turn.ConversationID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	message := api.Message{ID: "thread-failed-" + digest(turn.ID), Action: projectThreadFailedAction, Text: "Thread 执行失败，请查看对应 Thread 的错误与完整记录。"}
	return s.appendProjectThreadAttention(ctx, tx, thread, message, turn.FailureCode)
}

// projectThreadReview 仅在验收接受时投影结论；内部退回继续返工，不自动升级为人工关注。
// 执行 completed 不等于验收通过；必须人决定的拒绝原因通过受管提问呈现。
func (s *Store) projectThreadReview(ctx context.Context, tx *sql.Tx, thread api.Thread) error {
	if thread.ReviewStatus != api.ThreadReviewAccepted {
		return nil
	}
	text := "Thread 验收通过。"
	message := api.Message{ID: "thread-reviewed-" + digest([]string{thread.ID, strconv.FormatUint(thread.Revision, 10)}), Action: projectThreadReviewedAction, Text: text}
	return s.appendProjectThreadAttention(ctx, tx, thread, message, "")
}

// appendProjectThreadAttention 将紧凑消息与通知在原业务事务中同时持久化。
// 同一 ID 重放不重复通知；不创建用户 Turn，也不把原派发 Turn 的其他 Thread 关联混入链接。
func (s *Store) appendProjectThreadAttention(ctx context.Context, tx *sql.Tx, thread api.Thread, message api.Message, failureCode string) error {
	if thread.Kind == "discussion" {
		return nil
	}
	parent, err := s.conversation(ctx, tx, thread.WorkspaceID, thread.ParentConversationID)
	if err != nil {
		return err
	}
	project, err := s.project(ctx, tx, thread.WorkspaceID, thread.ProjectID, true)
	if err != nil {
		return err
	}
	if project.MainConversationID != parent.ID || !referenceThreadMatches(thread, parent, s.owner) {
		return nil
	}
	now := time.Now().UTC()
	message.ConversationID, message.Role, message.CreatedAt, message.DeliveredAt = parent.ID, "system", now, &now
	message.ThreadReferences = []api.MessageThreadReference{{ProjectID: thread.ProjectID, ConversationID: thread.ID, Relation: "receipt", Title: thread.Title}}
	var ordinal int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0)+2 FROM messages WHERE conversation=?`, parent.ID).Scan(&ordinal); err != nil {
		return err
	}
	message.Ordinal = ordinal
	result, err := tx.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING`, message.ID, parent.ID, encode(message), ordinal)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil || inserted == 0 {
		return err
	}
	return appendProjectThreadAttentionEvent(ctx, tx, thread, message, failureCode)
}

// appendProjectThreadAttentionEvent 与消息共用调用方事务，通知失败不能留下半条业务事实。
func appendProjectThreadAttentionEvent(ctx context.Context, tx *sql.Tx, thread api.Thread, message api.Message, failureCode string) error {
	var sequence uint64
	// 无 Turn 事件共用独立序列，满足 events 的 UNIQUE(turn,sequence)，不占用任何运行轮次。
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0)+1 FROM events WHERE turn=''`).Scan(&sequence); err != nil {
		return err
	}
	var eventType string
	switch message.Action {
	case projectThreadFailedAction:
		eventType = "project.thread.failed"
	case projectThreadReviewedAction:
		eventType = "project.thread.reviewed"
	case projectThreadAttentionRequiredAction:
		eventType = "project.thread.attention"
	default:
		return ErrInvalid
	}
	data := encode(map[string]any{"message": message, "threadId": thread.ID, "failureCode": failureCode, "reviewStatus": thread.ReviewStatus})
	if _, err := appendEvent(ctx, tx, message.ConversationID, api.Event{Sequence: sequence, Type: eventType, Data: data, OccurredAt: message.CreatedAt}); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE conversations SET document=json_set(document,'$.updatedAt',?) WHERE id=?`, message.CreatedAt.Format(time.RFC3339Nano), message.ConversationID)
	return err
}

// finalizeThreadCoordinationTurn 在纯 Thread 协调轮正常结束且未发起返工/新派发时公开汇总回复，
// 并对批次中零仓库代码变更的只读分析交付自动完成结项验收。
func (s *Store) finalizeThreadCoordinationTurn(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn, now time.Time) error {
	batch, ok, err := s.coordinationBatchForTurn(ctx, tx, conv, t)
	if err != nil || !ok {
		return err
	}
	dispatched, err := turnDispatchedThread(ctx, tx, t.WorkspaceID, conv, t.ID)
	if err != nil || dispatched {
		return err
	}
	readyThreads, rejected, err := s.readyCoordinationThreads(ctx, tx, t.WorkspaceID, batch.Receipts)
	if err != nil || rejected {
		return err
	}
	promoted, err := publishCoordinationSummaryReply(ctx, tx, conv, t, readyThreads, now)
	if err != nil || !promoted {
		return err
	}
	return autoAcceptReadOnlyThreads(ctx, tx, readyThreads, now)
}

func (s *Store) coordinationBatchForTurn(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn) (api.CollaborationBatch, bool, error) {
	var rawBatch []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM collaboration_batches WHERE conversation=? AND turn=? LIMIT 1`, conv, t.ID).Scan(&rawBatch)
	if errors.Is(err, sql.ErrNoRows) {
		return api.CollaborationBatch{}, false, nil
	}
	if err != nil {
		return api.CollaborationBatch{}, false, err
	}
	var batch api.CollaborationBatch
	if json.Unmarshal(rawBatch, &batch) != nil {
		return api.CollaborationBatch{}, false, ErrInvalid
	}
	var rawMessage []byte
	err = tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, t.MessageID, conv).Scan(&rawMessage)
	if errors.Is(err, sql.ErrNoRows) {
		return api.CollaborationBatch{}, false, nil
	}
	if err != nil {
		return api.CollaborationBatch{}, false, err
	}
	var source api.Message
	if json.Unmarshal(rawMessage, &source) != nil {
		return api.CollaborationBatch{}, false, ErrInvalid
	}
	if source.Action != projectThreadCoordinationAction || !hasReadyProjectThreadReceipt(batch.Receipts) {
		return api.CollaborationBatch{}, false, nil
	}
	return batch, true, nil
}

func hasReadyProjectThreadReceipt(receipts []api.CollaborationReceipt) bool {
	for _, receipt := range receipts {
		if receipt.Kind == "project_thread" && receipt.Status == "ready" {
			return true
		}
	}
	return false
}

func turnDispatchedThread(ctx context.Context, tx *sql.Tx, workspaceID, conv, turnID string) (bool, error) {
	var exists int
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM turns WHERE json_extract(document,'$.threadSourceTurnId')=?)`, turnID).Scan(&exists)
	if err != nil || exists != 0 {
		return exists != 0, err
	}
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_dispatch_records WHERE workspace=? AND parent=? AND json_extract(document,'$.sourceTurn')=?)`, workspaceID, conv, turnID).Scan(&exists)
	return exists != 0, err
}

func (s *Store) readyCoordinationThreads(ctx context.Context, tx *sql.Tx, workspaceID string, receipts []api.CollaborationReceipt) ([]api.Thread, bool, error) {
	seen := map[string]bool{}
	threads := make([]api.Thread, 0, len(receipts))
	for _, receipt := range receipts {
		if receipt.Kind != "project_thread" || receipt.Status != "ready" || seen[receipt.SessionID] {
			continue
		}
		seen[receipt.SessionID] = true
		th, err := s.thread(ctx, tx, workspaceID, receipt.SessionID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if th.ReviewStatus == api.ThreadReviewRejected {
			return nil, true, nil
		}
		threads = append(threads, th)
	}
	return threads, false, nil
}

func publishCoordinationSummaryReply(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn, readyThreads []api.Thread, now time.Time) (bool, error) {
	var raw []byte
	var ordinal int64
	err := tx.QueryRowContext(ctx, `SELECT document, ordinal FROM messages WHERE conversation=? AND json_extract(document,'$.turnId')=? AND json_extract(document,'$.role')='assistant' AND COALESCE(json_extract(document,'$.inputId'),'')='' ORDER BY ordinal DESC,id DESC LIMIT 1`, conv, t.ID).Scan(&raw, &ordinal)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var reply api.Message
	if json.Unmarshal(raw, &reply) != nil {
		return false, ErrInvalid
	}
	trimmed := strings.TrimSpace(reply.Text)
	if trimmed == "" || trimmed == "本轮原生 Agent 已结束，请查看执行记录。" {
		return false, nil
	}
	reply.Action = projectThreadSummaryAction
	reply.ThreadReferences = coordinationSummaryReferences(readyThreads)
	if err = writeMessageUpdate(ctx, tx, t, reply, ordinal, now); err != nil {
		return false, err
	}
	return true, nil
}

func coordinationSummaryReferences(threads []api.Thread) []api.MessageThreadReference {
	if len(threads) == 0 {
		return nil
	}
	refs := make([]api.MessageThreadReference, 0, len(threads))
	for _, th := range threads {
		refs = append(refs, api.MessageThreadReference{
			ProjectID:      th.ProjectID,
			ConversationID: th.ID,
			Relation:       "receipt",
			Title:          th.Title,
		})
	}
	sort.Slice(refs, func(i, j int) bool {
		return refs[i].ConversationID < refs[j].ConversationID
	})
	return refs
}

func autoAcceptReadOnlyThreads(ctx context.Context, tx *sql.Tx, threads []api.Thread, now time.Time) error {
	for _, th := range threads {
		if !readOnlyDeliveryAutoAcceptable(th) {
			continue
		}
		d := th.Overview.LatestDelivery
		review := api.ThreadReview{
			DeliveryID:           d.ID,
			DeliveryDigest:       d.Digest,
			RequirementsRevision: d.RequirementsRevision,
			ExecutionGeneration:  d.ExecutionGeneration,
			Status:               api.ThreadReviewAccepted,
			Note:                 "只读分析交付已由主会话汇总",
			ExpectedRevision:     th.Revision,
		}
		reviewID := "review-" + digest([]any{th.ID, th.Revision, review})
		th.ReviewStatus = api.ThreadReviewAccepted
		th.ReviewNote = review.Note
		th.Revision++
		th.UpdatedAt = now
		if err := saveThread(ctx, tx, th); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_thread_reviews(id,thread,document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING`, reviewID, th.ID, encode(review)); err != nil {
			return err
		}
	}
	return nil
}

func readOnlyDeliveryAutoAcceptable(th api.Thread) bool {
	if th.State != api.ThreadActive || th.ReviewStatus != api.ThreadReviewPending || th.ActiveTurnCount != 0 {
		return false
	}
	if th.Overview == nil || th.Overview.ExecutionState != "succeeded" || th.Overview.LatestDelivery == nil {
		return false
	}
	d := th.Overview.LatestDelivery
	return d.ExecutionStatus == "succeeded" && len(d.MissingEvidence) == 0 && d.HasRepositoryChanges != nil && !*d.HasRepositoryChanges
}
