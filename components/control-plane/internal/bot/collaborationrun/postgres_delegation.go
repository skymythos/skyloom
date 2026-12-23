package collaborationrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const delegationColumns = `id, root_id, task_id, kind, COALESCE(rework_of, ''), depth, coordinator_id, target_session_id, target_agent_id,
    request_digest, input_sha256, state, slot_held, fence, lease_owner, lease_until, execution_id, COALESCE(completion_id, ''), wait_seq,
    exec_kind, exec_id, exec_generation, reserved_tokens, reserved_cost_micros, settled_tokens, settled_cost_micros, overage_tokens,
    overage_cost_micros, usage_known, reported_tokens, reported_cost_micros, reported_currency, usage_anomaly, cancel_requested_at,
    attempts, last_error, created_at, updated_at, terminal_at, enforcement,source_turn_id,requirement_revision,binding_revision`

func scanDelegation(row pgx.Row) (Delegation, error) {
	var d Delegation
	var kind, state, execKind string
	var proof []byte
	err := row.Scan(&d.ID, &d.RootID, &d.TaskID, &kind, &d.ReworkOf, &d.Depth, &d.CoordinatorID, &d.TargetSessionID, &d.TargetAgentID,
		&d.RequestDigest, &d.InputSHA256, &state, &d.SlotHeld, &d.Fence, &d.LeaseOwner, &d.LeaseUntil, &d.ExecutionID, &d.CompletionID,
		&d.WaitSeq, &execKind, &d.Execution.ID, &d.Execution.Generation, &d.ReservedTokens, &d.ReservedCostMicros, &d.SettledTokens,
		&d.SettledCostMicros, &d.OverageTokens, &d.OverageCostMicros, &d.UsageKnown, &d.ReportedTokens, &d.ReportedCostMicros,
		&d.ReportedCurrency, &d.UsageAnomaly, &d.CancelRequestedAt, &d.Attempts, &d.LastError, &d.CreatedAt, &d.UpdatedAt, &d.TerminalAt, &proof, &d.SourceTurnID, &d.RequirementRevision, &d.BindingRevision)
	if err != nil {
		return Delegation{}, err
	}
	if len(proof) > 0 {
		if err := json.Unmarshal(proof, &d.Enforcement); err != nil {
			return Delegation{}, ErrEnforcementUnavailable
		}
	}
	d.Kind = DelegationKind(kind)
	d.State = DelegationState(state)
	if !d.State.Known() {
		return Delegation{}, fmt.Errorf("%w: unknown delegation state %q", ErrInvalid, state)
	}
	d.Execution.Kind = ExecutionTargetKind(execKind)
	d.LeaseUntil = d.LeaseUntil.UTC()
	d.CreatedAt = d.CreatedAt.UTC()
	d.UpdatedAt = d.UpdatedAt.UTC()
	if d.CancelRequestedAt != nil {
		t := d.CancelRequestedAt.UTC()
		d.CancelRequestedAt = &t
	}
	if d.TerminalAt != nil {
		t := d.TerminalAt.UTC()
		d.TerminalAt = &t
	}
	return d, nil
}

