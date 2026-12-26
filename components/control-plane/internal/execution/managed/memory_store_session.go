package managed

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
)

// ParkSessionIdleWarm parks a completed DomainSession turn into waiting(idle_warm),
// retaining the live sandbox for zero-cold-start follow-up turns until WaitExpiresAt.
func (s *MemoryStore) ParkSessionIdleWarm(
	ctx context.Context,
	workspaceID, runID string,
	epoch uint64,
	params SuspendParams,
) error {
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
	if rec.WriterEpoch != epoch || !rec.hasActiveLease(s.now()) || rec.Result.DAGRevision != params.Result.DAGRevision {
		return ErrLeaseLost
	}
	rec.State = StateWaiting
	rec.approvalGrant = toolApprovalGrant{}
	rec.WaitKind = WaitKindIdleWarm
	rec.PendingApproval = nil
	rec.SandboxID = params.SandboxID
	res := params.Result
	res.PendingInput = ""
	res.PendingInputFiles = nil
	res.TurnCount++
	rec.Result = res
	rec.DAGCheckpoint = make(map[string]dagengine.State)
	if params.ElapsedDeltaMs > 0 {
		rec.ActiveElapsedMs += params.ElapsedDeltaMs
	}
	suspendedAt := params.SuspendedAt.UTC()
	expiresAt := params.WaitExpiresAt.UTC()
	rec.SuspendedAt = &suspendedAt
	rec.WaitExpiresAt = &expiresAt
	rec.WaitRevision++
	rec.LeaseUntil = nil
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

// DemoteExpiredIdleWarm returns waiting(idle_warm) sessions whose warm keepalive TTL expired.
func (s *MemoryStore) DemoteExpiredIdleWarm(ctx context.Context, now time.Time, limit int) ([]RunRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	utc := now.UTC()
	var due []RunRecord
	for _, rec := range s.runs {
		if len(due) >= limit {
			break
		}
		if rec.State != StateWaiting || rec.WaitKind != WaitKindIdleWarm || rec.WaitExpiresAt == nil {
			continue
		}
		if rec.WaitExpiresAt.After(utc) {
			continue
		}
		due = append(due, cloneRunRecord(rec))
	}
	return due, nil
}

func (s *MemoryStore) deferWarmSnapshotRetry(ctx context.Context, expected RunRecord, retryAt time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !canDeferWarmSnapshotRetry(expected, retryAt) {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := runMapKey(expected.WorkspaceID, expected.RunID)
	current, ok := s.runs[key]
	if !ok || !matchesWarmSnapshotRetry(current, expected) {
		return false, nil
	}
	expires := retryAt.UTC()
	current.WaitExpiresAt = &expires
	current.WaitRevision++
	current.UpdatedAt = s.now().UTC()
	s.runs[key] = current
	return true, nil
}

func canDeferWarmSnapshotRetry(expected RunRecord, retryAt time.Time) bool {
	return expected.State == StateWaiting && expected.WaitKind == WaitKindIdleWarm &&
		expected.WaitExpiresAt != nil && retryAt.After(*expected.WaitExpiresAt)
}

func matchesWarmSnapshotRetry(current, expected RunRecord) bool {
	return matchesWarmSession(current, expected) && current.ClusterID == expected.ClusterID &&
		current.WaitExpiresAt != nil && current.WaitExpiresAt.Equal(*expected.WaitExpiresAt)
}

// MarkSessionIdleCold transitions an idle_warm session into sandboxless idle_cold under wait_revision CAS.
func (s *MemoryStore) MarkSessionIdleCold(ctx context.Context, expected RunRecord) (RunRecord, bool, error) {
	workspaceID, runID, result := expected.WorkspaceID, expected.RunID, expected.Result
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
	if !matchesWarmSession(rec, expected) {
		return cloneRunRecord(rec), false, nil
	}
	rec.SandboxID = ""
	rec.ACPSessionID = ""
	rec.ShimPID = 0
	result.NodeSessions = nil
	rec.Result = result
	rec.WaitKind = WaitKindIdleCold
	rec.WaitExpiresAt = nil
	rec.WaitRevision++
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return cloneRunRecord(rec), true, nil
}

func (s *MemoryStore) AppendSessionTurn(ctx context.Context, workspaceID, runID, input string) (RunRecord, error) {
	return s.AppendSessionTurnWithFiles(ctx, workspaceID, runID, input, nil)
}

func (s *MemoryStore) AppendSessionTurnWithFiles(ctx context.Context, workspaceID, runID, input string, files []WorkspaceInputFileRef) (RunRecord, error) {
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
	if err := classifySessionTurnError(rec); err != nil {
		return RunRecord{}, err
	}
	rec.State = StateQueued
	rec.WaitKind = WaitKindNone
	rec.PendingApproval = nil
	rec.LeaseOwner = ""
	rec.LeaseUntil = nil
	rec.SuspendedAt = nil
	rec.WaitExpiresAt = nil
	rec.WaitRevision++
	rec.Result.PendingInput = input
	rec.Result.PendingInputFiles = slices.Clone(files)
	rec.DAGCheckpoint = make(map[string]dagengine.State)
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return cloneRunRecord(rec), nil
}

// ResolveToolApproval settles a pending WaitKindApproval under strict wait_revision and approvalID CAS.
func (s *MemoryStore) ResolveToolApproval(
	ctx context.Context,
	workspaceID, runID, approvalID string,
	expectedWaitRev uint64,
	decision ToolApprovalDecision,
) (RunRecord, bool, error) {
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
	now := s.now().UTC()
	if rec.State != StateWaiting || rec.WaitKind != WaitKindApproval || rec.WaitRevision != expectedWaitRev ||
		(rec.WaitExpiresAt != nil && !rec.WaitExpiresAt.IsZero() && !rec.WaitExpiresAt.After(now)) ||
		rec.PendingApproval == nil || rec.PendingApproval.ApprovalID == "" || rec.PendingApproval.ApprovalID != approvalID {
		return cloneRunRecord(rec), false, ErrApprovalConflict
	}
	resolved := normalizeApprovalDecision(approvalID, decision, now)
	resolved.ToolName = rec.PendingApproval.ToolName
	grant, err := newToolApprovalGrant(rec, resolved.Approved)
	if err != nil {
		return RunRecord{}, false, err
	}
	rec.approvalGrant = grant
	rec.State = StateQueued
	rec.WaitKind = WaitKindNone
	rec.PendingApproval = nil
	rec.LeaseOwner = ""
	rec.LeaseUntil = nil
	rec.SuspendedAt = nil
	rec.WaitExpiresAt = nil
	rec.WaitRevision++
	rec.Result.LastApprovalDecision = &resolved
	rec.Result.PendingInput = formatApprovalResumeInput(resolved)
	rec.DAGCheckpoint = maps.Clone(rec.DAGCheckpoint)
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return cloneRunRecord(rec), true, nil
}

func classifySessionTurnError(rec RunRecord) error {
	if rec.Domain != DomainSession || rec.State.Terminal() {
		return ErrInvalidSpec
	}
	if rec.State == StateQueued || rec.State == StateRunning {
		return ErrSessionBusy
	}
	if rec.State == StateWaiting && rec.WaitKind == WaitKindApproval {
		return ErrApprovalPending
	}
	if rec.State == StateWaiting && (rec.WaitKind == WaitKindIdleWarm || rec.WaitKind == WaitKindIdleCold) {
		return nil
	}
	return ErrSessionBusy
}

func normalizeApprovalDecision(approvalID string, dec ToolApprovalDecision, now time.Time) ToolApprovalDecision {
	dec.ApprovalID = approvalID
	if dec.ResolvedAt.IsZero() {
		dec.ResolvedAt = now.UTC()
	}
	return dec
}

func formatApprovalResumeInput(dec ToolApprovalDecision) string {
	status := "rejected"
	if dec.Approved {
		status = "approved"
	}
	reason := strings.TrimSpace(dec.Reason)
	if reason == "" {
		return fmt.Sprintf("Tool approval %s (%s)", status, dec.ApprovalID)
	}
	return fmt.Sprintf("Tool approval %s (%s): %s", status, dec.ApprovalID, reason)
}

func (s *MemoryStore) FailWarmSession(ctx context.Context, expected RunRecord) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := runMapKey(expected.WorkspaceID, expected.RunID)
	r, ok := s.runs[key]
	if !ok || !matchesWarmSession(r, expected) {
		return false, nil
	}
	r.State, r.ErrorMessage, r.WaitKind = StateFailed, "idle_snapshot_failed", WaitKindNone
	r.LeaseUntil, r.SuspendedAt, r.WaitExpiresAt = nil, nil, nil
	r.SandboxID, r.ACPSessionID, r.ShimPID = "", "", 0
	r.Result.NodeSessions = nil
	r.WaitRevision++
	r.UpdatedAt = s.now().UTC()
	s.runs[key] = r
	return true, nil
}

func matchesWarmSession(r, expected RunRecord) bool {
	return r.State == StateWaiting && r.WaitKind == WaitKindIdleWarm && r.WaitRevision == expected.WaitRevision &&
		r.WriterEpoch == expected.WriterEpoch && r.SandboxID == expected.SandboxID && r.SandboxIncarnation == expected.SandboxIncarnation
}
