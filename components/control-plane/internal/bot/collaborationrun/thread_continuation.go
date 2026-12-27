package collaborationrun

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

type ThreadContinuationReceipt struct {
	ReceiptID    string
	SourceTurnID string
}

func (s *Service) RegisterThreadContinuation(ctx context.Context, principal identity.Principal, rootID, batchID string, receipts []ThreadContinuationReceipt) (ContinuationTicket, error) {
	if !validID(batchID) || !validThreadContinuationReceipts(receipts) {
		return ContinuationTicket{}, ErrInvalid
	}
	root, err := s.ownedRoot(ctx, principal, rootID, false)
	if err != nil {
		return ContinuationTicket{}, err
	}
	return s.repo.RegisterContinuation(ctx, RegisterContinuationInput{ID: batchID, RootID: root.ID, ThreadReceipts: receipts, Owner: s.owner, LeaseTTL: s.leaseTTL})
}

func validThreadContinuationReceipts(receipts []ThreadContinuationReceipt) bool {
	if len(receipts) == 0 || len(receipts) > MaxParticipants*8 {
		return false
	}
	seen := make(map[string]bool, len(receipts))
	for _, receipt := range receipts {
		if !validID(receipt.ReceiptID) || !validID(receipt.SourceTurnID) || seen[receipt.ReceiptID] {
			return false
		}
		seen[receipt.ReceiptID] = true
	}
	return true
}

func continuationRegistrationDigest(in RegisterContinuationInput) string {
	if len(in.ThreadReceipts) == 0 {
		return continuationDigest(in.DelegationIDs)
	}
	receipts := append([]ThreadContinuationReceipt(nil), in.ThreadReceipts...)
	sort.Slice(receipts, func(i, j int) bool { return receipts[i].ReceiptID < receipts[j].ReceiptID })
	values := []string{"project-thread-continuation"}
	for _, receipt := range receipts {
		values = append(values, receipt.ReceiptID, receipt.SourceTurnID)
	}
	return digestOf(values...)
}

func registerThreadContinuationReceipts(ctx context.Context, tx pgx.Tx, root Root, in RegisterContinuationInput) error {
	if len(in.ThreadReceipts) == 0 {
		return nil
	}
	if len(in.DelegationIDs) != 0 || !validThreadContinuationReceipts(in.ThreadReceipts) {
		return ErrInvalid
	}
	for _, receipt := range in.ThreadReceipts {
		if err := registerThreadContinuationReceipt(ctx, tx, root, in.ID, receipt); err != nil {
			return err
		}
	}
	return nil
}

func registerThreadContinuationReceipt(ctx context.Context, tx pgx.Tx, root Root, batch string, receipt ThreadContinuationReceipt) error {
	var allowed bool
	err := tx.QueryRow(ctx, `SELECT $2 = source_turn_id OR EXISTS (
		SELECT 1 FROM collaboration_coordinator_activations a WHERE a.root_id=$1 AND a.native_turn_id=$2)
		FROM collaboration_roots WHERE id=$1`, root.ID, receipt.SourceTurnID).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	_, err = tx.Exec(ctx, `INSERT INTO collaboration_thread_continuation_receipts(receipt_id,continuation_id,root_id,source_turn_id) VALUES($1,$2,$3,$4)`, receipt.ReceiptID, batch, root.ID, receipt.SourceTurnID)
	if code, _ := constraintOf(err); code == "23505" {
		return ErrAlreadyConsumed
	}
	return err
}

// ThreadSourceRoot 不按活跃状态过滤，暂停和停止的 Work 仍保留其来源屏障。
func (r *PostgresRepository) ThreadSourceRoot(ctx context.Context, owner, workspace, conversation, source string) (Root, error) {
	if !validID(owner) || !validID(workspace) || !validID(conversation) || !validID(source) {
		return Root{}, ErrInvalid
	}
	ids, err := scanIDs(ctx, r.pool, `SELECT r.id FROM collaboration_roots r
		WHERE r.owner_user_id=$1 AND r.workspace_id=$2 AND r.conversation_id=$3
		AND (r.source_turn_id=$4 OR EXISTS(SELECT 1 FROM collaboration_coordinator_activations a WHERE a.root_id=r.id AND a.native_turn_id=$4))
		ORDER BY r.id`, owner, workspace, conversation, source)
	if err != nil {
		return Root{}, err
	}
	if len(ids) == 0 {
		return Root{}, ErrNotFound
	}
	if len(ids) != 1 {
		return Root{}, ErrAmbiguousWork
	}
	root, err := r.GetRoot(ctx, ids[0])
	if errors.Is(err, pgx.ErrNoRows) {
		return Root{}, ErrNotFound
	}
	return root, err
}

