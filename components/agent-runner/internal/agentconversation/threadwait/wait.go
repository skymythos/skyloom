package threadwait

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	StateWaiting   = "waiting"
	StateReady     = "ready"
	StateResumed   = "resumed"
	StateCancelled = "cancelled"
	PolicyDefault  = "all_or_attention"
)

var (
	ErrNotFound = errors.New("thread member wait not found")
	ErrInvalid  = errors.New("thread member wait invalid")
	ErrConflict = errors.New("thread member wait conflict")
)

var SchemaSQL = []string{
	`CREATE TABLE IF NOT EXISTS thread_member_waits (wait_id TEXT PRIMARY KEY,turn_id TEXT NOT NULL UNIQUE,conversation TEXT NOT NULL REFERENCES conversations(id),workspace TEXT NOT NULL,execution_generation INTEGER NOT NULL DEFAULT 0,state TEXT NOT NULL,ready INTEGER NOT NULL DEFAULT 0,resume_turn_id TEXT NOT NULL DEFAULT '',updated_at INTEGER NOT NULL,document BLOB NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS thread_member_waits_conv ON thread_member_waits(conversation,state)`,
}

type Queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func PrepareTx(ctx context.Context, tx *sql.Tx, turn api.Turn, nativeSessionID string, pass int) (api.ThreadMemberWait, bool, error) {
	invIDs, err := collectTurnInvocationsTx(ctx, tx, turn.WorkspaceID, turn.ConversationID, turn.ID)
	if err != nil || len(invIDs) == 0 {
		return api.ThreadMemberWait{}, false, err
	}
	existing, found, err := loadByTurnTx(ctx, tx, turn.ID)
	if err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	if found && (existing.State == StateResumed || existing.State == StateCancelled) {
		return existing, false, nil
	}
	return persistPreparedWaitTx(ctx, tx, turn, existing, found, invIDs, nativeSessionID, pass)
}

func persistPreparedWaitTx(ctx context.Context, tx *sql.Tx, turn api.Turn, existing api.ThreadMemberWait, found bool, invIDs []string, nativeSessionID string, pass int) (api.ThreadMemberWait, bool, error) {
	invIDs = mergeSortedIDs(existing.InvocationIDs, invIDs)
	satisfied, urgent, err := pendingReceiptStateTx(ctx, tx, turn.ConversationID, turn.ID, invIDs)
	if err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	active, err := hasActiveMembersTx(ctx, tx, turn.ConversationID, turn.ID, invIDs, satisfied)
	if err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	wait := buildPreparedWait(turn, existing, found, invIDs, satisfied, waitReadyFromState(urgent, active, satisfied, invIDs), nativeSessionID, pass)
	if err = saveTx(ctx, tx, wait); err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	return wait, true, nil
}

func buildPreparedWait(turn api.Turn, existing api.ThreadMemberWait, found bool, invIDs, satisfied []string, ready bool, nativeSessionID string, pass int) api.ThreadMemberWait {
	now := time.Now().UTC()
	state := StateWaiting
	if ready {
		state = StateReady
	}
	createdAt := now
	if found && !existing.CreatedAt.IsZero() {
		createdAt = existing.CreatedAt
	}
	if nativeSessionID == "" {
		nativeSessionID = existing.NativeSessionID
	}
	return api.ThreadMemberWait{
		WaitID:               "wait-" + turn.ID,
		TurnID:               turn.ID,
		ConversationID:       turn.ConversationID,
		WorkspaceID:          turn.WorkspaceID,
		ThreadSourceTurnID:   turn.ThreadSourceTurnID,
		WorkItemID:           turn.WorkItemID,
		ExecutionGeneration:  turn.ExecutionGeneration,
		RequirementsRevision: turn.RequirementsRevision,
		InvocationIDs:        invIDs,
		SatisfiedIDs:         satisfied,
		Policy:               PolicyDefault,
		CheckpointPass:       max(pass, existing.CheckpointPass),
		NativeSessionID:      nativeSessionID,
		State:                state,
		Ready:                ready,
		CreatedAt:            createdAt,
		UpdatedAt:            now,
	}
}

func SaveSnapshotTx(ctx context.Context, tx *sql.Tx, wait api.ThreadMemberWait) error {
	if wait.WaitID == "" || wait.TurnID == "" || wait.ConversationID == "" || wait.WorkspaceID == "" || len(wait.InvocationIDs) == 0 {
		return ErrInvalid
	}
	if wait.Policy == "" {
		wait.Policy = PolicyDefault
	}
	if wait.State == "" {
		wait.State = StateWaiting
	}
	if wait.CreatedAt.IsZero() {
		wait.CreatedAt = time.Now().UTC()
	}
	wait.UpdatedAt = time.Now().UTC()
	return saveTx(ctx, tx, wait)
}

