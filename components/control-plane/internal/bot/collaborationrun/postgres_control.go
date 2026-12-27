package collaborationrun

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// SetPaused 只封闭新派发，不伪造远端暂停；同状态重放幂等，旧 revision 不能覆盖新决定。
func (r *PostgresRepository) SetPaused(ctx context.Context, id, actor string, revision int64, paused bool) (Root, error) {
	var out Root
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		root, err := getRoot(ctx, tx, id, " FOR UPDATE")
		if err != nil {
			return err
		}
		if actor != root.OwnerUserID {
			return ErrForbidden
		}
		desired := RootActive
		if paused {
			desired = RootPaused
		}
		if root.State == desired {
			out = root
			return nil
		}
		if root.Revision != revision {
			return ErrConflict
		}
		if root.State != RootActive && root.State != RootPaused {
			return ErrRootNotActive
		}
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		if root.deadlineExpired(now) {
			return ErrDeadlineExceeded
		}
		if _, err = tx.Exec(ctx, `UPDATE collaboration_roots SET state=$2,revision=revision+1,updated_at=$3 WHERE id=$1`, id, desired, now); err != nil {
			return err
		}
		if err = addEvent(ctx, tx, id, "", "root.control:"+strconv.FormatInt(root.Revision+1, 10), "root."+string(desired), rootControlEvent{ActorID: actor, PreviousState: root.State, Revision: root.Revision + 1}, now); err != nil {
			return err
		}
		out, err = getRoot(ctx, tx, id, "")
		return err
	})
	return out, err
}

type RunStatus struct {
	ID                  string             `json:"id"`
	State               RootState          `json:"state"`
	Revision            int64              `json:"revision"`
	ContractVersion     int                `json:"contractVersion"`
	RequirementRevision int64              `json:"requirementRevision"`
	CoordinatorID       string             `json:"coordinatorId"`
	BudgetMode          BudgetMode         `json:"budgetMode"`
	ActiveCount         int                `json:"activeCount"`
	AdmittedCount       int                `json:"admittedCount"`
	ContinuationCount   int                `json:"continuationCount"`
	UnknownCount        int                `json:"unknownCount"`
	WaitingInputCount   int                `json:"waitingInputCount"`
	UpdatedAt           time.Time          `json:"updatedAt"`
	Delegations         []DelegationStatus `json:"delegations"`
	Events              []RunEvent         `json:"events"`
}
type DelegationStatus struct {
	ID          string              `json:"id"`
	AgentID     string              `json:"agentId"`
	SessionID   string              `json:"sessionId"`
	ExecutionID string              `json:"executionId"`
	TargetID    string              `json:"targetId"`
	TargetKind  ExecutionTargetKind `json:"targetKind"`
	State       DelegationState     `json:"state"`
	Reason      string              `json:"reason"`
	UpdatedAt   time.Time           `json:"updatedAt"`
}
type RunEvent struct {
	Type         string    `json:"type"`
	DelegationID string    `json:"delegationId"`
	CreatedAt    time.Time `json:"createdAt"`
}

