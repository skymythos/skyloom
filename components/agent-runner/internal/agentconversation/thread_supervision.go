package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	threadAttentionAfter    = 15 * time.Minute
	threadAttentionCooldown = 30 * time.Minute
	threadAttentionMaximum  = 3
	threadSupervisionPage   = 64
	threadSupervisionCursor = "project_supervision_cursor"
)

// SuperviseProjectThreads 为长期未出现可信进展的受管工作生成诊断回执和人工检查提醒，不改变执行状态。
// 每次最多核对 64 个运行 Turn，持久游标保证大项目不会一直重复扫描第一页。
// 输入 now 为观察时刻；运行满 15 分钟且进展未变时最多生成一次同证据回执，
// 同 Thread 执行代次最多 3 条并间隔 30 分钟。取消、等待回答或已归档工作不产生回执。
// 例如长任务仅持续输出 token → attention_required；同证据再次检查 → 无新增回执。
func (s *Store) SuperviseProjectThreads(ctx context.Context, now time.Time) error {
	if now.IsZero() {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// 提交或错误退出后均释放事务；回滚已结束事务不会产生新的业务事实。
	defer func() { _ = tx.Rollback() }()
	turns, err := supervisionCandidates(ctx, tx, now)
	if err != nil {
		return err
	}
	for _, turn := range turns {
		if err = s.superviseThreadTurn(ctx, tx, turn, now.UTC()); err != nil {
			return err
		}
	}
	cursor := ""
	if len(turns) == threadSupervisionPage {
		cursor = turns[len(turns)-1].ID
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, threadSupervisionCursor, cursor); err != nil {
		return err
	}
	return tx.Commit()
}

func supervisionCandidates(ctx context.Context, tx *sql.Tx, now time.Time) ([]api.Turn, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.document FROM turns t
 JOIN project_threads th ON th.id=t.conversation JOIN projects p ON p.id=th.project
 JOIN conversations child ON child.id=th.id JOIN conversations parent ON parent.id=th.parent
 WHERE t.id>COALESCE((SELECT value FROM metadata WHERE key=?),'')
 AND t.status='running' AND th.state='active' AND p.archived=0 AND child.deleted=0 AND parent.deleted=0
 AND COALESCE(json_extract(th.document,'$.archived'),0)=0
 AND COALESCE(json_extract(t.document,'$.threadSourceTurnId'),'')<>''
 AND COALESCE(json_extract(t.document,'$.workItemId'),'')<>''
 AND julianday(json_extract(t.document,'$.createdAt'))<=julianday(?)
 ORDER BY t.id LIMIT ?`, threadSupervisionCursor, now.Add(-threadAttentionAfter).Format(time.RFC3339Nano), threadSupervisionPage)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	turns := []api.Turn{}
	for rows.Next() {
		var raw []byte
		var turn api.Turn
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &turn) != nil {
			return nil, ErrInvalid
		}
		turns = append(turns, turn)
	}
	return turns, rows.Err()
}

func (s *Store) superviseThreadTurn(ctx context.Context, tx *sql.Tx, turn api.Turn, now time.Time) error {
	thread, err := s.thread(ctx, tx, turn.WorkspaceID, turn.ConversationID)
	if err != nil {
		return err
	}
	progress, ready := supervisionProgress(thread, now)
	if !ready {
		return nil
	}
	parent, err := s.conversation(ctx, tx, turn.WorkspaceID, thread.ParentConversationID)
	if err != nil {
		return err
	}
	receipt := threadAttentionReceipt(thread, turn, progress, now)
	allowed, err := s.receiptAllowed(ctx, tx, parent, receipt)
	if err != nil || !allowed {
		return err
	}
	allowed, err = threadAttentionBudget(ctx, tx, receipt, now)
	if err != nil || !allowed {
		return err
	}
	return s.recordThreadAttention(ctx, tx, thread, receipt)
}

// recordThreadAttention 同事务保存内部回执与对人提醒；同证据重放不重复通知。
func (s *Store) recordThreadAttention(ctx context.Context, tx *sql.Tx, thread api.Thread, receipt api.CollaborationReceipt) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO collaboration_receipts(id,conversation,document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING`, receipt.ID, receipt.ConversationID, encode(receipt))
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil || inserted == 0 {
		return err
	}
	message := api.Message{ID: receipt.ID, Action: projectThreadAttentionRequiredAction, Text: "较长时间未观察到 Thread 的新进展。执行仍在运行，建议人工检查对应 Thread。"}
	return s.appendProjectThreadAttention(ctx, tx, thread, message, "")
}