func OnReceiptRecordedTx(ctx context.Context, tx *sql.Tx, receipt api.CollaborationReceipt) error {
	if receipt.SourceTurnID == "" || receipt.InvocationID == "" {
		return nil
	}
	wait, found, err := loadByTurnTx(ctx, tx, receipt.SourceTurnID)
	if err != nil || !canRecordReceiptWait(wait, found, receipt) {
		return err
	}
	wait.InvocationIDs = mergeSortedIDs(wait.InvocationIDs, []string{receipt.InvocationID})
	wait.SatisfiedIDs = mergeSortedIDs(wait.SatisfiedIDs, []string{receipt.InvocationID})
	if receiptSatisfiesWait(wait, receipt.Status) {
		wait.Ready, wait.State = true, StateReady
	}
	wait.UpdatedAt = time.Now().UTC()
	return saveTx(ctx, tx, wait)
}

func canRecordReceiptWait(wait api.ThreadMemberWait, found bool, r api.CollaborationReceipt) bool {
	return found && (wait.State == StateWaiting || wait.State == StateReady) && wait.ConversationID == r.ConversationID
}

func receiptSatisfiesWait(wait api.ThreadMemberWait, status string) bool {
	return len(wait.SatisfiedIDs) >= len(wait.InvocationIDs) || status == "failed" || status == "input_required"
}

func waitReadyFromState(urgent, active bool, satisfied, wanted []string) bool {
	return urgent || len(satisfied) >= len(wanted) || !active
}

func FilterReadyReceiptsTx(ctx context.Context, tx *sql.Tx, convID string, receipts []api.CollaborationReceipt) ([]api.CollaborationReceipt, error) {
	if len(receipts) == 0 {
		return receipts, nil
	}
	blocked, err := blockedWaitSourcesTx(ctx, tx, convID, receipts)
	if err != nil || len(blocked) == 0 {
		return receipts, err
	}
	out := make([]api.CollaborationReceipt, 0, len(receipts))
	for _, r := range receipts {
		if !blocked[r.SourceTurnID] {
			out = append(out, r)
		}
	}
	return out, nil
}

func blockedWaitSourcesTx(ctx context.Context, tx *sql.Tx, convID string, receipts []api.CollaborationReceipt) (map[string]bool, error) {
	seen := make(map[string]bool)
	blocked := make(map[string]bool)
	for _, r := range receipts {
		if seen[r.SourceTurnID] {
			continue
		}
		seen[r.SourceTurnID] = true
		waitBlocked, err := isSourceWaitBlockedTx(ctx, tx, convID, r.SourceTurnID)
		if err != nil {
			return nil, err
		}
		if waitBlocked {
			blocked[r.SourceTurnID] = true
		}
	}
	return blocked, nil
}

func isSourceWaitBlockedTx(ctx context.Context, tx *sql.Tx, convID, source string) (bool, error) {
	wait, found, err := loadByTurnTx(ctx, tx, source)
	if err != nil || !isWaitingForConversation(wait, found, convID) {
		return false, err
	}
	satisfied, urgent, err := pendingReceiptStateTx(ctx, tx, convID, source, wait.InvocationIDs)
	if err != nil {
		return false, err
	}
	active, err := hasActiveMembersTx(ctx, tx, convID, source, wait.InvocationIDs, satisfied)
	if err != nil {
		return false, err
	}
	if waitReadyFromState(urgent, active, satisfied, wait.InvocationIDs) {
		wait.SatisfiedIDs, wait.Ready, wait.State, wait.UpdatedAt = satisfied, true, StateReady, time.Now().UTC()
		return false, saveTx(ctx, tx, wait)
	}
	return true, nil
}

func isWaitingForConversation(wait api.ThreadMemberWait, found bool, convID string) bool {
	return found && wait.ConversationID == convID && wait.State == StateWaiting && !wait.Ready
}

func CloseConsumedTx(ctx context.Context, tx *sql.Tx, convID, resumeTurnID string, receipts []api.CollaborationReceipt) error {
	seen := make(map[string]bool)
	now := time.Now().UTC()
	for _, r := range receipts {
		if r.SourceTurnID == "" || seen[r.SourceTurnID] {
			continue
		}
		seen[r.SourceTurnID] = true
		wait, found, err := loadByTurnTx(ctx, tx, r.SourceTurnID)
		if err != nil {
			return err
		}
		if !found || wait.ConversationID != convID || (wait.State != StateWaiting && wait.State != StateReady) {
			continue
		}
		wait.State, wait.Ready, wait.ResumeTurnID, wait.UpdatedAt = StateResumed, true, resumeTurnID, now
		if err = saveTx(ctx, tx, wait); err != nil {
			return err
		}
	}
	return nil
}