// ListStatus 只返回当前用户原会话的有界运行定位和状态，不包含任务/输出正文与秘密。
func (r *PostgresRepository) ListStatus(ctx context.Context, owner, workspace, conversation string) ([]RunStatus, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+rootColumns+` FROM collaboration_roots WHERE owner_user_id=$1 AND workspace_id=$2 AND conversation_id=$3 ORDER BY created_at DESC,id LIMIT 10`, owner, workspace, conversation)
	if err != nil {
		return nil, err
	}
	var roots []Root
	for rows.Next() {
		v, e := scanRoot(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		roots = append(roots, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	result := make([]RunStatus, 0, len(roots))
	for _, root := range roots {
		s := RunStatus{ID: root.ID, State: root.State, Revision: root.Revision, ContractVersion: root.ContractVersion, RequirementRevision: root.RequirementRevision, CoordinatorID: root.CoordinatorID, BudgetMode: root.Limits.BudgetMode, ActiveCount: root.ActiveCount, AdmittedCount: root.AdmittedCount, ContinuationCount: root.ContinuationCount, UpdatedAt: root.UpdatedAt, Delegations: []DelegationStatus{}, Events: []RunEvent{}}
		rows, err = r.pool.Query(ctx, `SELECT id,target_agent_id,target_session_id,execution_id,exec_id,exec_kind,state,last_error,updated_at FROM collaboration_delegations WHERE root_id=$1 ORDER BY created_at DESC,id LIMIT 100`, root.ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var d DelegationStatus
			if err = rows.Scan(&d.ID, &d.AgentID, &d.SessionID, &d.ExecutionID, &d.TargetID, &d.TargetKind, &d.State, &d.Reason, &d.UpdatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			s.Delegations = append(s.Delegations, d)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if err = r.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state IN ('unknown','dispatching')),count(*) FILTER(WHERE state='waiting_input') FROM collaboration_delegations WHERE root_id=$1`, root.ID).Scan(&s.UnknownCount, &s.WaitingInputCount); err != nil {
			return nil, err
		}
		rows, err = r.pool.Query(ctx, `SELECT event_type,delegation_id,created_at FROM collaboration_outbox WHERE root_id=$1 ORDER BY id DESC LIMIT 20`, root.ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var e RunEvent
			if err = rows.Scan(&e.Type, &e.DelegationID, &e.CreatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			s.Events = append(s.Events, e)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		result = append(result, s)
	}
	return result, nil
}

func (r *PostgresRepository) ClaimDelegations(ctx context.Context, owner string, ttl time.Duration, limit int) ([]Delegation, error) {
	var out []Delegation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		out = nil
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE collaboration_delegations SET lease_owner = $3, lease_until = $4, fence = fence + 1, attempts = attempts + 1, updated_at = $1
			WHERE id IN (SELECT id FROM collaboration_delegations WHERE slot_held AND lease_until <= $1 AND (next_observe_at IS NULL OR next_observe_at <= $1) ORDER BY COALESCE(next_observe_at, lease_until), id LIMIT $2 FOR UPDATE SKIP LOCKED)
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

func (r *PostgresRepository) ClaimDelegationsByID(ctx context.Context, owner string, ttl time.Duration, rootID string, ids []string) ([]Delegation, error) {
	if len(ids) == 0 || !validID(rootID) {
		return nil, nil
	}
	var out []Delegation
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		out = nil
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE collaboration_delegations SET lease_owner = $4, lease_until = $5, fence = fence + 1, attempts = attempts + 1, updated_at = $1
			WHERE id IN (SELECT id FROM collaboration_delegations WHERE root_id = $2 AND id = ANY($3) AND slot_held AND lease_until <= $1 AND (next_observe_at IS NULL OR next_observe_at <= $1) ORDER BY id FOR UPDATE SKIP LOCKED)
			RETURNING `+delegationColumns, now, rootID, ids, owner, now.Add(ttl))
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

func (r *PostgresRepository) ScheduleObservation(ctx context.Context, id string, fence int64, delay time.Duration, resetPolls bool, note string) error {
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
		_, err = tx.Exec(ctx, `UPDATE collaboration_delegations SET lease_until = $2, next_observe_at = $3,
			observe_polls = CASE WHEN $4 THEN 0 ELSE observe_polls + 1 END,
			last_error = CASE WHEN $5 = '' THEN last_error ELSE $5 END, updated_at = $2 WHERE id = $1`,
			id, now, now.Add(delay), resetPolls, note)
		return err
	})
}

func (r *PostgresRepository) NotifyDelegationObservation(ctx context.Context, rootID, id string) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		now, err := r.txNow(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collaboration_delegations SET next_observe_at = $3, observe_polls = 0, updated_at = $3
			WHERE id = $1 AND root_id = $2 AND slot_held`, id, rootID, now)
		return err
	})
}
