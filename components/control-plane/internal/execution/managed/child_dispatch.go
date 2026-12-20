package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
)

// ChildTaskDispatcher creates and cancels Coding Tasks invoked asynchronously by Automation nodes.
type ChildTaskDispatcher interface {
	CreateChildTask(ctx context.Context, workspaceID, idempotencyKey string, spec ChildTaskSpec) (string, error)
	CancelChildTask(ctx context.Context, workspaceID, childTaskID, reason string) error
}

var ErrChildTaskAcceptanceUnknown = errors.New("child task acceptance outcome unknown")

func (o *Orchestrator) tryHandleChildTaskNode(
	ctx context.Context,
	rec RunRecord,
	node NodeSpec,
) (bool, NodeResult, error) {
	attempt := max(rec.Result.NodeAttempts[node.ID], 1)
	invs, err := o.cfg.Store.ListInvocations(ctx, rec.WorkspaceID, rec.RunID)
	if err != nil {
		return true, NodeResult{NodeID: node.ID, Attempt: attempt, State: string(StateFailed), Error: err.Error()}, err
	}
	if existing, ok := latestInvocationForNode(invs, node.ID, attempt); ok {
		nr, invErr := resumeResultFromInvocation(existing)
		return true, nr, invErr
	}
	if node.ChildTask == nil {
		return false, NodeResult{}, nil
	}
	if o.cfg.ChildDispatcher == nil {
		msg := fmt.Sprintf("child task dispatcher unavailable for node %s", node.ID)
		return true, NodeResult{NodeID: node.ID, Attempt: attempt, State: string(StateFailed), Error: msg}, errors.New(msg)
	}
	idempotencyKey := childTaskIdempotencyKey(rec.WorkspaceID, rec.RunID, node.ID, attempt)
	spec := childTaskSpec(node)
	childTaskID, err := o.cfg.ChildDispatcher.CreateChildTask(ctx, rec.WorkspaceID, idempotencyKey, spec)
	if errors.Is(err, ErrChildTaskAcceptanceUnknown) {
		return true, pendingChildTaskRecovery(node.ID, attempt, err), err
	}
	if err != nil {
		return true, NodeResult{NodeID: node.ID, Attempt: attempt, State: string(StateFailed), Error: err.Error()}, err
	}
	inv, err := recordChildTaskInvocation(ctx, o.cfg.Store, rec, node.ID, attempt, idempotencyKey, childTaskID)
	if errors.Is(err, ErrInvalidSpec) {
		return true, NodeResult{NodeID: node.ID, Attempt: attempt, State: string(StateFailed), Error: err.Error()}, err
	}
	if err != nil {
		return true, pendingChildTaskRecovery(node.ID, attempt, fmt.Errorf("record accepted child task: %w", err)), err
	}
	nr, err := resumeResultFromInvocation(inv)
	return true, nr, err
}

func pendingChildTaskRecovery(nodeID string, attempt int, cause error) NodeResult {
	return NodeResult{NodeID: nodeID, Attempt: attempt, State: nodeOutcomeUnconfirmed,
		recoveryErr: fmt.Errorf("%w: %w", errDAGDependencyUnavailable, cause)}
}

type childAcceptanceRecovery func(context.Context, RunRecord, NodeSpec, int, string) (InvocationRecord, bool, error)

func (d *dagRunProgress) recoverDispatchedChild(ctx context.Context, node NodeSpec, dispatch nodeDispatch, state dagengine.State, attempt int, lookup childAcceptanceRecovery) error {
	if lookup == nil || node.ChildTask == nil || !dispatch.Dispatched || state != dagengine.Running {
		return unknownNodeOutcome(node.ID, state, attempt)
	}
	inv, found, err := lookup(ctx, d.rec, effectiveDAGNode(d.rec, node, d.results), attempt, dispatch.Operation)
	if err != nil {
		return err
	}
	if !found {
		return unknownNodeOutcome(node.ID, state, attempt)
	}
	nr, _ := resumeResultFromInvocation(inv)
	d.record([]NodeResult{nr})
	return nil
}