func supervisionProgress(thread api.Thread, now time.Time) (api.ThreadProgress, bool) {
	if thread.Overview == nil {
		return api.ThreadProgress{}, false
	}
	progress := thread.Overview.Progress
	if progress == nil || progress.OccurredAt.IsZero() || now.Sub(progress.OccurredAt) < threadAttentionAfter {
		return api.ThreadProgress{}, false
	}
	return *progress, true
}

func threadAttentionReceipt(thread api.Thread, turn api.Turn, progress api.ThreadProgress, now time.Time) api.CollaborationReceipt {
	return api.CollaborationReceipt{
		Kind: "project_thread", Status: "attention_required",
		ID:         "thread-attention-" + digest([]string{thread.ID, turn.ID, strconv.FormatUint(turn.ExecutionGeneration, 10), strconv.FormatUint(turn.RequirementsRevision, 10), progress.SourceRef}),
		WorkItemID: turn.WorkItemID, RequirementsRevision: turn.RequirementsRevision, ExecutionGeneration: turn.ExecutionGeneration,
		WorkspaceID: turn.WorkspaceID, ConversationID: thread.ParentConversationID, SessionID: thread.ID,
		InvocationID: turn.ID, SourceTurnID: turn.ThreadSourceTurnID, DisplayName: thread.Title,
		Attention: &api.ThreadAttention{ProgressRef: progress.SourceRef, LastProgressAt: progress.OccurredAt},
		Text:      fmt.Sprintf("自 %s 的可信进展（%s）起较长时间未观察到新进展。执行仍在运行，尚未判定失败。系统已提示用户检查，不重复广播。请读取当前工作和证据，判断是否正常长任务、空转或需要帮助；不要仅按时间停止或重复执行。", progress.OccurredAt.Format(time.RFC3339), progress.Kind),
		CreatedAt: now,
	}
}

