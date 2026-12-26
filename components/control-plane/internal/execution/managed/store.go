package managed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

// Store defines persistent lease, checkpoint, invocation, and transcript segment index operations.
type Store interface {
	transcriptstore.IndexStore

	CreateOrGetRun(ctx context.Context, spec RunSpec) (RunRecord, bool, error)
	GetRun(ctx context.Context, workspaceID, runID string) (RunRecord, error)
	LookupSandboxOwner(ctx context.Context, clusterID, sandboxID string) (workspaceID, actorUserID string, found bool, err error)
	ClaimNextRun(ctx context.Context, owner string, leaseTTL time.Duration, now time.Time) (RunRecord, bool, error)
	RenewLease(ctx context.Context, workspaceID, runID, owner string, epoch uint64, leaseUntil time.Time) error
	SaveCheckpoint(ctx context.Context, workspaceID, runID string, epoch uint64, cp Checkpoint) error
	CompleteRun(ctx context.Context, workspaceID, runID string, epoch uint64, res RunResult) error
	FailRun(ctx context.Context, workspaceID, runID string, epoch uint64, msg string, res RunResult) error
	CancelRun(ctx context.Context, workspaceID, runID string, msg string) (RunRecord, error)
	ParkWaitingRun(ctx context.Context, workspaceID, runID string, epoch uint64, sandboxID string, dagState map[string]dagengine.State, wait ...InvocationRecord) error
	SuspendWaitingRun(ctx context.Context, workspaceID, runID string, epoch uint64, params SuspendParams) error
	AddActiveElapsed(ctx context.Context, workspaceID, runID string, epoch uint64, deltaMs int64) error
	ExpireWaitingRuns(ctx context.Context, now time.Time, limit int) ([]RunRecord, error)
	ResumeWaitingRun(ctx context.Context, workspaceID, runID, message string) (RunRecord, bool, error)
	SaveBundleKey(ctx context.Context, workspaceID, runID string, epoch uint64, bundleKey string) error
	SaveTraceParent(ctx context.Context, workspaceID, runID string, epoch uint64, traceParent string) error
	RecordInvocation(ctx context.Context, inv InvocationRecord) (InvocationRecord, error)
	CompleteInvocationByChildTask(ctx context.Context, childTaskID string, state InvocationState, resultJSON []byte) (InvocationRecord, bool, error)
	ListInvocations(ctx context.Context, workspaceID, parentRunID string) ([]InvocationRecord, error)
	ListRunSegments(ctx context.Context, workspaceID, runID string) ([]transcriptstore.SegmentMeta, error)
	BindRestoredSandbox(ctx context.Context, workspaceID, runID, sandboxID string, runtimeGeneration int, executionGeneration uint64) (RunRecord, error)
	ResumeStageRun(ctx context.Context, workspaceID, runID string, update StageResumeUpdate) (RunRecord, error)
	ParkSessionIdleWarm(ctx context.Context, workspaceID, runID string, epoch uint64, params SuspendParams) error
	DemoteExpiredIdleWarm(ctx context.Context, now time.Time, limit int) ([]RunRecord, error)
	FailWarmSession(ctx context.Context, rec RunRecord) (bool, error)
	MarkSessionIdleCold(ctx context.Context, expected RunRecord) (RunRecord, bool, error)
	AppendSessionTurn(ctx context.Context, workspaceID, runID, input string) (RunRecord, error)
	advanceToolApproval(ctx context.Context, workspaceID, runID string, expected toolApprovalGrant) (bool, error)
	ConsumeMCPApproval(ctx context.Context, call api.ManagedToolCall) (bool, error)
	ResolveToolApproval(ctx context.Context, workspaceID, runID, approvalID string, expectedWaitRev uint64, decision ToolApprovalDecision) (RunRecord, bool, error)
}

// SubmitRun persists the redacted spec (encrypting transient credentials in SecretStore and keeping an in-memory fast path) and signals workers.
func (o *Orchestrator) SubmitRun(ctx context.Context, spec RunSpec) (RunRecord, error) {
	return o.admitRun(ctx, spec, nil)
}

func (o *Orchestrator) purgeRunSecrets(ctx context.Context, workspaceID, runID string) {
	k := runMapKey(workspaceID, runID)
	if db, ok := o.cfg.Store.(*MemoryStore); ok {
		db.mu.Lock()
		defer db.mu.Unlock()
		rec, found := db.runs[k]
		if found && (!rec.State.Terminal() || rec.Result.ReconciliationRequired) {
			return
		}
	}
	if db, ok := o.cfg.Store.(*PostgresStore); ok {
		if pg, ok := o.cfg.Secrets.(*PostgresSecretStore); ok && pg.query == db.query {
			pg.purgeTerminal(context.WithoutCancel(ctx), workspaceID, runID)
			return
		}
	}
	o.mu.Lock()
	delete(o.specs, k)
	o.mu.Unlock()
	if o.cfg.Secrets != nil {
		_ = o.cfg.Secrets.DeleteRunSecrets(context.WithoutCancel(ctx), workspaceID, runID)
	}
}

