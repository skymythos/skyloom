package managed

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
)

func cloneRunRecord(rec RunRecord) RunRecord {
	if rec.Result.ChildWait != nil {
		wait := *rec.Result.ChildWait
		rec.Result.ChildWait = &wait
	}
	rec.DAGCheckpoint = maps.Clone(rec.DAGCheckpoint)
	rec.PendingApproval = cloneToolApprovalRequest(rec.PendingApproval)
	rec.Result.Nodes = cloneNodeResults(rec.Result.Nodes)
	rec.Result.NodeDispatches = cloneNodeDispatches(rec.Result.NodeDispatches)
	rec.Result.NodeAttempts = maps.Clone(rec.Result.NodeAttempts)
	rec.Result.NodeSessions = maps.Clone(rec.Result.NodeSessions)
	rec.Result.ReworkCounts = maps.Clone(rec.Result.ReworkCounts)
	rec.Result.ReworkFeedback = maps.Clone(rec.Result.ReworkFeedback)
	rec.Result.ResumeReceipts = maps.Clone(rec.Result.ResumeReceipts)
	rec.Result.StageDirectives = maps.Clone(rec.Result.StageDirectives)
	rec.Result.LastApprovalDecision = cloneToolApprovalDecision(rec.Result.LastApprovalDecision)
	if len(rec.Result.PendingInputFiles) > 0 {
		rec.Result.PendingInputFiles = append([]WorkspaceInputFileRef(nil), rec.Result.PendingInputFiles...)
	}
	if len(rec.Spec.InitialInputFiles) > 0 {
		rec.Spec.InitialInputFiles = append([]WorkspaceInputFileRef(nil), rec.Spec.InitialInputFiles...)
	}
	return rec
}

func applyRestoredSandboxState(rec *RunRecord, sandboxID string, runtimeGeneration int, executionGeneration uint64, now time.Time) {
	if trimmed := strings.TrimSpace(sandboxID); trimmed != "" {
		rec.SandboxID = trimmed
	}
	rec.SandboxIncarnation = max(rec.SandboxIncarnation+1, runtimeGeneration)
	rec.ACPSessionID = ""
	rec.ShimPID = 0
	rec.Result.NodeSessions = nil
	rec.Result.RuntimeGeneration = max(runtimeGeneration, 1)
	rec.Result.ExecutionGeneration = max(rec.EffectiveExecutionGeneration(), executionGeneration)
	rec.UpdatedAt = now.UTC()
}

func applyStageResumeState(rec *RunRecord, update StageResumeUpdate, now time.Time) {
	if rec.DAGCheckpoint == nil {
		rec.DAGCheckpoint = make(map[string]dagengine.State)
	}
	if rec.Result.NodeAttempts == nil {
		rec.Result.NodeAttempts = make(map[string]int)
	}
	if rec.Result.ResumeReceipts == nil {
		rec.Result.ResumeReceipts = make(map[string]ResumeCommandReceipt)
	}
	for _, nodeID := range update.ResetNodes {
		rec.DAGCheckpoint[nodeID] = dagengine.Pending
		delete(rec.Result.Nodes, nodeID)
		delete(rec.Result.NodeDispatches, nodeID)
		delete(rec.Result.StageDirectives, nodeID)
		delete(rec.Result.NodeSessions, nodeID)
	}
	maps.Copy(rec.Result.NodeAttempts, update.NextAttempts)
	if directive := strings.TrimSpace(update.Directive); directive != "" {
		if rec.Result.StageDirectives == nil {
			rec.Result.StageDirectives = make(map[string]string)
		}
		rec.Result.StageDirectives[update.WorkNodeID] = directive
	}
	if trimmed := strings.TrimSpace(update.SandboxID); trimmed != "" && trimmed != rec.SandboxID {
		rec.SandboxID = trimmed
		rec.SandboxIncarnation = max(rec.SandboxIncarnation+1, update.RuntimeGeneration)
	}
	rec.ACPSessionID = ""
	rec.ShimPID = 0
	rec.ErrorMessage = ""
	rec.LeaseOwner = ""
	rec.LeaseUntil = nil
	rec.SuspendedAt = nil
	rec.WaitExpiresAt = nil
	rec.State = StateQueued
	rec.Result.RuntimeGeneration = max(update.RuntimeGeneration, 1)
	rec.Result.ExecutionGeneration = max(update.ExecutionGeneration, 1)
	rec.Result.ReconciliationRequired = false
	rec.Result.CheckpointID = update.CheckpointID
	rec.Result.CheckpointSHA256 = update.CheckpointSHA256
	rec.Result.ResumeReceipts[update.Receipt.CommandID] = update.Receipt
	rec.UpdatedAt = now.UTC()
}

// BindRestoredSandbox attaches a restored E2B sandbox handle and advances generation metadata.
func (s *MemoryStore) BindRestoredSandbox(
	ctx context.Context,
	workspaceID, runID, sandboxID string,
	runtimeGeneration int,
	executionGeneration uint64,
) (RunRecord, error) {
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
	if rec.State == StateRunning || rec.State == StateQueued {
		return RunRecord{}, ErrRunBusy
	}
	rec = cloneRunRecord(rec)
	applyRestoredSandboxState(&rec, sandboxID, runtimeGeneration, executionGeneration, s.now())
	s.runs[k] = rec
	return cloneRunRecord(rec), nil
}

// ResumeStageRun resets target and downstream DAG nodes and re-queues the run idempotently.
func (s *MemoryStore) ResumeStageRun(ctx context.Context, workspaceID, runID string, update StageResumeUpdate) (RunRecord, error) {
	return s.resumePrepared(ctx, workspaceID, runID, update, nil)
}

func (s *MemoryStore) resumePrepared(ctx context.Context, workspaceID, runID string, update StageResumeUpdate, prepare func(RunRecord) error) (RunRecord, error) {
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
	if _, exists := rec.Result.ResumeReceipts[update.Receipt.CommandID]; exists {
		return cloneRunRecord(rec), nil
	}
	if rec.State == StateRunning || rec.State == StateQueued {
		return RunRecord{}, ErrRunBusy
	}
	if prepare != nil {
		if err := prepare(rec); err != nil {
			return RunRecord{}, err
		}
	}
	rec = cloneRunRecord(rec)
	applyStageResumeState(&rec, update, s.now())
	s.runs[k] = rec
	return cloneRunRecord(rec), nil
}
