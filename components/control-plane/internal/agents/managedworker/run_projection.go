package managedworker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func (w *Worker) projectRun(ctx context.Context, rec managed.RunRecord, req *automation.ExecuteRequest) (automation.Run, error) {
	identity, err := w.executionIdentity(ctx, rec)
	if err != nil {
		return automation.Run{}, err
	}
	run := automation.Run{
		ID:            rec.RunID,
		WorkspaceID:   rec.WorkspaceID,
		Status:        projectRunStatus(rec.State),
		Failure:       rec.ErrorMessage,
		WriterEpoch:   rec.WriterEpoch,
		Sequence:      rec.CursorSeq,
		SuspendedAt:   rec.SuspendedAt,
		WaitExpiresAt: rec.WaitExpiresAt,
		WaitRevision:  rec.WaitRevision,
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
		Nodes:         make([]automation.NodeResult, 0, len(rec.Spec.Nodes)),
	}
	if req != nil {
		run.DefinitionID = req.Revision.Definition.ID
		run.DefinitionName = req.Revision.Definition.Name
		run.Revision = req.Revision.Definition.Revision
		run.RunAs = req.Revision.Definition.RunAs
	}
	if identity != nil {
		run.Digest = identity.Digest
		run.ExecutionGeneration = identity.Generation
	}
	generation := run.ExecutionGeneration
	if generation == 0 {
		generation = rec.EffectiveExecutionGeneration()
	}
	nodes, totalIn, totalOut, hasUsage, totalActiveMillis := projectRunNodes(rec, generation)
	run.Nodes = nodes
	run.ActiveMillis = resolveRunActiveMillis(rec, totalActiveMillis)
	if hasUsage {
		run.Usage = &automation.Usage{InputTokens: totalIn, OutputTokens: totalOut}
	}
	return run, nil
}

func projectRunNodes(rec managed.RunRecord, generation uint64) ([]automation.NodeResult, int64, int64, bool, int64) {
	nodes := make([]automation.NodeResult, 0, len(rec.Spec.Nodes))
	var totalIn, totalOut, totalActiveMillis int64
	var hasUsage bool
	for _, n := range rec.Spec.Nodes {
		item, inTok, outTok, nodeHasUsage, durMillis := projectRunNode(n, rec, generation)
		if nodeHasUsage {
			hasUsage = true
			totalIn += inTok
			totalOut += outTok
		}
		totalActiveMillis += durMillis
		nodes = append(nodes, item)
	}
	return nodes, totalIn, totalOut, hasUsage, totalActiveMillis
}

func resolveRunActiveMillis(rec managed.RunRecord, totalActiveMillis int64) int64 {
	if rec.ActiveElapsedMs > 0 {
		return rec.ActiveElapsedMs
	}
	if totalActiveMillis > 0 {
		return totalActiveMillis
	}
	if rec.State != managed.StateQueued && rec.State != managed.StateWaiting && rec.SuspendedAt == nil && rec.UpdatedAt.After(rec.CreatedAt) {
		return rec.UpdatedAt.Sub(rec.CreatedAt).Milliseconds()
	}
	return 0
}

func projectRunNode(n managed.NodeSpec, rec managed.RunRecord, generation uint64) (automation.NodeResult, int64, int64, bool, int64) {
	nr, hasRes := rec.Result.Nodes[n.ID]
	status := projectNodeStatus(managed.RunState(nr.State), rec.State)
	startedAt, finishedAt, durMillis := resolveNodeWindow(nr, rec, status)
	inTok, outTok, hasUsage, usage := projectNodeUsage(nr, hasRes)
	attempt := max(nr.Attempt, rec.Result.NodeAttempts[n.ID], 1)
	item := automation.NodeResult{
		ID:         n.ID,
		Status:     status,
		Attempt:    attempt,
		AttemptID:  nodeAttemptID(rec.RunID, n.ID, generation, attempt),
		Generation: generation,
		Error:      nr.Error,
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		Usage:      usage,
		Wait:       nr.ExternalWait,
	}
	if step := n.Automation; step != nil {
		item.ManagedAgentRef = &automation.ManagedAgentReference{AgentID: step.AgentID, Version: step.Version}
		item.ExecutionDigest = step.ExecutionDigest
		if status == "succeeded" {
			item.Output = maps.Clone(nr.AutomationOutput)
		}
	} else if nr.OutputText != "" {
		item.Output = automation.Values{"text": nr.OutputText, automation.ResultField: nr.OutputText}
	}
	return item, inTok, outTok, hasUsage, durMillis
}

func nodeAttemptID(runID, nodeID string, generation uint64, attempt int) string {
	if runID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d", runID, nodeID, generation, attempt)))
	return "attempt-" + hex.EncodeToString(sum[:16])
}

func resolveNodeWindow(nr managed.NodeResult, rec managed.RunRecord, status string) (time.Time, time.Time, int64) {
	startedAt, finishedAt := nr.StartedAt, nr.FinishedAt
	if slices.Contains([]string{"succeeded", "failed", "canceled"}, status) {
		if startedAt.IsZero() {
			startedAt = rec.CreatedAt
		}
		if finishedAt.IsZero() {
			finishedAt = rec.UpdatedAt
		}
	}
	if !startedAt.IsZero() && !finishedAt.IsZero() && finishedAt.After(startedAt) {
		return startedAt, finishedAt, finishedAt.Sub(startedAt).Milliseconds()
	}
	return startedAt, finishedAt, 0
}

func projectNodeUsage(nr managed.NodeResult, hasRes bool) (int64, int64, bool, *automation.Usage) {
	if !hasRes || (nr.Usage.InputTokens == 0 && nr.Usage.OutputTokens == 0) {
		return 0, 0, false, nil
	}
	inTok := clampTokenCount(nr.Usage.InputTokens)
	outTok := clampTokenCount(nr.Usage.OutputTokens)
	return inTok, outTok, true, &automation.Usage{InputTokens: inTok, OutputTokens: outTok}
}

func clampTokenCount(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func (w *Worker) executionIdentity(ctx context.Context, rec managed.RunRecord) (*managed.AutomationExecution, error) {
	if rec.Domain != managed.DomainAutomation {
		return nil, agentsservice.ErrNotFound
	}
	if rec.Spec.Automation != nil || w.lookupLegacyRun == nil {
		return rec.Spec.Automation, nil
	}
	admitted, err := w.lookupLegacyRun(ctx, rec.WorkspaceID, rec.RunID)
	if err != nil {
		return nil, err
	}
	// Legacy managed records executed only the initial generation. A
	// newer control-plane generation cannot adopt their observations.
	if admitted.ID != rec.RunID || admitted.WorkspaceID != rec.WorkspaceID || admitted.ExecutionGeneration > 1 || admitted.Digest == "" {
		return nil, agentsservice.ErrConflict
	}
	return &managed.AutomationExecution{Digest: admitted.Digest, Generation: 1}, nil
}

func projectRunStatus(state managed.RunState) string {
	if state == managed.StateCompleted {
		return "succeeded"
	}
	return string(state)
}

func projectNodeStatus(nodeState, runState managed.RunState) string {
	if nodeState == managed.StateCompleted {
		return "succeeded"
	}
	if nodeState != "" {
		return string(nodeState)
	}
	if runState == managed.StateCanceled {
		return "canceled"
	}
	return "pending"
}
