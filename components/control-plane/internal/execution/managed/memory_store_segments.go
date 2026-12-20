package managed

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

// CompleteInvocationByChildTask updates the matching invocation and re-queues waiting parent runs
// only once no other sibling invocation remains pending.
func (s *MemoryStore) CompleteInvocationByChildTask(ctx context.Context, childTaskID string, state InvocationState, resultJSON []byte) (InvocationRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return InvocationRecord{}, false, err
	}
	if !terminalInvocationState(state) {
		return InvocationRecord{}, false, ErrInvalidSpec
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, ok := s.findInvocationLocked(childTaskID)
	if !ok {
		return InvocationRecord{}, false, ErrInvocationNotFound
	}
	if inv.State != InvocationPending {
		return inv, false, nil
	}
	inv.State = state
	inv.ResultJSON = bytes.Clone(resultJSON)
	inv.UpdatedAt = s.now().UTC()
	s.invocations[inv.IdempotencyKey] = inv
	return inv, s.maybeWakeParentLocked(inv), nil
}

func (s *MemoryStore) findInvocationLocked(childTaskID string) (InvocationRecord, bool) {
	var match InvocationRecord
	found := false
	for _, inv := range s.invocations {
		if inv.ChildTaskID != childTaskID {
			continue
		}
		if found {
			return InvocationRecord{}, false
		}
		match, found = inv, true
	}
	return match, found
}

func terminalInvocationState(state InvocationState) bool {
	return state == InvocationCompleted || state == InvocationFailed || state == InvocationCanceled
}

func (s *MemoryStore) maybeWakeParentLocked(inv InvocationRecord) bool {
	rk := runMapKey(inv.WorkspaceID, inv.ParentRunID)
	parent, ok := s.runs[rk]
	if !ok || !waitingForInvocation(parent, inv) {
		return false
	}
	if currentParkedChildWait(parent) == nil && s.hasOtherPendingInvocationLocked(inv.WorkspaceID, inv.ParentRunID, inv.ChildTaskID) {
		return false
	}
	parent.State = StateQueued
	parent.WaitKind = WaitKindNone
	parent.SuspendedAt = nil
	parent.WaitExpiresAt = nil
	parent.UpdatedAt = inv.UpdatedAt
	s.runs[rk] = parent
	return true
}

func waitingForInvocation(parent RunRecord, inv InvocationRecord) bool {
	if parent.State != StateWaiting || !childWaitMatches(parent, inv) {
		return false
	}
	if wait := currentParkedChildWait(parent); wait != nil {
		return wait.matches(inv)
	}
	if attempt := parent.Result.NodeAttempts[inv.NodeID]; attempt > 0 && !invocationMatchesAttempt(inv, attempt) {
		return false
	}
	for _, nr := range parent.Result.Nodes {
		if nr.WaitingForChildTasks {
			return childReceiptMatches(parent.Result.Nodes[inv.NodeID], inv)
		}
	}
	return true
}

func childWaitMatches(parent RunRecord, inv InvocationRecord) bool {
	switch parent.WaitKind {
	case WaitKindChildTask:
		return true
	case WaitKindNone:
		if parent.WaitRevision == 0 {
			return true
		}
		wait := parent.Result.Nodes[inv.NodeID].ExternalWait
		return wait != nil && wait.TaskID == inv.ChildTaskID && dagWaitKind(parent.Result.Nodes) == WaitKindChildTask
	default:
		return false
	}
}

func childReceiptMatches(nr NodeResult, inv InvocationRecord) bool {
	return nr.WaitingForChildTasks && (nr.ExternalWait == nil || nr.ExternalWait.TaskID == "" || nr.ExternalWait.TaskID == inv.ChildTaskID)
}

func (s *MemoryStore) hasOtherPendingInvocationLocked(workspaceID, parentRunID, excludeChildID string) bool {
	for _, inv := range s.invocations {
		if inv.WorkspaceID == workspaceID &&
			inv.ParentRunID == parentRunID &&
			inv.ChildTaskID != excludeChildID &&
			inv.State == InvocationPending {
			return true
		}
	}
	return false
}

// ListInvocations lists recorded child task invocations for one parent run.
func (s *MemoryStore) ListInvocations(ctx context.Context, workspaceID, parentRunID string) ([]InvocationRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []InvocationRecord
	for _, inv := range s.invocations {
		if inv.WorkspaceID == workspaceID && inv.ParentRunID == parentRunID {
			out = append(out, inv)
		}
	}
	slices.SortFunc(out, func(a, b InvocationRecord) int {
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return out, nil
}

func sameSegmentSlot(a, b transcriptstore.SegmentMeta) bool {
	return a.Key.WorkspaceID == b.Key.WorkspaceID &&
		a.Key.RunID == b.Key.RunID &&
		a.Key.NodeID == b.Key.NodeID &&
		a.Key.Attempt == b.Key.Attempt &&
		a.SegIndex == b.SegIndex
}

// CommitSegment upserts a transcript segment pointer only when writer_epoch >= active and existing epochs.
func (s *MemoryStore) CommitSegment(ctx context.Context, meta transcriptstore.SegmentMeta) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.runs[runMapKey(meta.Key.WorkspaceID, meta.Key.RunID)]
	if ok && meta.Key.WriterEpoch < rec.WriterEpoch {
		return fmt.Errorf("%w: segment epoch %d < active epoch %d", transcriptstore.ErrStaleEpoch, meta.Key.WriterEpoch, rec.WriterEpoch)
	}
	for i, existing := range s.segments {
		if !sameSegmentSlot(existing, meta) {
			continue
		}
		if meta.Key.WriterEpoch < existing.Key.WriterEpoch {
			return fmt.Errorf("%w: segment epoch %d < existing epoch %d", transcriptstore.ErrStaleEpoch, meta.Key.WriterEpoch, existing.Key.WriterEpoch)
		}
		s.segments[i] = meta
		return nil
	}
	s.segments = append(s.segments, meta)
	return nil
}

// ListSegments returns committed segments for (workspaceID, runID, nodeID, attempt).
func (s *MemoryStore) ListSegments(ctx context.Context, workspaceID, runID, nodeID string, attempt int) ([]transcriptstore.SegmentMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []transcriptstore.SegmentMeta
	for _, seg := range s.segments {
		if seg.Key.WorkspaceID == workspaceID &&
			seg.Key.RunID == runID &&
			seg.Key.NodeID == nodeID &&
			seg.Key.Attempt == attempt {
			out = append(out, seg)
		}
	}
	sortRunSegments(out)
	return out, nil
}

// ListRunSegments returns all ordered transcript segments across nodes and attempts for one run.
func (s *MemoryStore) ListRunSegments(ctx context.Context, workspaceID, runID string) ([]transcriptstore.SegmentMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []transcriptstore.SegmentMeta
	for _, seg := range s.segments {
		if seg.Key.WorkspaceID == workspaceID && seg.Key.RunID == runID {
			out = append(out, seg)
		}
	}
	sortRunSegments(out)
	return out, nil
}

func sortRunSegments(segs []transcriptstore.SegmentMeta) {
	slices.SortFunc(segs, func(a, b transcriptstore.SegmentMeta) int {
		if a.SeqStart != b.SeqStart {
			if a.SeqStart < b.SeqStart {
				return -1
			}
			return 1
		}
		if a.Key.Attempt != b.Key.Attempt {
			return a.Key.Attempt - b.Key.Attempt
		}
		return a.SegIndex - b.SegIndex
	})
}