type sessionReservation struct {
	pool *pgxpool.Pool
	save func(pgx.Tx) error
}

func (o *Orchestrator) SubmitReservedSession(ctx context.Context, spec RunSpec, pool *pgxpool.Pool, reserve func(pgx.Tx) error) (RunRecord, error) {
	if spec.Domain != DomainSession || pool == nil || reserve == nil {
		return RunRecord{}, ErrInvalidSpec
	}
	return o.admitRun(ctx, spec, &sessionReservation{pool: pool, save: reserve})
}

func (o *Orchestrator) admitRun(ctx context.Context, spec RunSpec, reservation *sessionReservation) (RunRecord, error) {
	if o.cfg.AttachPlatformCLI != nil {
		if err := o.cfg.AttachPlatformCLI(ctx, &spec); err != nil {
			return RunRecord{}, err
		}
	}
	spec.MaterialDigest = spec.materialDigest()
	var rec RunRecord
	var err error
	if store, ok := o.cfg.Store.(*PostgresStore); ok {
		rec, err = store.admitRun(ctx, spec, o.cfg.Secrets, reservation)
	} else if reservation != nil {
		return RunRecord{}, errors.New("session and run must share their PostgreSQL store")
	} else {
		rec, err = o.admitLocalRun(ctx, spec)
	}
	if err != nil {
		return RunRecord{}, err
	}
	if !matchesRunDomain(rec, spec) {
		return RunRecord{}, ErrInvalidSpec
	}
	if !rec.State.Terminal() {
		o.notifyWorker()
	}
	return rec, nil
}

func (s *PostgresStore) admitRun(ctx context.Context, spec RunSpec, secrets SecretStore, reservation *sessionReservation) (RunRecord, error) {
	pool, ok := s.query.(*pgxpool.Pool)
	if !ok || pool == nil || (reservation != nil && pool != reservation.pool) {
		return RunRecord{}, errors.New("managed admission requires a shared PostgreSQL pool")
	}
	var rec RunRecord
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if reservation != nil {
			if err := reservation.save(tx); err != nil {
				return err
			}
		}
		var err error
		rec, err = insertManagedRun(ctx, tx, pool, spec, secrets, reservation != nil)
		return err
	})
	if err != nil {
		return RunRecord{}, err
	}
	return rec, nil
}

func (o *Orchestrator) admitLocalRun(ctx context.Context, spec RunSpec) (RunRecord, error) {
	prepare := func() error {
		if o.cfg.Secrets != nil {
			if err := o.cfg.Secrets.SaveRunSecrets(ctx, spec); err != nil {
				return err
			}
		}
		o.mu.Lock()
		o.specs[runMapKey(spec.WorkspaceID, spec.RunID)] = spec
		o.mu.Unlock()
		return nil
	}
	if store, ok := o.cfg.Store.(*MemoryStore); ok {
		rec, _, err := store.admitRun(ctx, spec, prepare)
		return rec, err
	}
	rec, created, err := o.cfg.Store.CreateOrGetRun(ctx, spec)
	if err == nil && created && !rec.State.Terminal() {
		err = prepare()
	}
	return rec, err
}

func matchesRunDomain(rec RunRecord, spec RunSpec) bool {
	return rec.Domain == spec.Domain && (spec.Automation == nil || rec.Spec.Automation == nil || *rec.Spec.Automation == *spec.Automation)
}

func insertManagedRun(ctx context.Context, tx pgx.Tx, pool *pgxpool.Pool, spec RunSpec, secrets SecretStore, exclusive bool) (RunRecord, error) {
	store := PostgresStore{query: tx}
	_, spec.RequiresSecrets = extractRunSecrets(spec)
	rec, created, err := store.CreateOrGetRun(ctx, spec)
	if err != nil {
		return RunRecord{}, err
	}
	if !created {
		if exclusive {
			return RunRecord{}, fmt.Errorf("%w: session run already exists", ErrInvalidSpec)
		}
		return rec, nil
	}
	if pg, ok := secrets.(*PostgresSecretStore); ok && pg.query == pool {
		bound := PostgresSecretStore{query: tx, cipher: pg.cipher}
		return rec, bound.SaveRunSecrets(ctx, spec)
	}
	if spec.RequiresSecrets {
		return RunRecord{}, errors.New("managed admission requires durable secrets on the same database")
	}
	return rec, nil
}