func CancelOpenForConversationTx(ctx context.Context, tx *sql.Tx, convID string) error {
	waits, err := loadOpenConversationWaitsTx(ctx, tx, convID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, w := range waits {
		w.State, w.UpdatedAt = StateCancelled, now
		if err = saveTx(ctx, tx, w); err != nil {
			return err
		}
	}
	return nil
}

func loadOpenConversationWaitsTx(ctx context.Context, tx *sql.Tx, convID string) ([]api.ThreadMemberWait, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM thread_member_waits WHERE conversation=? AND state IN ('waiting','ready')`, convID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var waits []api.ThreadMemberWait
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var w api.ThreadMemberWait
		if json.Unmarshal(raw, &w) != nil {
			return nil, ErrInvalid
		}
		waits = append(waits, w)
	}
	return waits, rows.Err()
}

func GetByTurnTx(ctx context.Context, q Queryer, ws, convID, turnID string) (api.ThreadMemberWait, error) {
	wait, found, err := loadByTurnTx(ctx, q, turnID)
	if err != nil {
		return api.ThreadMemberWait{}, err
	}
	if !found || wait.WorkspaceID != ws || wait.ConversationID != convID {
		return api.ThreadMemberWait{}, ErrNotFound
	}
	return wait, nil
}

func HasOpenForGenerationTx(ctx context.Context, q Queryer, convID string, generation uint64) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM thread_member_waits WHERE conversation=? AND execution_generation=? AND state IN ('waiting','ready')`, convID, generation).Scan(&count)
	return count > 0, err
}

func FormatResumeContext(th api.Thread) string {
	var b strings.Builder
	b.WriteString("\n\n当前为异步成员等待后的自动续跑回合。请基于已保存的工作区产物与本批成员回执继续推进；严禁盲目重放已完成或结果未知的非幂等外部副作用。")
	if th.WorkItemID != "" {
		fmt.Fprintf(&b, "\n工作版本：workItemId=%s executionGeneration=%d requirementsRevision=%d", th.WorkItemID, th.ExecutionGeneration, th.RequirementsRevision)
	}
	return b.String()
}

func CloseBatchTx(ctx context.Context, tx *sql.Tx, convID, resumeTurnID string, receipts []api.CollaborationReceipt) (api.Thread, bool, error) {
	if err := CloseConsumedTx(ctx, tx, convID, resumeTurnID, receipts); err != nil {
		return api.Thread{}, false, err
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM project_threads WHERE id=?`, convID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Thread{}, false, nil
	}
	if err != nil {
		return api.Thread{}, false, err
	}
	var th api.Thread
	if json.Unmarshal(raw, &th) != nil {
		return api.Thread{}, false, ErrInvalid
	}
	return th, true, nil
}

func LatestTurnTx(ctx context.Context, q Queryer, convID string, generation uint64) (api.Turn, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT document FROM turns WHERE conversation=? ORDER BY ordinal DESC`, convID)
	if err != nil {
		return api.Turn{}, false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return api.Turn{}, false, err
		}
		var t api.Turn
		if json.Unmarshal(raw, &t) != nil {
			return api.Turn{}, false, ErrInvalid
		}
		if t.ExecutionGeneration == generation {
			return t, true, nil
		}
	}
	return api.Turn{}, false, rows.Err()
}

func EnsureWaitForYieldedTx(ctx context.Context, tx *sql.Tx, turn api.Turn, raw json.RawMessage) error {
	_, found, err := loadByTurnTx(ctx, tx, turn.ID)
	if err != nil || found {
		return err
	}
	if len(raw) == 0 {
		return ErrNotFound
	}
	var snap api.ThreadMemberWait
	if json.Unmarshal(raw, &snap) != nil || snap.TurnID != turn.ID || snap.ConversationID != turn.ConversationID || snap.WorkspaceID != turn.WorkspaceID {
		return ErrConflict
	}
	return SaveSnapshotTx(ctx, tx, snap)
}

func ApplyOverviewWaitTx(ctx context.Context, q Queryer, th api.Thread, turns []api.Turn, o *api.ThreadOverview) (bool, error) {
	if len(turns) == 0 || overviewStateTakesPrecedence(o.ExecutionState) {
		return false, nil
	}
	open, err := HasOpenForGenerationTx(ctx, q, th.ID, th.ExecutionGeneration)
	if err != nil {
		return false, err
	}
	if turns[len(turns)-1].Status != "yielded" && !open {
		return false, nil
	}
	o.ExecutionState, o.BoardColumn = "waiting_members", "progress"
	return true, nil
}

func overviewStateTakesPrecedence(state string) bool {
	switch state {
	case "running", "queued", "waiting_input", "cancel_requested", "cancelled", "failed":
		return true
	default:
		return false
	}
}
