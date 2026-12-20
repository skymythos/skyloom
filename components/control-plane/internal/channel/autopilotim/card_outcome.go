package autopilotim

import (
	"context"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
)

type runOutcomeKind uint8

const (
	runOutcomePending runOutcomeKind = iota
	runOutcomeApproval
	runOutcomeCompleted
	runOutcomeCanceled
	runOutcomeFailed
)

type runOutcome struct {
	kind      runOutcomeKind
	text      string
	approval  *managed.ToolApprovalRequest
	waitRev   uint64
	usage     managed.ModelUsage
	activeMs  int64
	cursorSeq uint64
}

func (b *Bridge) checkRunOutcomeDetailed(ctx context.Context, sess autopilot.Session, baseTurn int, baseRev uint64) runOutcome {
	if b.service == nil || b.service.Orch == nil {
		return runOutcome{kind: runOutcomePending}
	}
	rec, err := b.service.Orch.GetRun(ctx, sess.WorkspaceID, sess.ManagedRunID)
	if err != nil {
		return runOutcome{kind: runOutcomePending}
	}
	switch rec.State {
	case managed.StateWaiting:
		return evalWaitingOutcome(rec, baseTurn, baseRev)
	case managed.StateCompleted, managed.StateCanceled, managed.StateFailed:
		return evalTerminalOutcome(rec)
	case managed.StateQueued, managed.StateRunning:
		return pendingOutcome(rec)
	default:
		return pendingOutcome(rec)
	}
}

func pendingOutcome(rec managed.RunRecord) runOutcome {
	return runOutcome{
		kind:      runOutcomePending,
		usage:     rec.Result.Nodes["agent"].Usage,
		activeMs:  rec.ActiveElapsedMs,
		cursorSeq: rec.CursorSeq,
	}
}

func evalWaitingOutcome(rec managed.RunRecord, baseTurn int, baseRev uint64) runOutcome {
	usage := rec.Result.Nodes["agent"].Usage
	if rec.WaitKind == managed.WaitKindApproval && rec.PendingApproval != nil && rec.WaitRevision > baseRev {
		return runOutcome{
			kind:      runOutcomeApproval,
			text:      formatApprovalPrompt(rec.PendingApproval),
			approval:  rec.PendingApproval,
			waitRev:   rec.WaitRevision,
			usage:     usage,
			activeMs:  rec.ActiveElapsedMs,
			cursorSeq: rec.CursorSeq,
		}
	}
	isIdle := rec.WaitKind == managed.WaitKindIdleWarm || rec.WaitKind == managed.WaitKindIdleCold
	if isIdle && (rec.Result.TurnCount > baseTurn || rec.WaitRevision > baseRev) {
		return runOutcome{
			kind:      runOutcomeCompleted,
			text:      extractAgentOutput(rec),
			usage:     usage,
			activeMs:  rec.ActiveElapsedMs,
			cursorSeq: rec.CursorSeq,
		}
	}
	return pendingOutcome(rec)
}

func evalTerminalOutcome(rec managed.RunRecord) runOutcome {
	kind := runOutcomeFailed
	switch rec.State {
	case managed.StateCompleted:
		kind = runOutcomeCompleted
	case managed.StateCanceled:
		kind = runOutcomeCanceled
	case managed.StateQueued, managed.StateRunning, managed.StateWaiting, managed.StateFailed:
	}
	return runOutcome{
		kind:      kind,
		text:      evalTerminalRun(rec),
		usage:     rec.Result.Nodes["agent"].Usage,
		activeMs:  rec.ActiveElapsedMs,
		cursorSeq: rec.CursorSeq,
	}
}

func (b *Bridge) currentRunCursorAndUsage(ctx context.Context, workspaceID, runID string) (uint64, managed.ModelUsage, int64) {
	if b.service == nil || b.service.Orch == nil || strings.TrimSpace(runID) == "" {
		return 0, managed.ModelUsage{}, 0
	}
	rec, err := b.service.Orch.GetRun(ctx, workspaceID, runID)
	if err != nil {
		return 0, managed.ModelUsage{}, 0
	}
	return rec.CursorSeq, rec.Result.Nodes["agent"].Usage, rec.ActiveElapsedMs
}

func (b *Bridge) subscribeLiveEventsFrom(ctx context.Context, sess autopilot.Session, afterSeq uint64) (<-chan managed.LiveEvent, func()) {
	sub, err := b.service.SubscribeSession(ctx, sess.WorkspaceID, sess.ID, afterSeq)
	if err != nil {
		return nil, func() {}
	}
	return sub.Events, sub.Cancel
}