func (o *Orchestrator) recoverAcceptedChildTask(ctx context.Context, rec RunRecord, node NodeSpec, attempt int, key string) (InvocationRecord, bool, error) {
	reader, ok := o.cfg.ChildDispatcher.(childTaskAcceptanceReader)
	if !ok || key != childTaskIdempotencyKey(rec.WorkspaceID, rec.RunID, node.ID, attempt) {
		return InvocationRecord{}, false, nil
	}
	readCtx, cancel := context.WithTimeout(ctx, childWaitTimeout)
	defer cancel()
	childID, err := reader.LookupChildTaskAcceptance(readCtx, rec.WorkspaceID, key, childTaskSpec(node))
	if err != nil {
		return InvocationRecord{}, false, fmt.Errorf("%w: read child task acceptance: %w", errDAGDependencyUnavailable, err)
	}
	if childID == "" {
		return InvocationRecord{}, false, nil
	}
	inv, err := recordChildTaskInvocation(readCtx, o.cfg.Store, rec, node.ID, attempt, key, childID)
	if err != nil {
		return InvocationRecord{}, false, fmt.Errorf("%w: record recovered child task acceptance: %w", errDAGDependencyUnavailable, err)
	}
	return inv, true, nil
}

func childTaskSpec(node NodeSpec) ChildTaskSpec {
	spec := *node.ChildTask
	if strings.TrimSpace(spec.Prompt) == "" {
		spec.Prompt = node.Prompt
	}
	return spec
}

func recordChildTaskInvocation(ctx context.Context, store Store, rec RunRecord, nodeID string, attempt int, key, taskID string) (InvocationRecord, error) {
	expected := InvocationRecord{
		WorkspaceID: rec.WorkspaceID, ParentRunID: rec.RunID, NodeID: nodeID, Attempt: attempt,
		IdempotencyKey: key, ChildTaskID: taskID, State: InvocationPending,
	}
	stored, err := store.RecordInvocation(ctx, expected)
	if err == nil && !sameInvocation(expected, stored) {
		return InvocationRecord{}, ErrInvalidSpec
	}
	return stored, err
}

func ChildTaskTerminalResult(taskID, status, summary string) (InvocationState, []byte) {
	state := InvocationFailed
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "succeeded":
		state = InvocationCompleted
	case "canceled", "cancelled":
		state = InvocationCanceled
	}
	payload, _ := json.Marshal(map[string]string{"taskId": taskID, "status": status, "summary": summary})
	return state, payload
}

func childTaskIdempotencyKey(workspaceID, runID, nodeID string, attempt int) string {
	if attempt > 1 {
		return fmt.Sprintf("managed:%s:%s:%s:%d", workspaceID, runID, nodeID, attempt)
	}
	return fmt.Sprintf("managed:%s:%s:%s", workspaceID, runID, nodeID)
}

func invocationMatchesAttempt(inv InvocationRecord, attempt int) bool {
	if attempt <= 1 {
		return inv.Attempt <= 1
	}
	return inv.Attempt == attempt
}

func latestInvocationForNode(invs []InvocationRecord, nodeID string, attempt int) (InvocationRecord, bool) {
	for _, inv := range slices.Backward(invs) {
		if inv.NodeID == nodeID && invocationMatchesAttempt(inv, attempt) {
			return inv, true
		}
	}
	return InvocationRecord{}, false
}

func resumeResultFromInvocation(inv InvocationRecord) (NodeResult, error) {
	switch inv.State {
	case InvocationCompleted:
		return NodeResult{
			NodeID:     inv.NodeID,
			Attempt:    max(inv.Attempt, 1),
			State:      string(StateCompleted),
			OutputText: strings.TrimSpace(string(inv.ResultJSON)),
		}, nil
	case InvocationPending:
		return NodeResult{
			NodeID:               inv.NodeID,
			Attempt:              max(inv.Attempt, 1),
			State:                string(StateWaiting),
			WaitingForChildTasks: true,
			ExternalWait: &automation.ExternalWait{
				Kind:           automation.WaitWorkflowTask,
				WaitID:         inv.IdempotencyKey,
				IdempotencyKey: inv.IdempotencyKey,
				TaskID:         inv.ChildTaskID,
				RequestedAt:    inv.CreatedAt,
			},
		}, nil
	default:
		msg := fmt.Sprintf("child task %s finished in state %s", inv.ChildTaskID, inv.State)
		return NodeResult{NodeID: inv.NodeID, Attempt: max(inv.Attempt, 1), State: string(StateFailed), Error: msg}, errors.New(msg)
	}
}