func getDelegation(ctx context.Context, q queryer, id, lock string) (Delegation, error) {
	d, err := scanDelegation(q.QueryRow(ctx, `SELECT `+delegationColumns+` FROM collaboration_delegations WHERE id = $1`+lock, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Delegation{}, ErrNotFound
	}
	return d, err
}

func delegationRoot(ctx context.Context, q queryer, id string) (string, error) {
	var rootID string
	err := q.QueryRow(ctx, `SELECT root_id FROM collaboration_delegations WHERE id = $1`, id).Scan(&rootID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return rootID, err
}

func (r *PostgresRepository) GetDelegation(ctx context.Context, id string) (Delegation, error) {
	return getDelegation(ctx, r.pool, id, "")
}

func (r *PostgresRepository) ListDelegations(ctx context.Context, rootID string) ([]Delegation, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+delegationColumns+` FROM collaboration_delegations WHERE root_id = $1 ORDER BY created_at, id`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delegation
	for rows.Next() {
		d, err := scanDelegation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// leaseGuard is the write precondition for every leased mutation: the caller's
// fence must be the current fence AND the lease must still be unexpired at the
// trusted time read after the row locks. A fence nobody else has claimed yet is
// not enough once the lease has run out.
func leaseGuard(d Delegation, fence int64, now time.Time) error {
	if d.Fence != fence {
		return ErrFenceMismatch
	}
	if !now.Before(d.LeaseUntil) {
		return ErrLeaseExpired
	}
	return nil
}

// AdmitInput is one atomic admission request. Live is the verified current
// target; the repository compares it with the frozen participant.
type AdmitInput struct {
	SourceTurnID    string
	RootID          string
	DelegationID    string
	CoordinatorID   string
	TargetSessionID string
	InputSHA256     string
	RequestDigest   string
	ReworkOf        string
	Live            Participant
	// EnforcementExpiresAt is when the enforcement proof that justified this
	// admission stops being valid; it is re-checked after all locks are held.
	EnforcementExpiresAt time.Time
	Enforcement          EnforcementProof
	LeaseOwner           string
	LeaseTTL             time.Duration
}

type AdmitResult struct {
	Delegation Delegation
	Replayed   bool
}

func (r *PostgresRepository) Admit(ctx context.Context, in AdmitInput) (AdmitResult, error) {
	var result AdmitResult
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, in.RootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		existing, err := getDelegation(ctx, tx, in.DelegationID, "")
		if err == nil {
			if existing.RootID != root.ID || existing.RequestDigest != in.RequestDigest {
				return ErrIdempotencyConflict
			}
			result = AdmitResult{Delegation: existing, Replayed: true}
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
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
		if in.CoordinatorID != root.CoordinatorID {
			var isParticipant bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM collaboration_participants WHERE root_id = $1 AND agent_id = $2)`, root.ID, in.CoordinatorID).Scan(&isParticipant); err != nil {
				return err
			}
			if isParticipant {
				return ErrDepthExceeded
			}
			return ErrNotCoordinator
		}
		frozen, err := scanParticipant(tx.QueryRow(ctx, `SELECT `+participantColumns+` FROM collaboration_participants WHERE root_id = $1 AND session_id = $2`, root.ID, in.TargetSessionID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTargetNotInRoot
		}
		if err != nil {
			return err
		}
		if frozen.AgentID == root.CoordinatorID {
			return ErrSelfDelegation
		}
		if !frozen.AcceptsNewDelegation() {
			return ErrMembershipNotActive
		}
		if !in.Live.SameTarget(frozen) {
			return ErrTargetMismatch
		}
		scopes := scopesOf(root)
		if root.Limits.BudgetMode != BudgetNone {
			if err := ensureWindowUnits(ctx, tx, scopes, root.Limits.Currency, now); err != nil {
				if errors.Is(err, ErrCurrencyMismatch) {
					if aerr := addEvent(ctx, tx, root.ID, in.DelegationID, "currency-mismatch:"+in.DelegationID, "window.currency_mismatch",
						windowCurrencyMismatchEvent{Currency: root.Limits.Currency}, now); aerr != nil {
						return aerr
					}
					return &commitThen{err: ErrCurrencyMismatch}
				}
				return err
			}
		}
		kind, taskID := KindDelegate, in.DelegationID
		if in.ReworkOf != "" {
			original, err := getDelegation(ctx, tx, in.ReworkOf, " FOR UPDATE")
			if err != nil || original.RootID != root.ID {
				return fmt.Errorf("%w: rework original", ErrNotFound)
			}
			if !original.State.Terminal() {
				return fmt.Errorf("%w: rework original is still running", ErrConflict)
			}
			if original.TargetSessionID != in.TargetSessionID {
				return ErrTargetMismatch
			}
			var reworks int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM collaboration_delegations WHERE root_id = $1 AND task_id = $2 AND kind = 'rework'`, root.ID, original.TaskID).Scan(&reworks); err != nil {
				return err
			}
			if reworks >= root.Limits.MaxReworkPerTask {
				return ErrReworkLimit
			}
			kind, taskID = KindRework, original.TaskID
		}
		l := root.Limits
		if l.BudgetMode != BudgetNone && root.AdmittedCount >= l.MaxTotalDelegations {
			return ErrTotalDelegationLimit
		}
		if root.ActiveCount >= l.MaxConcurrency {
			return ErrConcurrencyLimit
		}
		if l.BudgetMode != BudgetNone {
			usedTokens, err := checkedAdd(root.ReservedTokens, root.SettledTokens)
			if err != nil {
				return err
			}
			if !fits(usedTokens, l.ReserveTokens, l.MaxTotalTokens) {
				return ErrTokenBudget
			}
			usedCost, err := checkedAdd(root.ReservedCostMicros, root.SettledCostMicros)
			if err != nil {
				return err
			}
			if !fits(usedCost, l.ReserveCostMicros, l.MaxTotalCostMicros) {
				return ErrCostBudget
			}
			if l.ReserveTokens > l.WindowMaxTokens || l.ReserveCostMicros > l.WindowMaxCostMicros {
				return ErrWindowLimit
			}
			for _, scope := range scopes {
				tag, err := tx.Exec(ctx, `INSERT INTO collaboration_window_usage AS u (scope_kind, scope_id, window_start, delegations, reserved_tokens, reserved_cost_micros)
                VALUES ($1,$2,$3,1,$4,$5)
                ON CONFLICT (scope_kind, scope_id, window_start) DO UPDATE SET delegations = u.delegations + 1,
                    reserved_tokens = u.reserved_tokens + EXCLUDED.reserved_tokens,
                    reserved_cost_micros = u.reserved_cost_micros + EXCLUDED.reserved_cost_micros
                WHERE u.delegations + 1 <= $6 AND u.reserved_tokens <= $7 - EXCLUDED.reserved_tokens
                  AND u.reserved_cost_micros <= $8 - EXCLUDED.reserved_cost_micros`,
					scope.kind, scope.id, windowStart(now), l.ReserveTokens, l.ReserveCostMicros, l.WindowMaxDelegations, l.WindowMaxTokens, l.WindowMaxCostMicros)
				if err != nil {
					return err
				}
				if tag.RowsAffected() == 0 {
					return ErrWindowLimit
				}
			}
		}
		// Every lock is held now. Re-read the trusted clock: a wait above must
		// not let an admission slip past the frozen deadline or an expired proof.
		now, err = r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if root.deadlineExpired(now) {
			return ErrDeadlineExceeded
		}
		if l.BudgetMode != BudgetNone {
			if in.EnforcementExpiresAt.IsZero() || !now.Before(in.EnforcementExpiresAt) {
				return ErrEnforcementUnavailable
			}
			if err := in.Enforcement.covers(frozen.Execution, rootLimits(root), now); err != nil {
				return err
			}
		}
		proof, err := json.Marshal(in.Enforcement)
		if err != nil {
			return ErrEnforcementUnavailable
		}
		tag, err := tx.Exec(ctx, `UPDATE collaboration_roots SET admitted_count = admitted_count + 1, active_count = active_count + 1,
            reserved_tokens = reserved_tokens + reserve_tokens, reserved_cost_micros = reserved_cost_micros + reserve_cost_micros,
            revision = revision + 1, updated_at = $2
            WHERE id = $1 AND state = 'active' AND NOT admission_blocked AND active_count < max_concurrency
 AND (budget_mode = 'none' OR ($2 < deadline_at AND admitted_count < max_total_delegations
 AND reserved_tokens + settled_tokens <= max_total_tokens - reserve_tokens
 AND reserved_cost_micros + settled_cost_micros <= max_total_cost_micros - reserve_cost_micros))`, root.ID, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("%w: admission guard rejected the row", ErrConflict)
		}
		var reworkOf any
		if in.ReworkOf != "" {
			reworkOf = in.ReworkOf
		}
		requirementRevision := root.RequirementRevision
		if requirementRevision == 0 {
			requirementRevision = 1
		}
		bindingRevision := frozen.BindingRevision
		if bindingRevision == 0 {
			bindingRevision = 1
		}
		if _, err := tx.Exec(ctx, `INSERT INTO collaboration_delegations (id, root_id, task_id, kind, rework_of, depth, coordinator_id, target_session_id,
            target_agent_id, request_digest, input_sha256, state, slot_held, fence, lease_owner, lease_until, exec_kind, exec_id, exec_generation,
            reserved_tokens, reserved_cost_micros, created_at, updated_at, enforcement, requirement_revision, binding_revision,source_turn_id)
            VALUES ($1,$2,$3,$4,$5,1,$6,$7,$8,$9,$10,'admitted',true,1,$11,$12,$13,$14,$15,$16,$17,$18,$18,$19,$20,$21,$22)`,
			in.DelegationID, root.ID, taskID, string(kind), reworkOf, root.CoordinatorID, in.TargetSessionID, frozen.AgentID, in.RequestDigest,
			in.InputSHA256, in.LeaseOwner, now.Add(in.LeaseTTL), string(frozen.Execution.Kind), frozen.Execution.ID, frozen.Execution.Generation,
			l.ReserveTokens, l.ReserveCostMicros, now, proof, requirementRevision, bindingRevision, in.SourceTurnID); err != nil {
			_, constraint := constraintOf(err)
			if constraint == "collaboration_delegations_pkey" {
				return ErrIdempotencyConflict
			}
			return err
		}
		if err := addEvent(ctx, tx, root.ID, in.DelegationID, "delegation.admitted:"+in.DelegationID, "delegation.admitted",
			delegationAdmittedEvent{Target: in.TargetSessionID, Kind: string(kind)}, now); err != nil {
			return err
		}
		created, err := getDelegation(ctx, tx, in.DelegationID, "")
		result = AdmitResult{Delegation: created}
		return err
	})
	return result, err
}

// BeginDispatch persists "Start may have been sent" before the caller sends it.
// It is the only operation that grants permission to send Start, and it does so
// exactly once: it needs the current fence, an unexpired lease and an active,
// unexpired root at the trusted time read after the locks. A replay never
// re-grants: an already dispatching row returns the stored fact with
// ErrAlreadyDispatched and the caller must reconcile instead of sending Start.
func (r *PostgresRepository) BeginDispatch(ctx context.Context, id string, fence int64, leaseTTL time.Duration) (Delegation, error) {
	var out Delegation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		rootID, err := delegationRoot(ctx, tx, id)
		if err != nil {
			return err
		}
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		d, err := getDelegation(ctx, tx, id, " FOR UPDATE")
		if err != nil {
			return err
		}
		out = d
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if d.State == DelegationAbandoned {
			return ErrRootNotActive
		}
		if d.Fence != fence {
			return ErrFenceMismatch
		}
		if d.State != DelegationAdmitted {
			if d.State.HoldsSlot() || d.State.Terminal() {
				return ErrAlreadyDispatched
			}
			return fmt.Errorf("%w: delegation is %q", ErrConflict, d.State)
		}
		if err := leaseGuard(d, fence, now); err != nil {
			return err
		}
		if root.State != RootActive || root.deadlineExpired(now) || d.CancelRequestedAt != nil {
			if err := abandonLocked(ctx, tx, root, d, now, "dispatch_refused"); err != nil {
				return err
			}
			return &commitThen{err: ErrRootNotActive}
		}
		if root.Limits.BudgetMode != BudgetNone {
			if err := d.Enforcement.covers(d.Execution, rootLimits(root), now); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_delegations SET state = 'dispatching', lease_until = $2, updated_at = $3 WHERE id = $1`, id, now.Add(leaseTTL), now); err != nil {
			return err
		}
		out, err = getDelegation(ctx, tx, id, "")
		return err
	})
	return out, err
}

// abandonLocked releases a proven-never-running delegation: the reservation is
// refunded to the root and the slot is freed, but admitted_count and the window
// usage stay (cumulative counts never recover). Both rows must be locked.
func abandonLocked(ctx context.Context, tx pgx.Tx, root Root, d Delegation, now time.Time, reason string) error {
	if _, err := tx.Exec(ctx, `UPDATE collaboration_delegations SET state = 'abandoned', slot_held = false, reserved_tokens = 0, reserved_cost_micros = 0,
        terminal_at = $2, lease_owner = '', last_error = $3, updated_at = $2 WHERE id = $1`, d.ID, now, reason); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE collaboration_roots SET active_count = active_count - 1, reserved_tokens = reserved_tokens - $2,
        reserved_cost_micros = reserved_cost_micros - $3, revision = revision + 1, updated_at = $4 WHERE id = $1`,
		root.ID, d.ReservedTokens, d.ReservedCostMicros, now); err != nil {
		return err
	}
	if err := addEvent(ctx, tx, root.ID, d.ID, "delegation.abandoned:"+d.ID, "delegation.abandoned", delegationAbandonedEvent{Reason: reason}, now); err != nil {
		return err
	}
	return finalizeIfDrained(ctx, tx, root.ID, now)
}

// Abandon releases a delegation that never started. provenAbsent allows the
// dispatching/unknown states when the execution control proved the original
// Start never arrived. Like every leased write it needs fence and lease.
func (r *PostgresRepository) Abandon(ctx context.Context, id string, fence int64, reason string, provenAbsent bool) (Delegation, error) {
	var out Delegation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		rootID, err := delegationRoot(ctx, tx, id)
		if err != nil {
			return err
		}
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		d, err := getDelegation(ctx, tx, id, " FOR UPDATE")
		if err != nil {
			return err
		}
		if d.State == DelegationAbandoned {
			out = d
			return nil
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if err := leaseGuard(d, fence, now); err != nil {
			return err
		}
		allowed := d.State == DelegationAdmitted || provenAbsent && (d.State == DelegationDispatching || d.State == DelegationUnknown)
		if !allowed {
			return fmt.Errorf("%w: delegation is %s", ErrConflict, d.State)
		}
		if err := abandonLocked(ctx, tx, root, d, now, reason); err != nil {
			return err
		}
		out, err = getDelegation(ctx, tx, id, "")
		return err
	})
	return out, err
}