func threadAttentionBudget(ctx context.Context, tx *sql.Tx, receipt api.CollaborationReceipt, now time.Time) (bool, error) {
	var count int
	var latest sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT count(*),MAX(`+inboxTimeSQL(`json_extract(document,'$.createdAt')`)+`)
 FROM collaboration_receipts WHERE json_extract(document,'$.sessionId')=?
 AND json_extract(document,'$.executionGeneration')=? AND json_extract(document,'$.status')='attention_required'`, receipt.SessionID, receipt.ExecutionGeneration).Scan(&count, &latest)
	if err != nil || count >= threadAttentionMaximum {
		return false, err
	}
	if count > 0 && !latest.Valid {
		return false, ErrInvalid
	}
	return !latest.Valid || now.Sub(time.Unix(0, latest.Int64)) >= threadAttentionCooldown, nil
}

// threadAttentionAllowed 在生成、批次读取和受理时都重验，防止积压信号唤醒已完成或新代次工作。
func (s *Store) threadAttentionAllowed(ctx context.Context, tx *sql.Tx, parent api.Conversation, thread api.Thread, receipt api.CollaborationReceipt) (bool, error) {
	if !currentThreadAttention(thread, receipt) || !attentionParentMatches(parent, thread, s.owner) {
		return false, nil
	}
	allowed, err := s.attentionProjectAllowed(ctx, tx, parent, thread)
	if err != nil || !allowed {
		return false, err
	}
	turn, err := s.turn(ctx, tx, thread.WorkspaceID, thread.ID, receipt.InvocationID)
	if err != nil || !attentionTurnMatches(turn, receipt) {
		return false, err
	}
	blocked, err := threadAttentionBlocked(ctx, tx, thread.ID)
	if err != nil || blocked {
		return false, err
	}
	return parentAttentionAllowed(ctx, tx, parent.ID)
}

func attentionParentMatches(parent api.Conversation, thread api.Thread, owner string) bool {
	return parent.UserID == owner && parent.ID == thread.ParentConversationID && parent.ProjectID == thread.ProjectID && parent.Type == "agent_session" && parent.ThreadID == ""
}

func (s *Store) attentionProjectAllowed(ctx context.Context, tx *sql.Tx, parent api.Conversation, thread api.Thread) (bool, error) {
	project, err := s.project(ctx, tx, thread.WorkspaceID, thread.ProjectID, false)
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil && project.MainConversationID == parent.ID, err
}

func attentionTurnMatches(turn api.Turn, receipt api.CollaborationReceipt) bool {
	return turn.Status == "running" && turn.ThreadSourceTurnID == receipt.SourceTurnID && turn.WorkItemID == receipt.WorkItemID && turn.ExecutionGeneration == receipt.ExecutionGeneration && turn.RequirementsRevision == receipt.RequirementsRevision
}

func currentThreadAttention(thread api.Thread, receipt api.CollaborationReceipt) bool {
	attention := receipt.Attention
	if attention == nil || attention.ProgressRef == "" || attention.LastProgressAt.IsZero() {
		return false
	}
	if thread.Kind != "execution" || thread.State != api.ThreadActive || thread.Archived || thread.Overview == nil {
		return false
	}
	return matchingAttentionProgress(*thread.Overview, *attention) && receipt.CreatedAt.Sub(attention.LastProgressAt) >= threadAttentionAfter
}

func matchingAttentionProgress(overview api.ThreadOverview, attention api.ThreadAttention) bool {
	if overview.ExecutionState != "running" || overview.Blocker != nil || overview.Progress == nil {
		return false
	}
	return overview.Progress.SourceRef == attention.ProgressRef && overview.Progress.OccurredAt.Equal(attention.LastProgressAt)
}

func threadAttentionBlocked(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var blocked bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration WHERE conversation=? AND kind IN ('proposal','recommendation') AND json_extract(document,'$.status')='pending')
 OR EXISTS(SELECT 1 FROM events e JOIN turns t ON t.id=e.turn WHERE e.conversation=? AND (t.status='running' OR (t.status='failed' AND json_extract(t.document,'$.failureCode')='permission_interrupted'))
 AND json_extract(e.document,'$.type')='agent.acp' AND json_extract(e.document,'$.data.kind')='permission'
 AND NOT EXISTS(SELECT 1 FROM events resolved WHERE resolved.turn=e.turn AND resolved.sequence>e.sequence
 AND json_extract(resolved.document,'$.type')='agent.acp' AND json_extract(resolved.document,'$.data.kind') IN ('permission','permission_resolved')
 AND json_extract(resolved.document,'$.data.permission.id')=json_extract(e.document,'$.data.permission.id')))`, id, id).Scan(&blocked)
	return blocked, err
}

// regroupSuppressedCollaboration 拆分尚未受理的过期或跨来源批次；已投递批次保持审计原文。
func regroupSuppressedCollaboration(ctx context.Context, tx *sql.Tx, conversation string) error {
	invalid := `SELECT b.id FROM collaboration_batches b WHERE b.conversation=? AND b.turn='' AND (
 EXISTS(SELECT 1 FROM collaboration_receipts r WHERE r.batch=b.id AND r.disposition='suppressed')
 OR (SELECT count(DISTINCT COALESCE(json_extract(value,'$.sourceTurnId'),'')) FROM json_each(b.document,'$.receipts') WHERE json_extract(value,'$.kind')='project_thread')>1)`
	if _, err := tx.ExecContext(ctx, `UPDATE collaboration_receipts SET batch='' WHERE disposition='pending' AND batch IN (`+invalid+`)`, conversation); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM collaboration_batches WHERE id IN (`+invalid+`)`, conversation)
	return err
}

// parentAttentionAllowed 不以后台监督绕过用户选择的计划模式和待批准提案。
func parentAttentionAllowed(ctx context.Context, tx *sql.Tx, parent string) (bool, error) {
	var blocked bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM collaboration WHERE conversation=? AND kind IN ('proposal','recommendation') AND json_extract(document,'$.status')='pending')
 OR COALESCE((SELECT json_extract(document,'$.workMode')='plan' FROM turns WHERE conversation=? ORDER BY ordinal DESC LIMIT 1),0)`, parent, parent).Scan(&blocked)
	return !blocked, err
}

// superviseProjectThreads 与 Server 同生共死；扫描失败保留原状态，下一周期按持久游标重试。
func (s *Server) superviseProjectThreads(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := s.store.SuperviseProjectThreads(checkCtx, now)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("项目进展监督暂未完成，将在下一周期重试", "error", err)
			}
		}
	}
}
