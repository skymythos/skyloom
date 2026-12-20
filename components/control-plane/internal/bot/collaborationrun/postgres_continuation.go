package collaborationrun

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

type Continuation struct {
	ID            string
	RootID        string
	State         ContinuationState
	Fence         int64
	LeaseOwner    string
	LeaseUntil    time.Time
	Attempts      int
	TurnRef       string
	DelegationIDs []string
}

type RegisterContinuationInput struct {
	ThreadReceipts []ThreadContinuationReceipt
	ID             string
	RootID         string
	DelegationIDs  []string
	Owner          string
	LeaseTTL       time.Duration
}

// ContinuationTicket says whether the caller now owns the submit step.
type ContinuationTicket struct {
	Continuation Continuation
	Claimed      bool
}

func continuationDigest(ids []string) string {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	return digestOf(append([]string{"continuation"}, sorted...)...)
}

const continuationColumns = `id, root_id, state, fence, lease_owner, lease_until, attempts, turn_ref`

func scanContinuation(row pgx.Row) (Continuation, error) {
	var c Continuation
	var state string
	err := row.Scan(&c.ID, &c.RootID, &state, &c.Fence, &c.LeaseOwner, &c.LeaseUntil, &c.Attempts, &c.TurnRef)
	c.State = ContinuationState(state)
	c.LeaseUntil = c.LeaseUntil.UTC()
	return c, err
}

func continuationItems(ctx context.Context, q queryer, id string) ([]string, error) {
	return scanIDs(ctx, q, `SELECT delegation_id FROM collaboration_continuation_items WHERE continuation_id = $1 ORDER BY delegation_id`, id)
}

// RegisterContinuation is phase one of the two-phase continuation protocol. It
// atomically counts the continuation, binds every result to at most one
// continuation and claims the submit lease. If the process dies before
// ConfirmContinuation, the lease expires and a later Register or
// ClaimContinuations recovers it, so a crash between register and submit never
// swallows the continuation. A replay never re-grants an unexpired lease.
func (r *PostgresRepository) RegisterContinuation(ctx context.Context, in RegisterContinuationInput) (ContinuationTicket, error) {
	if len(in.ThreadReceipts) > 0 && (len(in.DelegationIDs) > 0 || !validThreadContinuationReceipts(in.ThreadReceipts)) {
		return ContinuationTicket{}, ErrInvalid
	}
	var ticket ContinuationTicket
	digest := continuationRegistrationDigest(in)
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		var existingDigest string
		existing, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id = $1 FOR UPDATE`, in.ID))
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if exists {
			if err := tx.QueryRow(ctx, `SELECT digest FROM collaboration_continuations WHERE id = $1`, in.ID).Scan(&existingDigest); err != nil {
				return err
			}
			if existing.RootID != root.ID || existingDigest != digest {
				return ErrIdempotencyConflict
			}
			existing.DelegationIDs, err = continuationItems(ctx, tx, in.ID)
			if err != nil {
				return err
			}
			if existing.State != ContinuationSubmitting {
				ticket = ContinuationTicket{Continuation: existing}
				return nil
			}
			if root.State == RootPaused && !root.deadlineExpired(now) {
				return ErrRootNotActive
			}
			if root.State != RootActive || root.AdmissionBlocked || root.deadlineExpired(now) {
				if _, err := tx.Exec(ctx, `UPDATE collaboration_continuations SET state = 'suppressed', updated_at = $2 WHERE id = $1`, in.ID, now); err != nil {
					return err
				}
				existing.State = ContinuationSuppressed
				ticket = ContinuationTicket{Continuation: existing}
				return nil
			}
			if existing.LeaseUntil.After(now) {
				return ErrLeaseHeld
			}
			claimed, err := scanContinuation(tx.QueryRow(ctx, `UPDATE collaboration_continuations SET fence = fence + 1, lease_owner = $2, lease_until = $3,
                attempts = attempts + 1, updated_at = $4 WHERE id = $1 RETURNING `+continuationColumns, in.ID, in.Owner, now.Add(in.LeaseTTL), now))
			if err != nil {
				return err
			}
			claimed.DelegationIDs = existing.DelegationIDs
			ticket = ContinuationTicket{Continuation: claimed, Claimed: true}
			return nil
		}
		if root.State != RootActive {
			return ErrRootNotActive
		}
		if root.deadlineExpired(now) {
			return ErrDeadlineExceeded
		}
		if root.AdmissionBlocked {
			return ErrAdmissionBlocked
		}
		if root.Limits.BudgetMode != BudgetNone && root.ContinuationCount >= root.Limits.MaxContinuations {
			return ErrContinuationLimit
		}
		if _, err := tx.Exec(ctx, `INSERT INTO collaboration_continuations (id, root_id, digest, state, fence, lease_owner, lease_until, attempts, created_at, updated_at)
            VALUES ($1,$2,$3,'submitting',1,$4,$5,1,$6,$6)`, in.ID, root.ID, digest, in.Owner, now.Add(in.LeaseTTL), now); err != nil {
			return err
		}
		for _, delegationID := range in.DelegationIDs {
			d, err := getDelegation(ctx, tx, delegationID, "")
			if err != nil || d.RootID != root.ID {
				return fmt.Errorf("%w: continuation delegation", ErrNotFound)
			}
			var key string
			switch {
			case d.State.RealTerminal():
				key = "completion:" + d.CompletionID
			case d.State == DelegationWaitingInput:
				key = fmt.Sprintf("input:%d", d.WaitSeq)
			default:
				return fmt.Errorf("%w: delegation %s has no result yet", ErrConflict, delegationID)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO collaboration_continuation_items (continuation_id, delegation_id, result_key) VALUES ($1,$2,$3)`, in.ID, delegationID, key); err != nil {
				if code, _ := constraintOf(err); code == "23505" {
					return ErrAlreadyConsumed
				}
				return err
			}
		}
		if err := registerThreadContinuationReceipts(ctx, tx, root, in); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_roots SET continuation_count = continuation_count + 1, revision = revision + 1, updated_at = $2 WHERE id = $1`, root.ID, now); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, root.ID, "", "continuation.registered:"+in.ID, "continuation.registered", continuationRegisteredEvent{ID: in.ID, Results: len(in.DelegationIDs) + len(in.ThreadReceipts)}, now); err != nil {
			return err
		}
		created, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id = $1`, in.ID))
		if err != nil {
			return err
		}
		created.DelegationIDs = append([]string(nil), in.DelegationIDs...)
		sort.Strings(created.DelegationIDs)
		ticket = ContinuationTicket{Continuation: created, Claimed: true}
		return nil
	})
	return ticket, err
}