func fillYieldParentExecutionTx(ctx context.Context, tx pgx.Tx, in *SettleYieldedThreadInput) error {
	if in.ParentRootIDVal != "" && in.ThreadExecutionID != "" {
		return nil
	}
	var execID, parentRootID, parentConvID, sourceTurnID string
	err := tx.QueryRow(ctx, `SELECT id,root_id,parent_conversation_id,source_turn_id FROM collaboration_thread_executions WHERE owner_user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND turn_id=$4 LIMIT 1`, in.OwnerUserID, in.WorkspaceID, in.ConversationID, in.TurnID).Scan(&execID, &parentRootID, &parentConvID, &sourceTurnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if in.ThreadExecutionID == "" {
		in.ThreadExecutionID = execID
	}
	if in.ParentRootIDVal == "" {
		in.ParentRootIDVal = parentRootID
	}
	if in.ParentConversationID == "" {
		in.ParentConversationID = parentConvID
	}
	if in.SourceTurnID == "" {
		in.SourceTurnID = sourceTurnID
	}
	return nil
}

func (r *PostgresRepository) PrepareThreadWaitWake(ctx context.Context, in PrepareThreadWaitWakeInput) (ThreadMemberWait, bool, error) {
	var out ThreadMemberWait
	var allowed bool
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		w, err := scanThreadMemberWait(tx.QueryRow(ctx, `SELECT `+threadMemberWaitColumns+` FROM collaboration_thread_member_waits WHERE wait_id=$1`, in.WaitID))
		if err != nil {
			return err
		}
		parentRoot, memberRoot, err := r.lockTwoRoots(ctx, tx, w.ParentRootID, w.MemberRootID)
		if err != nil {
			return err
		}
		w, err = scanThreadMemberWait(tx.QueryRow(ctx, `SELECT `+threadMemberWaitColumns+` FROM collaboration_thread_member_waits WHERE wait_id=$1 FOR UPDATE`, in.WaitID))
		if err != nil {
			return err
		}
		out, allowed, err = r.prepareWaitWakeTx(ctx, tx, parentRoot, memberRoot, w, in)
		return err
	})
	return out, allowed, err
}

func (r *PostgresRepository) prepareWaitWakeTx(ctx context.Context, tx pgx.Tx, parentRoot, memberRoot Root, w ThreadMemberWait, in PrepareThreadWaitWakeInput) (ThreadMemberWait, bool, error) {
	if w.State == MemberWaitResuming && w.ContinuationID == in.ContinuationID {
		return w, true, nil
	}
	if w.State != MemberWaitWaiting {
		return w, false, nil
	}
	now, err := r.txNow(ctx, tx)
	if err != nil {
		return w, false, err
	}
	if parentRoot.State != RootActive || memberRoot.State != RootActive {
		return w, false, cancelWaitLockedTx(ctx, tx, w, "root_stopped", now)
	}
	return advanceWaitWakeTx(ctx, tx, w, in, now)
}

func advanceWaitWakeTx(ctx context.Context, tx pgx.Tx, w ThreadMemberWait, in PrepareThreadWaitWakeInput, now time.Time) (ThreadMemberWait, bool, error) {
	nextNoProg := w.NoProgressWakes
	if !in.HasProgress {
		nextNoProg++
	}
	if !now.Before(w.DeadlineAt) || nextNoProg > MaxMemberWaitNoProgress {
		reason := "wait_deadline_exceeded"
		if nextNoProg > MaxMemberWaitNoProgress {
			reason = "no_progress_wake_limit"
		}
		_, err := tx.Exec(ctx, `UPDATE collaboration_thread_member_waits SET state='expired',last_error=$2,updated_at=$3 WHERE wait_id=$1`, w.WaitID, reason, now)
		return w, false, err
	}
	nextRev := w.WakeRevision + 1
	if err := recordWaitWakeItemsTx(ctx, tx, w.WaitID, nextRev, in, now); err != nil {
		return w, false, err
	}
	out, err := scanThreadMemberWait(tx.QueryRow(ctx, `UPDATE collaboration_thread_member_waits SET state='resuming',wake_revision=$2,no_progress_wakes=$3,continuation_id=$4,updated_at=$5 WHERE wait_id=$1 RETURNING `+threadMemberWaitColumns, w.WaitID, nextRev, nextNoProg, in.ContinuationID, now))
	return out, err == nil, err
}

