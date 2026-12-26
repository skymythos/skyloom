package managed

import (
	"bytes"
	"context"
	"maps"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

// MemoryStore is an in-memory Store with strict writer_epoch fencing for tests and local runs.
type MemoryStore struct {
	mu          sync.Mutex
	runs        map[string]RunRecord
	segments    []transcriptstore.SegmentMeta
	invocations map[string]InvocationRecord
	now         func() time.Time
}

// NewMemoryStore initializes a concurrency-safe MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		runs:        make(map[string]RunRecord),
		invocations: make(map[string]InvocationRecord),
		now:         time.Now,
	}
}

func runMapKey(workspaceID, runID string) string {
	return workspaceID + "\x00" + runID
}

// CreateOrGetRun creates a queued run or returns an existing run for idempotent submission.
func (s *MemoryStore) CreateOrGetRun(ctx context.Context, spec RunSpec) (RunRecord, bool, error) {
	return s.admitRun(ctx, spec, nil)
}

func (s *MemoryStore) admitRun(ctx context.Context, spec RunSpec, beforePublish func() error) (RunRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return RunRecord{}, false, err
	}
	if err := spec.Validate(); err != nil {
		return RunRecord{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(spec.WorkspaceID, spec.RunID)
	if existing, ok := s.runs[k]; ok {
		return existing, false, nil
	}
	ts := s.now().UTC()
	initSB := strings.TrimSpace(spec.InitialSandboxID)
	initInc := 0
	if initSB != "" {
		initInc = 1
	}
	rec := RunRecord{
		WorkspaceID:        spec.WorkspaceID,
		RunID:              spec.RunID,
		Domain:             spec.Domain,
		ClusterID:          spec.ClusterID,
		State:              StateQueued,
		WriterEpoch:        1,
		SandboxID:          initSB,
		SandboxIncarnation: initInc,
		DAGCheckpoint:      make(map[string]dagengine.State),
		Spec:               spec.RedactedCopy(),
		CreatedAt:          ts,
		UpdatedAt:          ts,
	}
	if beforePublish != nil {
		if err := beforePublish(); err != nil {
			return RunRecord{}, false, err
		}
	}
	s.runs[k] = rec
	return rec, true, nil
}

// GetRun returns the current RunRecord for (workspaceID, runID).
func (s *MemoryStore) GetRun(ctx context.Context, workspaceID, runID string) (RunRecord, error) {
	if err := ctx.Err(); err != nil {
		return RunRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.runs[runMapKey(workspaceID, runID)]
	if !ok {
		return RunRecord{}, ErrRunNotFound
	}
	return cloneRunRecord(rec), nil
}

func (s *MemoryStore) LookupSandboxOwner(ctx context.Context, clusterID, sandboxID string) (string, string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", "", false, err
	}
	sbID := strings.TrimSpace(sandboxID)
	if sbID == "" {
		return "", "", false, nil
	}
	cluster := strings.TrimSpace(clusterID)
	s.mu.Lock()
	defer s.mu.Unlock()
	var best RunRecord
	found := false
	for _, rec := range s.runs {
		if rec.SandboxID != sbID || (cluster != "" && rec.ClusterID != cluster) {
			continue
		}
		if !found || rec.UpdatedAt.After(best.UpdatedAt) {
			best = rec
			found = true
		}
	}
	if !found {
		return "", "", false, nil
	}
	return best.WorkspaceID, best.Spec.ActorUserID, true, nil
}

// ClaimNextRun claims the oldest queued entry first, or the earliest-expired running entry, and advances writer_epoch.
func (s *MemoryStore) ClaimNextRun(ctx context.Context, owner string, leaseTTL time.Duration, now time.Time) (RunRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return RunRecord{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := selectClaimableKeyLocked(s.runs, now)
	if !ok {
		return RunRecord{}, false, nil
	}
	rec := s.runs[k]
	until := now.Add(leaseTTL).UTC()
	rec.State = StateRunning
	rec.LeaseOwner = owner
	rec.LeaseUntil = &until
	rec.WriterEpoch++
	rec.UpdatedAt = now.UTC()
	s.runs[k] = rec
	return cloneRunRecord(rec), true, nil
}

func selectClaimableKeyLocked(runs map[string]RunRecord, now time.Time) (string, bool) {
	queued, qok := selectOldestQueuedKey(runs)
	expired, eok := selectEarliestExpiredKey(runs, now)
	if eok && (!qok || runs[expired].LeaseUntil.Before(runs[queued].CreatedAt)) {
		return expired, true
	}
	return queued, qok
}

func selectOldestQueuedKey(runs map[string]RunRecord) (string, bool) {
	var bestKey string
	var bestRec RunRecord
	found := false
	for k, rec := range runs {
		if rec.State != StateQueued {
			continue
		}
		if found && !earlierQueuedRun(rec, bestRec, k, bestKey) {
			continue
		}
		bestKey = k
		bestRec = rec
		found = true
	}
	return bestKey, found
}

func earlierQueuedRun(a, b RunRecord, keyA, keyB string) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return keyA < keyB
}

func selectEarliestExpiredKey(runs map[string]RunRecord, now time.Time) (string, bool) {
	var bestKey string
	var bestRec RunRecord
	found := false
	for k, rec := range runs {
		if rec.State != StateRunning || rec.LeaseUntil == nil || rec.LeaseUntil.After(now) {
			continue
		}
		if found && !earlierExpiredRun(rec, bestRec, k, bestKey) {
			continue
		}
		bestKey = k
		bestRec = rec
		found = true
	}
	return bestKey, found
}

func earlierExpiredRun(a, b RunRecord, keyA, keyB string) bool {
	if !a.LeaseUntil.Equal(*b.LeaseUntil) {
		return a.LeaseUntil.Before(*b.LeaseUntil)
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return keyA < keyB
}

// RenewLease refreshes lease_until only if writer_epoch and lease_owner still match.
func (s *MemoryStore) RenewLease(ctx context.Context, workspaceID, runID, owner string, epoch uint64, leaseUntil time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(workspaceID, runID)
	rec, ok := s.runs[k]
	if !ok {
		return ErrRunNotFound
	}
	if rec.WriterEpoch != epoch || rec.LeaseOwner != owner || !rec.hasActiveLease(s.now()) {
		return ErrLeaseLost
	}
	u := leaseUntil.UTC()
	rec.LeaseUntil = &u
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

// SaveCheckpoint updates sandbox/session/cursor state under writer_epoch fencing.
func (s *MemoryStore) SaveCheckpoint(ctx context.Context, workspaceID, runID string, epoch uint64, cp Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(workspaceID, runID)
	rec, ok := s.runs[k]
	if !ok {
		return ErrRunNotFound
	}
	if rec.WriterEpoch != epoch || !rec.hasActiveLease(s.now()) {
		return transcriptstore.ErrStaleEpoch
	}
	if err := cp.applyDAGCheckpoint(&rec); err != nil {
		return err
	}
	rec.SandboxID = cp.SandboxID
	applyCheckpointProgress(&rec, cp)
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

func (cp Checkpoint) applyDAGCheckpoint(rec *RunRecord) error {
	if cp.DAGState == nil {
		return nil
	}
	if cp.dagResult == nil {
		if rec.Result.DAGRevision != 0 {
			return transcriptstore.ErrStaleEpoch
		}
	} else {
		next := rec.Result
		cp.dagResult.applyTo(&next)
		if cp.dagResult.Revision != rec.Result.DAGRevision+1 && !cp.matchesDAGCheckpoint(*rec, next) {
			return ErrLeaseLost
		}
		rec.Result = next
	}
	rec.DAGCheckpoint = maps.Clone(cp.DAGState)
	return nil
}

func (cp Checkpoint) matchesDAGCheckpoint(rec RunRecord, result RunResult) bool {
	return cp.dagResult.Revision == rec.Result.DAGRevision &&
		maps.Equal(cp.DAGState, rec.DAGCheckpoint) &&
		reflect.DeepEqual(result, rec.Result)
}

// CompleteRun transitions an epoch-matched run into StateCompleted.
func (s *MemoryStore) CompleteRun(ctx context.Context, workspaceID, runID string, epoch uint64, res RunResult) error {
	return s.finishRun(ctx, workspaceID, runID, epoch, StateCompleted, "", res)
}

// FailRun transitions an epoch-matched run into StateFailed.
func (s *MemoryStore) FailRun(ctx context.Context, workspaceID, runID string, epoch uint64, msg string, res RunResult) error {
	return s.finishRun(ctx, workspaceID, runID, epoch, StateFailed, msg, res)
}

func (s *MemoryStore) finishRun(ctx context.Context, workspaceID, runID string, epoch uint64, state RunState, msg string, res RunResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(workspaceID, runID)
	rec, ok := s.runs[k]
	if !ok {
		return ErrRunNotFound
	}
	if rec.WriterEpoch != epoch || !rec.hasActiveLease(s.now()) || rec.Result.DAGRevision != res.DAGRevision {
		return ErrLeaseLost
	}
	rec.State = state
	rec.ErrorMessage = msg
	rec.Result = res
	rec.LeaseUntil = nil
	rec.SuspendedAt = nil
	rec.WaitExpiresAt = nil
	rec.WaitKind = WaitKindNone
	rec.PendingApproval = nil
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

// CancelRun moves any non-terminal run to StateCanceled and advances writer_epoch to fence active writers.
func (s *MemoryStore) CancelRun(ctx context.Context, workspaceID, runID string, msg string) (RunRecord, error) {
	if err := ctx.Err(); err != nil {
		return RunRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(workspaceID, runID)
	rec, ok := s.runs[k]
	if !ok {
		return RunRecord{}, ErrRunNotFound
	}
	if !rec.State.Terminal() {
		rec.State = StateCanceled
		rec.ErrorMessage = msg
		rec.WriterEpoch++
		rec.LeaseUntil = nil
		rec.SuspendedAt = nil
		rec.WaitExpiresAt = nil
		rec.WaitKind = WaitKindNone
		rec.PendingApproval = nil
		rec.UpdatedAt = s.now().UTC()
		s.runs[k] = rec
	}
	return rec, nil
}

// ParkWaitingRun pauses execution in StateWaiting while preserving DAG checkpoint and sandbox reference.
func (s *MemoryStore) ParkWaitingRun(ctx context.Context, workspaceID, runID string, epoch uint64, sandboxID string, dagState map[string]dagengine.State, wait ...InvocationRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(workspaceID, runID)
	rec, ok := s.runs[k]
	if !ok {
		return ErrRunNotFound
	}
	if rec.WriterEpoch != epoch || !rec.hasActiveLease(s.now()) {
		return ErrLeaseLost
	}
	rec.State = StateWaiting
	rec.WaitKind = WaitKindChildTask
	rec.WaitRevision++
	rec.Result.ChildWait = childWaitForInvocation(wait)
	if rec.Result.ChildWait != nil {
		rec.Result.ChildWait.Revision = rec.WaitRevision
	}
	rec.SandboxID = sandboxID
	if sandboxID == "" {
		rec.ACPSessionID = ""
		rec.ShimPID = 0
		rec.Result.NodeSessions = nil
	}
	rec.LeaseUntil = nil
	rec.DAGCheckpoint = maps.Clone(dagState)
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

func applyCheckpointProgress(rec *RunRecord, cp Checkpoint) {
	if cp.SandboxIncarnation > rec.SandboxIncarnation {
		rec.SandboxIncarnation = cp.SandboxIncarnation
		rec.ACPSessionID = cp.ACPSessionID
		rec.ShimPID = cp.ShimPID
		rec.Result.NodeSessions = nil
	} else {
		if cp.ACPSessionID != "" {
			rec.ACPSessionID = cp.ACPSessionID
		}
		if cp.ShimPID > 0 {
			rec.ShimPID = cp.ShimPID
		}
	}
	if cp.NodeSessions != nil {
		rec.Result.NodeSessions = maps.Clone(cp.NodeSessions)
	}
	if cp.CursorSeq > rec.CursorSeq {
		rec.CursorSeq = cp.CursorSeq
	}
}

// ResumeWaitingRun moves a StateWaiting run back to StateQueued with optional human reply input.
func (s *MemoryStore) ResumeWaitingRun(ctx context.Context, workspaceID, runID, message string) (RunRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return RunRecord{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(workspaceID, runID)
	rec, ok := s.runs[k]
	if !ok {
		return RunRecord{}, false, ErrRunNotFound
	}
	if rec.State != StateWaiting || (rec.WaitKind != WaitKindNone && rec.WaitKind != WaitKindChildTask) {
		return rec, false, nil
	}
	rec.State = StateQueued
	rec.WaitKind = WaitKindNone
	rec.LeaseOwner = ""
	rec.LeaseUntil = nil
	rec.SuspendedAt = nil
	rec.WaitExpiresAt = nil
	rec.Result.PendingInput = message
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return rec, true, nil
}

// SaveBundleKey persists the S3 bundle backup key for sandboxless waiting/recovery.
func (s *MemoryStore) SaveBundleKey(ctx context.Context, workspaceID, runID string, epoch uint64, bundleKey string) error {
	return s.updateRunResultEpochFenced(ctx, workspaceID, runID, epoch, true, func(res *RunResult) {
		res.BundleObjectKey = bundleKey
	})
}

// SaveTraceParent stores the serialized OTel traceparent across park/resume boundaries for SpanLink wiring.
func (s *MemoryStore) SaveTraceParent(ctx context.Context, workspaceID, runID string, epoch uint64, traceParent string) error {
	return s.updateRunResultEpochFenced(ctx, workspaceID, runID, epoch, false, func(res *RunResult) {
		res.TraceParent = traceParent
	})
}

func (s *MemoryStore) updateRunResultEpochFenced(ctx context.Context, workspaceID, runID string, epoch uint64, requireLease bool, mutate func(*RunResult)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := runMapKey(workspaceID, runID)
	rec, ok := s.runs[k]
	if !ok {
		return ErrRunNotFound
	}
	if rec.WriterEpoch != epoch || (requireLease && !rec.hasActiveLease(s.now())) {
		return ErrLeaseLost
	}
	mutate(&rec.Result)
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

// RecordInvocation records or returns an existing idempotent parent->child task invocation.
func (s *MemoryStore) RecordInvocation(ctx context.Context, inv InvocationRecord) (InvocationRecord, error) {
	if err := ctx.Err(); err != nil {
		return InvocationRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.invocations[inv.IdempotencyKey]; ok {
		return existing, nil
	}
	ts := s.now().UTC()
	inv.CreatedAt = ts
	inv.UpdatedAt = ts
	if inv.State == "" {
		inv.State = InvocationPending
	}
	inv.ResultJSON = bytes.Clone(inv.ResultJSON)
	s.invocations[inv.IdempotencyKey] = inv
	return inv, nil
}