type childWaitStore interface {
	listChildWaits(context.Context, childWaitCursor, int) ([]childWaitCursor, error)
	settleChildWait(context.Context, RunRecord, InvocationRecord, InvocationState, []byte) (bool, error)
}

type childWaitCursor struct {
	workspaceID string
	runID       string
}

type childInvocationWait struct {
	NodeID         string `json:"nodeId"`
	Attempt        int    `json:"attempt"`
	IdempotencyKey string `json:"idempotencyKey"`
	ChildTaskID    string `json:"childTaskId"`
	Revision       uint64 `json:"revision"`
}

func childWaitForInvocation(wait []InvocationRecord) *childInvocationWait {
	if len(wait) == 0 {
		return nil
	}
	inv := wait[0]
	return &childInvocationWait{
		NodeID: inv.NodeID, Attempt: max(inv.Attempt, 1), IdempotencyKey: inv.IdempotencyKey, ChildTaskID: inv.ChildTaskID,
	}
}

func currentParkedChildWait(parent RunRecord) *childInvocationWait {
	if wait := parent.Result.ChildWait; wait != nil && wait.Revision == parent.WaitRevision {
		return wait
	}
	return nil
}

func (w *childInvocationWait) matches(inv InvocationRecord) bool {
	return w.NodeID == inv.NodeID && invocationMatchesAttempt(inv, w.Attempt) &&
		w.IdempotencyKey == inv.IdempotencyKey && w.ChildTaskID == inv.ChildTaskID
}

func sameInvocation(a, b InvocationRecord) bool {
	return a.WorkspaceID == b.WorkspaceID && a.ParentRunID == b.ParentRunID && a.NodeID == b.NodeID &&
		max(a.Attempt, 1) == max(b.Attempt, 1) && a.ChildTaskID == b.ChildTaskID && a.IdempotencyKey == b.IdempotencyKey
}

func childInvocationWaitMatches(parent RunRecord, inv InvocationRecord) bool {
	if inv.ChildTaskID == "" || inv.IdempotencyKey == "" || inv.WorkspaceID != parent.WorkspaceID ||
		inv.ParentRunID != parent.RunID || !waitingForInvocation(parent, inv) {
		return false
	}
	if currentParkedChildWait(parent) != nil {
		return true
	}
	nr := parent.Result.Nodes[inv.NodeID]
	if nr.Attempt > 0 && !invocationMatchesAttempt(inv, nr.Attempt) {
		return false
	}
	return matchChildWaitEvidence(nr, inv, parent.WaitRevision)
}

func matchChildWaitEvidence(nr NodeResult, inv InvocationRecord, revision uint64) bool {
	if wait := nr.ExternalWait; wait != nil {
		return wait.TaskID == inv.ChildTaskID &&
			(wait.IdempotencyKey == "" || wait.IdempotencyKey == inv.IdempotencyKey) &&
			(wait.WaitID == "" || wait.WaitID == inv.IdempotencyKey)
	}
	return revision <= 1 || (nr.WaitingForChildTasks && nr.Attempt > 0)
}

func childWaitReady(parent RunRecord, invocations []InvocationRecord) bool {
	confirmed := make(map[string]bool)
	for _, inv := range invocations {
		if childInvocationWaitMatches(parent, inv) {
			if !terminalInvocationState(inv.State) {
				return false
			}
			confirmed[inv.NodeID] = true
		}
	}
	if wait := currentParkedChildWait(parent); wait != nil {
		return confirmed[wait.NodeID]
	}
	for nodeID, node := range parent.Result.Nodes {
		if node.WaitingForChildTasks && !confirmed[nodeID] {
			return false
		}
	}
	return true
}

func (s *MemoryStore) listChildWaits(ctx context.Context, after childWaitCursor, limit int) ([]childWaitCursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[childWaitCursor]bool)
	for _, inv := range s.invocations {
		ref := childWaitCursor{inv.WorkspaceID, inv.ParentRunID}
		if compareChildWait(ref, after) <= 0 || seen[ref] {
			continue
		}
		seen[ref] = childInvocationWaitMatches(s.runs[runMapKey(ref.workspaceID, ref.runID)], inv)
	}
	refs := make([]childWaitCursor, 0, len(seen))
	for ref, waiting := range seen {
		if waiting {
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, compareChildWait)
	return refs[:min(limit, len(refs))], nil
}

func compareChildWait(a, b childWaitCursor) int {
	if c := strings.Compare(a.workspaceID, b.workspaceID); c != 0 {
		return c
	}
	return strings.Compare(a.runID, b.runID)
}