func recordWaitWakeItemsTx(ctx context.Context, tx pgx.Tx, waitID string, nextRev int, in PrepareThreadWaitWakeInput, now time.Time) error {
	if _, err := tx.Exec(ctx, `INSERT INTO collaboration_thread_wait_wakes(wait_id,wake_revision,continuation_id,state,created_at,updated_at) VALUES($1,$2,$3,'resuming',$4,$4) ON CONFLICT(continuation_id) DO NOTHING`, waitID, nextRev, in.ContinuationID, now); err != nil {
		return err
	}
	for _, c := range in.Consumptions {
		if _, err := tx.Exec(ctx, `INSERT INTO collaboration_thread_wait_consumptions(wait_id,delegation_id,result_seq,wake_revision,continuation_id,created_at) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, waitID, c.DelegationID, c.ResultSeq, nextRev, in.ContinuationID, now); err != nil {
			return err
		}
	}
	return nil
}

func cancelWaitLockedTx(ctx context.Context, tx pgx.Tx, w ThreadMemberWait, reason string, now time.Time) error {
	if _, err := tx.Exec(ctx, `UPDATE collaboration_thread_member_waits SET state='cancelled',last_error=$2,updated_at=$3 WHERE wait_id=$1`, w.WaitID, reason, now); err != nil {
		return err
	}
	if err := finalizeIfDrained(ctx, tx, w.MemberRootID, now); err != nil {
		return err
	}
	if w.ParentRootID != "" && w.ParentRootID != w.MemberRootID {
		return finalizeIfDrained(ctx, tx, w.ParentRootID, now)
	}
	return nil
}

type WaitReceiptRef struct {
	InvocationID string
	Status       string
}

func (r *PostgresRepository) StopChildMemberRoots(ctx context.Context, parentRootID, reason string) error {
	childIDs, err := r.OpenChildMemberRoots(ctx, parentRootID)
	if err != nil {
		return err
	}
	var joined error
	for _, childID := range childIDs {
		_, _, stopErr := r.RequestStop(ctx, childID, StopCancel, reason)
		joined = errors.Join(joined, stopErr)
	}
	return joined
}

func (r *PostgresRepository) ReserveWaitResumeSlot(ctx context.Context, root Root, parent CoordinatorActivation, turnID string) error {
	if parent.ContinuationID == "" {
		return nil
	}
	wait, err := r.WaitByContinuation(ctx, parent.ContinuationID)
	if errors.Is(err, ErrNotFound) || (err == nil && wait.ParentRootID == "") {
		return nil
	}
	if err != nil || wait.State != MemberWaitResuming {
		return err
	}
	execID := "thread-resume-" + digestOf(root.OwnerUserID, root.WorkspaceID, parent.InvocationID)[:32]
	exec, err := r.RegisterThreadExecution(ctx, ThreadExecution{
		ID: execID, RootID: wait.ParentRootID, OwnerUserID: root.OwnerUserID, WorkspaceID: root.WorkspaceID,
		ParentConversationID: wait.ParentConversationID, SourceTurnID: wait.SourceTurnID,
		ConversationID: root.ConversationID, TurnID: turnID, StartKey: "wait-resume-" + parent.InvocationID,
		RequestDigest: digestOf(wait.WaitID, parent.ContinuationID, turnID),
		WorkItemID:    wait.WorkItemID, ExecutionGeneration: wait.ExecutionGeneration, RequirementsRevision: wait.RequirementsRevision,
		Target: parent.Target,
	})
	if err != nil {
		return err
	}
	return r.BindThreadWaitResumeExecution(ctx, wait.WaitID, parent.ContinuationID, exec.ID, turnID)
}

func (r *PostgresRepository) MarkWaitResumeAccepted(ctx context.Context, parent CoordinatorActivation, turnID string) error {
	if parent.ContinuationID == "" {
		return nil
	}
	wait, err := r.WaitByContinuation(ctx, parent.ContinuationID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = r.markResumeExecutionAccepted(ctx, wait.ResumeExecutionID); err != nil {
		return err
	}
	return r.ConfirmThreadWaitResumed(ctx, parent.ContinuationID, turnID)
}

func (r *PostgresRepository) markResumeExecutionAccepted(ctx context.Context, execID string) error {
	if execID == "" {
		return nil
	}
	exec, err := r.ThreadExecution(ctx, execID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || exec.State == ThreadTerminal || exec.State == ThreadAccepted {
		return err
	}
	_, err = r.MarkThreadExecution(ctx, exec.ID, exec.Revision, ThreadAccepted)
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (r *PostgresRepository) CancelWaitForContinuation(ctx context.Context, continuationID, reason string) error {
	if continuationID == "" {
		return nil
	}
	wait, err := r.WaitByContinuation(ctx, continuationID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.CancelThreadWaitByID(ctx, wait.WaitID, reason)
}

func (r *PostgresRepository) GateMemberWaitWake(ctx context.Context, rootID string, wait ThreadMemberWait, continuationID string, receipts []WaitReceiptRef) (bool, error) {
	consumptions := make([]ThreadWaitConsumption, 0, len(receipts))
	for _, receipt := range receipts {
		d, err := r.GetDelegation(ctx, receipt.InvocationID)
		if err != nil {
			return true, err
		}
		if d.RootID != rootID {
			return true, ErrForbidden
		}
		seq := d.CompletionID
		if seq == "" {
			seq = "input:" + receipt.Status
		}
		consumptions = append(consumptions, ThreadWaitConsumption{DelegationID: d.ID, ResultSeq: seq})
	}
	hasProgress := wait.WaitRound == 1 || len(receipts) > 0
	_, allowed, err := r.PrepareThreadWaitWake(ctx, PrepareThreadWaitWakeInput{
		WaitID: wait.WaitID, ContinuationID: continuationID, Consumptions: consumptions, HasProgress: hasProgress,
	})
	return !allowed || err != nil, err
}