func injectUpstreamOutputs(node *NodeSpec, results map[string]NodeResult) {
	if node == nil || len(node.DependsOn) == 0 {
		return
	}
	var sb strings.Builder
	for _, depID := range node.DependsOn {
		nr, ok := results[depID]
		if !ok || strings.TrimSpace(nr.OutputText) == "" {
			continue
		}
		sb.WriteString("\n- [")
		sb.WriteString(depID)
		sb.WriteString("]: ")
		sb.WriteString(strings.TrimSpace(nr.OutputText))
	}
	if sb.Len() > 0 {
		node.Prompt = strings.TrimSpace(node.Prompt + "\n\nUpstream outputs:" + sb.String())
	}
}

func (o *Orchestrator) cancelPendingChildTasks(ctx context.Context, workspaceID, runID, reason string) {
	if o.cfg.ChildDispatcher == nil {
		return
	}
	invs, err := o.cfg.Store.ListInvocations(ctx, workspaceID, runID)
	if err != nil {
		return
	}
	for _, inv := range invs {
		if inv.State == InvocationPending && strings.TrimSpace(inv.ChildTaskID) != "" {
			_ = o.cfg.ChildDispatcher.CancelChildTask(ctx, workspaceID, inv.ChildTaskID, reason)
		}
	}
}

type childTaskAcceptanceReader interface {
	LookupChildTaskAcceptance(context.Context, string, string, ChildTaskSpec) (string, error)
}

type childTaskTerminalReader interface {
	LookupChildTaskTerminal(context.Context, InvocationRecord) (InvocationState, []byte, error)
}

const (
	childWaitBatch   = 32
	childWaitTimeout = 3 * time.Second
)

func (o *Orchestrator) childReceiptLoop(ctx context.Context, store childWaitStore) {
	ticker := time.NewTicker(max(o.cfg.PollInterval, 2*time.Second))
	defer ticker.Stop()
	cursor := childWaitCursor{}
	for {
		cursor = o.sweepChildWaits(ctx, store, cursor)
		select {
		case <-ctx.Done():
			return
		case <-o.stopCh:
			return
		case <-ticker.C:
		}
	}
}

func (o *Orchestrator) sweepChildWaits(ctx context.Context, store childWaitStore, cursor childWaitCursor) childWaitCursor {
	batch, cancel := context.WithTimeout(ctx, childWaitTimeout)
	defer cancel()
	refs, err := store.listChildWaits(batch, cursor, childWaitBatch)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("list managed child waits", "err", err)
		}
		return cursor
	}
	for _, ref := range refs {
		if batch.Err() != nil {
			return cursor
		}
		o.reconcileParkedChildTasks(batch, ref.workspaceID, ref.runID)
		cursor = ref
	}
	if len(refs) < childWaitBatch {
		return childWaitCursor{}
	}
	return cursor
}

func (o *Orchestrator) reconcileParkedChildTasks(ctx context.Context, workspaceID, runID string) {
	store, ok := o.cfg.Store.(childWaitStore)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, childWaitTimeout)
	defer cancel()
	parent, err := o.cfg.Store.GetRun(ctx, workspaceID, runID)
	if err != nil || parent.State != StateWaiting {
		return
	}
	invocations, err := o.cfg.Store.ListInvocations(ctx, workspaceID, runID)
	if err != nil {
		return
	}
	for _, inv := range invocations {
		if !childInvocationWaitMatches(parent, inv) {
			continue
		}
		woke, err := o.reconcileChildReceipt(ctx, store, parent, inv)
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("reconcile managed child receipt", "runId", parent.RunID, "childTaskId", inv.ChildTaskID, "err", err)
		}
		if woke {
			o.notifyWorker()
			return
		}
	}
}

func (o *Orchestrator) reconcileChildReceipt(ctx context.Context, store childWaitStore, parent RunRecord, inv InvocationRecord) (bool, error) {
	state, payload := inv.State, inv.ResultJSON
	if state == InvocationPending {
		reader, ok := o.cfg.ChildDispatcher.(childTaskTerminalReader)
		if !ok {
			return false, nil
		}
		var err error
		state, payload, err = reader.LookupChildTaskTerminal(ctx, inv)
		if err != nil || !terminalInvocationState(state) {
			return false, err
		}
	}
	return store.settleChildWait(ctx, parent, inv, state, payload)
}