// ConfirmContinuation is phase two: it records that the submit succeeded. It is
// a leased write (fence and unexpired lease at the trusted time). If the lease
// ran out first, the confirm is refused and the recovery path re-submits with
// the same idempotency key, which is the at-least-once contract.
func (r *PostgresRepository) ConfirmContinuation(ctx context.Context, id string, fence int64, turnRef string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		c, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if c.State == ContinuationSubmitted {
			return nil
		}
		if c.State != ContinuationSubmitting || c.Fence != fence {
			return ErrFenceMismatch
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if !now.Before(c.LeaseUntil) {
			return ErrLeaseExpired
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_continuations SET state = 'submitted', turn_ref = $2, updated_at = $3 WHERE id = $1`, id, turnRef, now)
		return err
	})
}

type ContinuationClaim struct {
	Continuation Continuation
	Root         Root
}

// ContinuationPermit 在发送前重新核对已持久的根和续聊；可信时钟在取锁后读取。
func (r *PostgresRepository) ContinuationPermit(ctx context.Context, id string, fence int64) (ContinuationPermit, error) {
	var permit ContinuationPermit
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		var rootID string
		if err := tx.QueryRow(ctx, `SELECT root_id FROM collaboration_continuations WHERE id = $1`, id).Scan(&rootID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		c, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id = $1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if c.State != ContinuationSubmitting || c.Fence != fence {
			return ErrFenceMismatch
		}
		if !now.Before(c.LeaseUntil) {
			return ErrLeaseExpired
		}
		if root.State != RootActive || root.AdmissionBlocked || root.deadlineExpired(now) {
			return ErrRootNotActive
		}
		expires := c.LeaseUntil
		if root.Limits.BudgetMode != BudgetNone && root.DeadlineAt.Before(expires) {
			expires = root.DeadlineAt
		}
		permit = ContinuationPermit{ID: id, RootID: root.ID, RootRevision: root.Revision, Fence: fence, ExpiresAt: expires}
		return nil
	})
	return permit, err
}

// ClaimContinuations recovers continuations whose submit lease expired. A root
// that is no longer active (or is blocked) suppresses the continuation instead:
// a late result never restarts a stopped root.
func (r *PostgresRepository) ClaimContinuations(ctx context.Context, owner string, ttl time.Duration, limit int) ([]ContinuationClaim, error) {
	var claims []ContinuationClaim
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		claims = nil
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		ids, err := scanIDs(ctx, tx, `SELECT id FROM collaboration_continuations WHERE state = 'submitting' AND lease_until <= $1 ORDER BY lease_until, id LIMIT $2 FOR UPDATE SKIP LOCKED`, now, limit)
		if err != nil {
			return err
		}
		for _, id := range ids {
			c, err := scanContinuation(tx.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id = $1`, id))
			if err != nil {
				return err
			}
			root, err := getRoot(ctx, tx, c.RootID, "")
			if err != nil {
				return err
			}
			if root.State == RootPaused && !root.deadlineExpired(now) {
				continue
			}
			if root.State != RootActive || root.AdmissionBlocked || root.deadlineExpired(now) {
				if _, err := tx.Exec(ctx, `UPDATE collaboration_continuations SET state = 'suppressed', updated_at = $2 WHERE id = $1`, id, now); err != nil {
					return err
				}
				continue
			}
			claimed, err := scanContinuation(tx.QueryRow(ctx, `UPDATE collaboration_continuations SET fence = fence + 1, lease_owner = $2, lease_until = $3,
                attempts = attempts + 1, updated_at = $4 WHERE id = $1 RETURNING `+continuationColumns, id, owner, now.Add(ttl), now))
			if err != nil {
				return err
			}
			claimed.DelegationIDs, err = continuationItems(ctx, tx, id)
			if err != nil {
				return err
			}
			claims = append(claims, ContinuationClaim{Continuation: claimed, Root: root})
		}
		return nil
	})
	return claims, err
}

func (r *PostgresRepository) GetContinuation(ctx context.Context, id string) (Continuation, error) {
	c, err := scanContinuation(r.pool.QueryRow(ctx, `SELECT `+continuationColumns+` FROM collaboration_continuations WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Continuation{}, ErrNotFound
	}
	if err != nil {
		return Continuation{}, err
	}
	c.DelegationIDs, err = continuationItems(ctx, r.pool, id)
	return c, err
}