// transition moves a live delegation between non-terminal states. It never
// releases a slot and never derives a terminal state from time or a cancel.
func (r *PostgresRepository) transition(ctx context.Context, id string, fence int64, from []DelegationState, to DelegationState, executionID string, bumpWait bool, note string) (Delegation, error) {
	var out Delegation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		d, err := getDelegation(ctx, tx, id, " FOR UPDATE")
		if err != nil {
			return err
		}
		if d.Fence != fence {
			return ErrFenceMismatch
		}
		if d.State == to && (executionID == "" || executionID == d.ExecutionID) && !bumpWait {
			out = d
			return nil
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if err := leaseGuard(d, fence, now); err != nil {
			return err
		}
		allowed := false
		for _, s := range from {
			allowed = allowed || d.State == s
		}
		if !allowed {
			return fmt.Errorf("%w: delegation is %s, cannot become %s", ErrConflict, d.State, to)
		}
		if executionID != "" && d.ExecutionID != "" && d.ExecutionID != executionID {
			return fmt.Errorf("%w: execution id changed", ErrConflict)
		}
		newExecution := d.ExecutionID
		if executionID != "" {
			newExecution = executionID
		}
		wait := d.WaitSeq
		if bumpWait && d.State != DelegationWaitingInput {
			wait++
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_delegations SET state = $2, execution_id = $3, wait_seq = $4,
            last_error = CASE WHEN $5 = '' THEN last_error ELSE $5 END, updated_at = $6 WHERE id = $1`,
			id, string(to), newExecution, wait, note, now); err != nil {
			return err
		}
		out, err = getDelegation(ctx, tx, id, "")
		if err != nil {
			return err
		}
		if d.State != to {
			return addEvent(ctx, tx, d.RootID, id, fmt.Sprintf("delegation.state:%s:%d:%s:%d", id, fence, to, now.UnixNano()), "delegation.state", delegationStateEvent{From: d.State, State: to, Reason: note, ExecutionID: newExecution}, now)
		}
		return nil
	})
	return out, err
}

func (r *PostgresRepository) MarkAccepted(ctx context.Context, id string, fence int64, executionID string) (Delegation, error) {
	return r.transition(ctx, id, fence, []DelegationState{DelegationDispatching, DelegationUnknown, DelegationWaitingInput, DelegationAccepted}, DelegationAccepted, executionID, false, "")
}

func (r *PostgresRepository) SetWaitingInput(ctx context.Context, id string, fence int64, executionID string) (Delegation, error) {
	return r.transition(ctx, id, fence, []DelegationState{DelegationDispatching, DelegationUnknown, DelegationAccepted, DelegationWaitingInput}, DelegationWaitingInput, executionID, true, "")
}

func (r *PostgresRepository) MarkUnknown(ctx context.Context, id string, fence int64, note string) (Delegation, error) {
	return r.transition(ctx, id, fence, []DelegationState{DelegationDispatching, DelegationAccepted, DelegationWaitingInput, DelegationUnknown}, DelegationUnknown, "", false, note)
}

// MarkCancelling records that the execution control accepted a cancel. It is
// not an exit: the slot stays held until real terminal evidence arrives.
func (r *PostgresRepository) MarkCancelling(ctx context.Context, id string, fence int64) (Delegation, error) {
	return r.transition(ctx, id, fence, []DelegationState{DelegationDispatching, DelegationAccepted, DelegationWaitingInput, DelegationUnknown, DelegationCancelling}, DelegationCancelling, "", false, "")
}

// Lease renews the lease of a claimed delegation to now+ttl. It is itself a
// leased write: an expired lease cannot be resurrected by its old holder; the
// reconciler must claim it again with a new fence.
func (r *PostgresRepository) Lease(ctx context.Context, id string, fence int64, ttl time.Duration, note string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		d, err := getDelegation(ctx, tx, id, " FOR UPDATE")
		if err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if !d.SlotHeld {
			return ErrConflict
		}
		if err := leaseGuard(d, fence, now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_delegations SET lease_until = $2, last_error = CASE WHEN $3 = '' THEN last_error ELSE $3 END, updated_at = $4 WHERE id = $1`,
			id, now.Add(ttl), note, now)
		return err
	})
}