func (s *MemoryStore) settleChildWait(ctx context.Context, expected RunRecord, receipt InvocationRecord, state InvocationState, payload []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := runMapKey(expected.WorkspaceID, expected.RunID)
	parent := s.runs[key]
	inv := s.invocations[receipt.IdempotencyKey]
	if parent.WaitRevision != expected.WaitRevision || !sameInvocation(inv, receipt) || !childInvocationWaitMatches(parent, inv) {
		return false, nil
	}
	if inv.State == InvocationPending {
		inv.State, inv.ResultJSON, inv.UpdatedAt = state, bytes.Clone(payload), s.now().UTC()
		s.invocations[inv.IdempotencyKey] = inv
	}
	var invocations []InvocationRecord
	for _, candidate := range s.invocations {
		if candidate.WorkspaceID == parent.WorkspaceID && candidate.ParentRunID == parent.RunID {
			invocations = append(invocations, candidate)
		}
	}
	if !childWaitReady(parent, invocations) {
		return false, nil
	}
	parent.State, parent.WaitKind = StateQueued, WaitKindNone
	parent.LeaseOwner, parent.LeaseUntil = "", nil
	parent.SuspendedAt, parent.WaitExpiresAt, parent.UpdatedAt = nil, nil, s.now().UTC()
	s.runs[key] = parent
	return true, nil
}

const listChildWaitsSQL = `
SELECT m.workspace_id, m.run_id
FROM managed_runs m
JOIN LATERAL (
    SELECT 1 FROM managed_run_invocations i
    WHERE i.workspace_id = m.workspace_id AND i.parent_run_id = m.run_id
    LIMIT 1
) invocation ON true
WHERE m.state = 'waiting' AND m.wait_kind IN ('child_task', '')
  AND (m.workspace_id, m.run_id) > ($1, $2)
ORDER BY m.workspace_id, m.run_id LIMIT $3`

func (s *PostgresStore) listChildWaits(ctx context.Context, after childWaitCursor, limit int) ([]childWaitCursor, error) {
	rows, err := s.query.Query(ctx, listChildWaitsSQL, after.workspaceID, after.runID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []childWaitCursor
	for rows.Next() {
		var ref childWaitCursor
		if err := rows.Scan(&ref.workspaceID, &ref.runID); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (s *PostgresStore) settleChildWait(ctx context.Context, expected RunRecord, receipt InvocationRecord, state InvocationState, payload []byte) (bool, error) {
	pool, ok := s.query.(*pgxpool.Pool)
	if !ok {
		return false, ErrInvalidSpec
	}
	var woke bool
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		store := PostgresStore{query: tx}
		var err error
		woke, err = store.settleLockedChildWait(ctx, expected, receipt, state, payload)
		return err
	})
	return woke && err == nil, err
}

func (s *PostgresStore) settleLockedChildWait(ctx context.Context, expected RunRecord, receipt InvocationRecord, state InvocationState, payload []byte) (bool, error) {
	row := s.query.QueryRow(ctx, `SELECT `+managedRunColumns+` FROM managed_runs WHERE workspace_id = $1 AND run_id = $2 FOR UPDATE`, expected.WorkspaceID, expected.RunID)
	parent, err := scanRun(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || parent.WaitRevision != expected.WaitRevision || !childInvocationWaitMatches(parent, receipt) {
		return false, err
	}
	invocations, err := s.ListInvocations(ctx, parent.WorkspaceID, parent.RunID)
	if err != nil {
		return false, err
	}
	for i, inv := range invocations {
		if sameInvocation(inv, receipt) {
			return s.applyLockedChildReceipt(ctx, parent, i, state, payload, invocations)
		}
	}
	return false, nil
}

func (s *PostgresStore) applyLockedChildReceipt(ctx context.Context, parent RunRecord, target int, state InvocationState, payload []byte, invocations []InvocationRecord) (bool, error) {
	if inv := &invocations[target]; inv.State == InvocationPending {
		if len(payload) == 0 {
			payload = []byte("{}")
		}
		_, err := s.query.Exec(ctx, `UPDATE managed_run_invocations SET state = $1, result_json = $2, updated_at = NOW()
WHERE idempotency_key = $3 AND state = 'pending'`, state, payload, inv.IdempotencyKey)
		if err != nil {
			return false, err
		}
		inv.State = state
	}
	if !childWaitReady(parent, invocations) {
		return false, nil
	}
	const wake = `
UPDATE managed_runs
SET state = 'queued', wait_kind = '', lease_owner = '', lease_until = NULL,
    suspended_at = NULL, wait_expires_at = NULL, updated_at = NOW()
WHERE workspace_id = $1 AND run_id = $2 AND state = 'waiting'`
	tag, err := s.query.Exec(ctx, wake, parent.WorkspaceID, parent.RunID)
	return tag.RowsAffected() == 1, err
}
