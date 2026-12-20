package managed

import (
	"context"
	"maps"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// SuspendWaitingRun checkpoints external-wait DAG state, increments WaitRevision, adds ElapsedDeltaMs
// to ActiveElapsedMs, and clears temporary lease state while preserving sandbox=="" if recycled.
func (s *MemoryStore) SuspendWaitingRun(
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
	rec.SandboxID = params.SandboxID
	if params.SandboxID == "" {
		rec.ACPSessionID = ""
		rec.ShimPID = 0
		rec.Result = params.Result
		rec.Result.NodeSessions = nil
	} else {
		rec.Result = params.Result
	}
	rec.DAGCheckpoint = maps.Clone(params.DAGState)
	if params.ElapsedDeltaMs > 0 {
		rec.ActiveElapsedMs += params.ElapsedDeltaMs
	}
	suspendedAt := params.SuspendedAt.UTC()
	expiresAt := params.WaitExpiresAt.UTC()
	rec.SuspendedAt = &suspendedAt
	rec.WaitExpiresAt = &expiresAt
	rec.WaitRevision++
	rec.WaitKind = params.WaitKind
	rec.PendingApproval = cloneToolApprovalRequest(params.PendingApproval)
	rec.LeaseUntil = nil
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

// AddActiveElapsed accumulates an active execution segment under writer_epoch fencing.
func (s *MemoryStore) AddActiveElapsed(ctx context.Context, workspaceID, runID string, epoch uint64, deltaMs int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deltaMs <= 0 {
		return nil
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
	rec.ActiveElapsedMs += deltaMs
	rec.UpdatedAt = s.now().UTC()
	s.runs[k] = rec
	return nil
}

// ExpireWaitingRuns transitions StateWaiting runs past WaitExpiresAt to StateFailed ("wait_expired").
func (s *MemoryStore) ExpireWaitingRuns(ctx context.Context, now time.Time, limit int) ([]RunRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	utc := now.UTC()
	var expired []RunRecord
	for k, rec := range s.runs {
		if len(expired) >= limit {
			break
		}
		if rec.State != StateWaiting || rec.WaitExpiresAt == nil || rec.WaitExpiresAt.After(utc) {
			continue
		}
		if rec.WaitKind == WaitKindIdleWarm || rec.WaitKind == WaitKindIdleCold {
			continue
		}
		rec.State = StateFailed
		rec.ErrorMessage = "wait_expired"
		rec.WriterEpoch++
		rec.LeaseUntil = nil
		rec.SuspendedAt = nil
		rec.WaitExpiresAt = nil
		rec.WaitKind = WaitKindNone
		rec.PendingApproval = nil
		rec.UpdatedAt = utc
		markExpiredNodesFailed(&rec, utc)
		s.runs[k] = rec
		expired = append(expired, cloneRunRecord(rec))
	}
	return expired, nil
}

func (s *MemoryStore) advanceToolApproval(ctx context.Context, workspaceID, runID string, expected toolApprovalGrant) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := runMapKey(workspaceID, runID)
	rec, ok := s.runs[key]
	if !ok || !rec.hasActiveLease(s.now()) || !expected.current(rec) || rec.approvalGrant != expected {
		return false, nil
	}
	rec.approvalGrant = expected.next()
	s.runs[key] = rec
	return true, nil
}

func (rec RunRecord) approvedMCPCall(call api.ManagedToolCall, now time.Time) bool {
	g := rec.approvalGrant
	return rec.WorkspaceID == call.WorkspaceID && rec.Domain == DomainSession && rec.Spec.WorkspaceScope != nil &&
		rec.Spec.WorkspaceScope.UserID == call.SessionID && rec.hasActiveLease(now) && g.current(rec) && g.Confirmed &&
		g.matches(call.ServerName, call.ToolName, call.ArgumentsHash)
}

func (s *MemoryStore) ConsumeMCPApproval(ctx context.Context, call api.ManagedToolCall) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !call.Valid() || call.ServerName == "fusion-managed" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var key string
	for k, rec := range s.runs {
		if !rec.approvedMCPCall(call, now) {
			continue
		}
		if key != "" {
			return false, nil
		}
		key = k
	}
	if key == "" {
		return false, nil
	}
	rec := s.runs[key]
	rec.approvalGrant = toolApprovalGrant{}
	s.runs[key] = rec
	return true, nil
}