type CompletionOutcome string

const (
	CompletionApplied  CompletionOutcome = "applied"
	CompletionReplayed CompletionOutcome = "replayed"
	CompletionLate     CompletionOutcome = "late"
)

type CompleteResult struct {
	Delegation Delegation
	Outcome    CompletionOutcome
	Root       Root
}

// Complete settles a delegation from real terminal evidence. Settlement is
// conservative: an unusable dimension is charged at the full reservation, the
// raw report is kept verbatim, and usage above the reservation (or a report
// that cannot be compared) blocks admission instead of being clamped. Time is
// only used to validate the caller's lease; it never decides a terminal state.
func (r *PostgresRepository) Complete(ctx context.Context, id string, fence int64, evidence TerminalEvidence) (CompleteResult, error) {
	if err := evidence.validate(); err != nil {
		return CompleteResult{}, err
	}
	var result CompleteResult
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		rootID, err := delegationRoot(ctx, tx, id)
		if err != nil {
			return err
		}
		root, err := getRoot(ctx, tx, rootID, " FOR UPDATE")
		if err != nil {
			return err
		}
		d, err := getDelegation(ctx, tx, id, " FOR UPDATE")
		if err != nil {
			return err
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if d.State.Terminal() {
			if d.CompletionID == evidence.CompletionID && d.State == evidence.State {
				result = CompleteResult{Delegation: d, Outcome: CompletionReplayed, Root: root}
				return nil
			}
			if err := addEvent(ctx, tx, root.ID, id, "late-result:"+evidence.CompletionID, "delegation.late_result_ignored",
				delegationLateResultEvent{State: string(d.State), ReportedState: string(evidence.State)}, now); err != nil {
				return err
			}
			result = CompleteResult{Delegation: d, Outcome: CompletionLate, Root: root}
			return nil
		}
		if !d.State.HoldsSlot() {
			return fmt.Errorf("%w: unknown delegation state %q", ErrConflict, d.State)
		}
		if err := leaseGuard(d, fence, now); err != nil {
			return err
		}
		if d.State == DelegationAdmitted {
			return fmt.Errorf("%w: a never-dispatched delegation has no terminal evidence", ErrConflict)
		}
		if d.ExecutionID != "" && evidence.ExecutionID != "" && d.ExecutionID != evidence.ExecutionID {
			return fmt.Errorf("%w: execution id changed", ErrConflict)
		}
		a := usageAssessment{}
		if root.Limits.BudgetMode != BudgetNone {
			a = assessUsage(evidence.Usage, d.ReservedTokens, d.ReservedCostMicros, root.Limits.Currency)
		} else {
			// 无共享账本；原始用量保存在 delegation，未知用量不能伪造为已知零成本。
			a.known = evidence.Usage.TokensKnown && evidence.Usage.CostKnown && amountInRange(evidence.Usage.Tokens) && amountInRange(evidence.Usage.CostMicros)
		}
		settledTokens, err := checkedAdd(root.SettledTokens, a.tokensCharged)
		if err != nil {
			return err
		}
		settledCost, err := checkedAdd(root.SettledCostMicros, a.costCharged)
		if err != nil {
			return err
		}
		overTokens, err := checkedAdd(root.OverageTokens, a.tokensOver)
		if err != nil {
			return err
		}
		overCost, err := checkedAdd(root.OverageCostMicros, a.costOver)
		if err != nil {
			return err
		}
		reservedTokens := root.ReservedTokens - d.ReservedTokens
		reservedCost := root.ReservedCostMicros - d.ReservedCostMicros
		blocked, reason := root.AdmissionBlocked, root.BlockReason
		block := func(why string) {
			if !blocked {
				blocked, reason = true, why
			}
		}
		if a.review {
			block("usage_reconciliation_required")
		}
		if a.tokensOver > 0 || a.costOver > 0 {
			block("overage")
		}
		if usedT, e := checkedAdd(reservedTokens, settledTokens); e != nil || usedT > root.Limits.MaxTotalTokens {
			block("budget_exceeded")
		}
		if usedC, e := checkedAdd(reservedCost, settledCost); e != nil || usedC > root.Limits.MaxTotalCostMicros {
			block("budget_exceeded")
		}
		executionID := d.ExecutionID
		if evidence.ExecutionID != "" {
			executionID = evidence.ExecutionID
		}
		var reportedTokens, reportedCost any
		if evidence.Usage.TokensKnown {
			reportedTokens = evidence.Usage.Tokens
		}
		if evidence.Usage.CostKnown {
			reportedCost = evidence.Usage.CostMicros
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_delegations SET state = $2, slot_held = false, reserved_tokens = 0, reserved_cost_micros = 0,
            settled_tokens = $3, settled_cost_micros = $4, overage_tokens = $5, overage_cost_micros = $6, usage_known = $7, completion_id = $8,
            execution_id = $9, reported_tokens = $10, reported_cost_micros = $11, reported_currency = $12, usage_anomaly = $13,
            lease_owner = '', terminal_at = $14, updated_at = $14 WHERE id = $1`,
			id, string(evidence.State), a.tokensCharged, a.costCharged, a.tokensOver, a.costOver, a.known, evidence.CompletionID, executionID,
			reportedTokens, reportedCost, evidence.Usage.Currency, a.anomaly, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE collaboration_roots SET active_count = active_count - 1, reserved_tokens = $2, reserved_cost_micros = $3,
            settled_tokens = $4, settled_cost_micros = $5, overage_tokens = $6, overage_cost_micros = $7, admission_blocked = $8, block_reason = $9,
            revision = revision + 1, updated_at = $10 WHERE id = $1`,
			root.ID, reservedTokens, reservedCost, settledTokens, settledCost, overTokens, overCost, blocked, reason, now); err != nil {
			return err
		}
		if a.tokensOver > 0 || a.costOver > 0 {
			for _, scope := range scopesOf(root) {
				if _, err := tx.Exec(ctx, `INSERT INTO collaboration_window_usage AS u (scope_kind, scope_id, window_start, reserved_tokens, reserved_cost_micros)
                    VALUES ($1,$2,$3,$4,$5) ON CONFLICT (scope_kind, scope_id, window_start) DO UPDATE SET
                    reserved_tokens = u.reserved_tokens + EXCLUDED.reserved_tokens, reserved_cost_micros = u.reserved_cost_micros + EXCLUDED.reserved_cost_micros`,
					scope.kind, scope.id, windowStart(d.CreatedAt), a.tokensOver, a.costOver); err != nil {
					return err
				}
			}
		}
		if err := addEvent(ctx, tx, root.ID, id, "delegation.completed:"+id, "delegation.completed",
			delegationCompletedEvent{State: string(evidence.State), CompletionID: evidence.CompletionID, UsageKnown: a.known, Anomaly: a.anomaly}, now); err != nil {
			return err
		}
		if a.review {
			if err := addEvent(ctx, tx, root.ID, id, "usage-anomaly:"+id, "delegation.usage_anomaly",
				delegationUsageAnomalyEvent{Anomaly: a.anomaly, ReportedCurrency: evidence.Usage.Currency, RootCurrency: root.Limits.Currency,
					ReportedTokens: evidence.Usage.Tokens, ReportedCostMicros: evidence.Usage.CostMicros}, now); err != nil {
				return err
			}
		}
		if err := finalizeIfDrained(ctx, tx, root.ID, now); err != nil {
			return err
		}
		updated, err := getDelegation(ctx, tx, id, "")
		if err != nil {
			return err
		}
		updatedRoot, err := getRoot(ctx, tx, root.ID, "")
		result = CompleteResult{Delegation: updated, Outcome: CompletionApplied, Root: updatedRoot}
		return err
	})
	return result, err
}

// ClaimDelegations leases live delegations whose lease expired at the trusted
// time. The claim bumps the fence, so a stale caller can no longer mutate the
// row. SKIP LOCKED lets several processes reconcile without blocking.
func (r *PostgresRepository) ClaimDelegations(ctx context.Context, owner string, ttl time.Duration, limit int) ([]Delegation, error) {
	var out []Delegation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		out = nil
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE collaboration_delegations SET lease_owner = $3, lease_until = $4, fence = fence + 1, attempts = attempts + 1, updated_at = $1
            WHERE id IN (SELECT id FROM collaboration_delegations WHERE slot_held AND lease_until <= $1 ORDER BY lease_until, id LIMIT $2 FOR UPDATE SKIP LOCKED)
            RETURNING `+delegationColumns, now, limit, owner, now.Add(ttl))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scanDelegation(rows)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}
