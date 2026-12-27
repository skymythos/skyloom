package agentconversation

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/threadwait"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func validateThreadSource(ctx context.Context, tx *sql.Tx, parent, source string) error {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM turns WHERE id=? AND conversation=?`, source, parent).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "running" {
		return ErrConflict
	}
	return nil
}

func (s *Store) acceptThreadSource(ctx context.Context, tx *sql.Tx, c api.Conversation, source, workItem string, operation uint64) (string, error) {
	if incompleteManagedThreadSource(source, workItem, operation) {
		return "", ErrConflict
	}
	if c.ThreadID == "" {
		if source == "" {
			return "", nil
		}
		return "", ErrInvalid
	}
	thread, err := s.thread(ctx, tx, c.WorkspaceID, c.ID)
	if err != nil {
		return "", err
	}
	// 绑定工作项的 Thread 只能由携带当前派发身份的受信入口启动新 Turn；
	// 幂等重放已在 Store.Accept 的 requests 查询处提前返回。
	if thread.WorkItemID != "" || thread.OperationRevision != 0 {
		return acceptManagedThreadSource(ctx, tx, thread, source, workItem, operation)
	}
	return acceptUnmanagedThreadSource(ctx, tx, thread.ParentConversationID, source, workItem, operation)
}

func acceptManagedThreadSource(ctx context.Context, tx *sql.Tx, thread api.Thread, source, workItem string, operation uint64) (string, error) {
	if source == "" || workItem == "" || operation == 0 {
		return "", ErrConflict
	}
	return source, validateManagedThreadBinding(ctx, tx, thread, source, workItem, operation)
}

func acceptUnmanagedThreadSource(ctx context.Context, tx *sql.Tx, parent, source, workItem string, operation uint64) (string, error) {
	if workItem != "" || operation != 0 {
		return "", ErrConflict
	}
	if source == "" {
		return "", nil
	}
	if !validID(source) {
		return "", ErrInvalid
	}
	if err := validateThreadSource(ctx, tx, parent, source); err != nil {
		return "", err
	}
	return source, nil
}

func (s *Store) recordThreadReceipt(ctx context.Context, tx *sql.Tx, turn api.Turn, kind, text string, sequence uint64) error {
	if kind == "completed" || kind == "failed" || kind == "canceled" {
		if err := s.recordThreadDelivery(ctx, tx, turn, text); err != nil {
			return err
		}
	}
	if kind == "failed" {
		if err := s.projectThreadFailure(ctx, tx, turn); err != nil {
			return err
		}
	}
	if turn.ThreadSourceTurnID == "" {
		return nil
	}
	status := threadReceiptStatus(kind)
	if status == "" {
		return nil
	}
	thread, err := s.thread(ctx, tx, turn.WorkspaceID, turn.ConversationID)
	if err != nil {
		return err
	}
	receipt := api.CollaborationReceipt{
		Kind:       "project_thread",
		WorkItemID: turn.WorkItemID, RequirementsRevision: turn.RequirementsRevision, ExecutionGeneration: turn.ExecutionGeneration,
		ID:          "thread-receipt-" + digest([]string{turn.ID, kind, strconv.FormatUint(sequence, 10)}),
		WorkspaceID: turn.WorkspaceID, ConversationID: thread.ParentConversationID,
		SessionID: thread.ID, InvocationID: turn.ID, SourceTurnID: turn.ThreadSourceTurnID,
		DisplayName: thread.Title, Status: status, Text: threadReceiptSummary(kind, text),
		FailureCode: turn.FailureCode, CreatedAt: time.Now().UTC(),
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO collaboration_receipts(id,conversation,document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING`, receipt.ID, receipt.ConversationID, encode(receipt))
	return err
}

func threadReceiptStatus(kind string) string {
	switch kind {
	case "completed":
		return "ready"
	case "failed", "canceled":
		return "failed"
	case "input_required":
		return "input_required"
	default:
		return ""
	}
}

func validateManagedThreadSource(ctx context.Context, tx *sql.Tx, parent, source string) error {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE id=? AND conversation=?`, source, parent).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return ErrNotFound
	}
	return nil
}

// validateManagedThreadBinding 拒绝失配身份，不降级普通 source 校验；否则旧派发可混入新代次。
func validateManagedThreadBinding(ctx context.Context, tx *sql.Tx, thread api.Thread, source, workItem string, operation uint64) error {
	if thread.WorkItemID != workItem || thread.OperationRevision != operation {
		return ErrConflict
	}
	return validateManagedThreadSource(ctx, tx, thread.ParentConversationID, source)
}

func sameManagedThreadAcceptance(turn api.Turn, in api.Accept) bool {
	return turn.ThreadWorkItemID == in.ThreadWorkItemID && turn.ThreadOperationRevision == in.ThreadOperationRevision
}

func incompleteManagedThreadSource(source, workItem string, operation uint64) bool {
	if workItem == "" && operation == 0 {
		return false
	}
	return workItem == "" || operation == 0 || source == ""
}

// acceptUserThreadContinuation 将人类续轮固定在已经执行结束的当前业务代次。
// 不补造父轮 source，因此交付照常生成，但不会唤醒原派发的协作 root。
func (s *Store) acceptUserThreadContinuation(ctx context.Context, tx *sql.Tx, c api.Conversation, expected api.ThreadUserContinuation) error {
	if c.ThreadID == "" || c.ThreadID != c.ID {
		return ErrConflict
	}
	th, err := s.thread(ctx, tx, c.WorkspaceID, c.ID)
	if err != nil {
		return err
	}
	current := api.ThreadUserContinuation{WorkItemID: th.WorkItemID, OperationRevision: th.OperationRevision, RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration}
	if current != expected || !completeUserContinuationBinding(current) {
		return ErrConflict
	}
	var active, terminal int
	err = tx.QueryRowContext(ctx, `SELECT
 COALESCE(sum(CASE WHEN status IN ('queued','running') OR (status='canceled' AND COALESCE(json_extract(document,'$.executionStopped'),0)!=1) THEN 1 ELSE 0 END),0),
 COALESCE(sum(CASE WHEN (status IN ('succeeded','failed') OR (status='canceled' AND json_extract(document,'$.executionStopped')=1)) AND json_extract(document,'$.executionGeneration')=? THEN 1 ELSE 0 END),0)
 FROM turns WHERE conversation=?`, th.ExecutionGeneration, th.ID).Scan(&active, &terminal)
	if err != nil {
		return err
	}
	if active != 0 || terminal == 0 {
		return ErrConflict
	}
	openWait, err := threadwait.HasOpenForGenerationTx(ctx, tx, th.ID, th.ExecutionGeneration)
	if err != nil {
		return err
	}
	if openWait {
		return ErrConflict
	}
	latest, found, err := threadwait.LatestTurnTx(ctx, tx, th.ID, th.ExecutionGeneration)
	if err != nil {
		return err
	}
	if found && latest.Status == "yielded" {
		return ErrConflict
	}
	return nil
}

func completeUserContinuationBinding(binding api.ThreadUserContinuation) bool {
	return binding.WorkItemID != "" && binding.OperationRevision != 0 && binding.RequirementsRevision != 0 && binding.ExecutionGeneration != 0
}
