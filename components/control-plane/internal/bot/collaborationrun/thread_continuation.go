package collaborationrun

import (
	"context"
	"errors"
	"sort"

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
