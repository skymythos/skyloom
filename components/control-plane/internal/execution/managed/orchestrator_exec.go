package managed

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

type (
	progressCtxKey     struct{}
	segmentStartCtxKey struct{}
)

var errRunParked = errors.New("managed run parked waiting for child task")

func segmentElapsedMs(ctx context.Context) int64 {
	if started, ok := ctx.Value(segmentStartCtxKey{}).(time.Time); ok && !started.IsZero() {
		return max(time.Since(started).Milliseconds(), 0)
	}
	return 0
}

func (o *Orchestrator) runWithSandbox(ctx context.Context, rec *RunRecord, spec RunSpec) (RunResult, RunState, error) {
	client, cfg, err := o.cfg.Pool.Client(rec.ClusterID)
	if err != nil {
		if requiresBoundSessionSandbox(*rec, spec) {
			return rec.Result, StateFailed, fmt.Errorf("%w: cannot access bound session sandbox %q: %w", errDAGOutcomeUnknown, rec.SandboxID, err)
		}
		return RunResult{}, StateFailed, err
	}
	sb, provision, err := o.bindRunSandbox(ctx, client, cfg, rec, spec)
	if err != nil {
		return rec.Result, StateFailed, err
	}
	target := o.sandboxEnvdTarget(ctx, cfg.ClusterID, sb)
	progress := newRunProgress(*rec)

	keepAlive, _ := client.StartKeepAlive(ctx, sb.SandboxID, defaultKeepAliveInterval, defaultKeepAliveTTL, nil)
	if keepAlive != nil {
		defer keepAlive.Stop()
	}
	return o.runInProvisionedSandbox(ctx, *rec, spec, client, target, progress, provision, sb)
}

func (o *Orchestrator) bindRunSandbox(ctx context.Context, client *e2bclient.Client, cfg e2bpool.ClusterConfig, rec *RunRecord, spec RunSpec) (e2bclient.Sandbox, sandboxProvision, error) {
	provCtx, finishProvision := o.startSandboxProvisionSpan(ctx, cfg.ClusterID, rec.SandboxIncarnation)
	sb, incarnation, provision, err := o.provisionOrConnectSandbox(provCtx, client, cfg, *rec, spec)
	finishProvision(sb.SandboxID, incarnation, provision == sandboxCreated, err)
	if err != nil {
		return e2bclient.Sandbox{}, sandboxBound, err
	}
	rec.SandboxID = sb.SandboxID
	rec.SandboxIncarnation = incarnation
	if provision != sandboxBound {
		rec.ShimPID = 0
		rec.ACPSessionID = ""
		rec.Result.NodeSessions = nil
	}
	return sb, provision, nil
}

func (o *Orchestrator) runInProvisionedSandbox(
	ctx context.Context,
	rec RunRecord,
	spec RunSpec,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	progress *runProgress,
	provision sandboxProvision,
	sb e2bclient.Sandbox,
) (RunResult, RunState, error) {
	if err := o.initializeSandbox(ctx, rec, spec, client, target, progress, provision); err != nil {
		return rec.Result, StateFailed, err
	}
	o.cfg.Pool.RememberSandbox(ctx, rec.ClusterID, sb)
	res, state, execErr := o.executeDAG(ctx, rec, spec, client, target, progress)
	if state == StateWaiting || retainSandboxForRecovery(ctx, execErr) {
		return res, state, execErr
	}
	if execErr == nil && rec.Domain == DomainSession {
		return o.parkSessionWarmAfterTurn(ctx, rec, spec, client, rec.SandboxID, res)
	}
	if spec.WorkspaceScope != nil {
		rec.Result = res
		o.flushWorkspaceToS3(context.WithoutCancel(ctx), client, target, &rec, spec)
		res = rec.Result
	}
	return res, state, execErr
}

func retainSandboxForRecovery(ctx context.Context, err error) bool {
	return retryableDAGFailure(err) || errors.Is(err, errDAGOutcomeUnknown) ||
		errors.Is(context.Cause(ctx), errDAGCheckpointWrite)
}

func isFreshInitialSandbox(rec RunRecord, spec RunSpec) bool {
	return strings.TrimSpace(spec.InitialSandboxID) != "" &&
		!requiresBoundSessionSandbox(rec, spec) &&
		rec.SandboxIncarnation <= 1 &&
		rec.CursorSeq == 0 &&
		len(rec.DAGCheckpoint) == 0 &&
		len(rec.Result.Nodes) == 0
}

func (o *Orchestrator) cleanupRunSandbox(ctx context.Context, clusterID, sandboxID, workspaceID, runID string, writerEpoch uint64, retain bool) {
	if sandboxID == "" {
		return
	}
	latest, err := o.cfg.Store.GetRun(ctx, workspaceID, runID)
	if err != nil || latest.WriterEpoch != writerEpoch || !latest.State.Terminal() || latest.Result.ReconciliationRequired || latest.SandboxID != sandboxID {
		return
	}
	if retain {
		if client, _, cErr := o.cfg.Pool.Client(clusterID); cErr == nil {
			_ = client.SetTimeout(ctx, sandboxID, 30*time.Minute)
		}
		return
	}
	if db, ok := o.cfg.Store.(*PostgresStore); ok {
		if detached, err := db.detachTerminalSandbox(ctx, latest); err != nil || !detached {
			return
		}
	}
	o.deleteSandboxBestEffort(ctx, clusterID, sandboxID)
}

func (o *Orchestrator) executeDAG(ctx context.Context, rec RunRecord, spec RunSpec, client *e2bclient.Client, target e2bclient.EnvdTarget, progress *runProgress) (RunResult, RunState, error) {
	dag := newDAGRunProgress(rec)
	if err := dag.recover(ctx, o.cfg.Store, spec.Nodes, o.recoverAcceptedChildTask); err != nil {
		return dag.result(progress), StateFailed, err
	}
	if err := dag.verifyOutputs(ctx, o.cfg.Blobs); err != nil {
		return dag.result(progress), StateFailed, err
	}
	nodes, nodeByID := buildDAGInputs(spec)
	err := o.runDAGPasses(ctx, spec, client, target, nodes, nodeByID, dag, progress)
	progress.applyTo(&dag.rec)
	res := dag.result(progress)
	if errors.Is(err, errRunParked) {
		return res, StateWaiting, nil
	}
	if err != nil {
		return res, StateFailed, err
	}
	if !hasAnyFailedResult(res.Nodes) && dag.hasCommittedWait() {
		return o.parkAfterDAGPass(ctx, dag.rec, spec, client, target, dag.states, res.Nodes, res)
	}
	if err := dag.save(ctx, o.cfg.Store, progress); err != nil {
		return res, StateFailed, err
	}
	return finalizeDAGResult(dag.result(progress), nodes, dag.states)
}

func (o *Orchestrator) runDAGPasses(
	ctx context.Context,
	spec RunSpec,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	nodes []dagengine.Node,
	nodeByID map[string]NodeSpec,
	dag *dagRunProgress,
	progress *runProgress,
) error {
	dirLocks := newWorkDirLocks()
	dagCtx := context.WithValue(ctx, progressCtxKey{}, progress)
	for !hasAnyFailedResult(dag.results) && !dag.hasCommittedWait() {
		err := o.runOneDAGPass(dagCtx, ctx, spec, client, target, nodes, nodeByID, dag, progress, dirLocks)
		if !errors.Is(err, errGateRework) || retryableDAGFailure(err) {
			return err
		}
	}
	return nil
}

func hasAnyFailedResult(results map[string]NodeResult) bool {
	for _, nr := range results {
		if nr.State == string(StateFailed) {
			return true
		}
	}
	return false
}

func dagWaitKind(results map[string]NodeResult) WaitKind {
	kind := WaitKindNone
	for _, nr := range results {
		if nr.State != string(StateWaiting) {
			continue
		}
		if !nr.WaitingForChildTasks {
			return WaitKindNone
		}
		kind = WaitKindChildTask
	}
	return kind
}

func (o *Orchestrator) parkAfterDAGPass(
	ctx context.Context,
	rec RunRecord,
	spec RunSpec,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	states map[string]dagengine.State,
	results map[string]NodeResult,
	res RunResult,
) (RunResult, RunState, error) {
	noCancel := context.WithoutCancel(ctx)
	if latest, gErr := o.cfg.Store.GetRun(noCancel, rec.WorkspaceID, rec.RunID); gErr == nil && latest.State == StateWaiting {
		return res, StateWaiting, nil
	}
	parkedStates := parkedDAGStatesForResume(states, results)
	if pending := firstPendingApproval(results); pending != nil {
		return o.suspendForApprovalAndReleaseSandbox(noCancel, rec, spec, client, target, parkedStates, res, pending)
	}
	res, err := o.checkpointWaitingWorkspace(noCancel, client, target, rec, spec, res)
	if err != nil {
		return res, StateFailed, err
	}
	now := time.Now().UTC()
	ttl := waitTimeout(spec)
	waitKind := dagWaitKind(results)
	err = o.parkSandboxAndPersist(noCancel, rec.ClusterID, rec.SandboxID, func(sandboxRef string) error {
		nextRes := res
		if sandboxRef == "" {
			nextRes.NodeSessions = nil
		}
		params := SuspendParams{
			SandboxID:      sandboxRef,
			DAGState:       parkedStates,
			Result:         nextRes,
			ElapsedDeltaMs: segmentElapsedMs(ctx),
			SuspendedAt:    now,
			WaitExpiresAt:  now.Add(ttl),
			WaitKind:       waitKind,
		}
		return o.cfg.Store.SuspendWaitingRun(noCancel, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, params)
	})
	if err != nil {
		return res, StateFailed, err
	}
	if waitKind == WaitKindChildTask {
		o.reconcileParkedChildTasks(noCancel, rec.WorkspaceID, rec.RunID)
	}
	return res, StateWaiting, nil
}

func waitTimeout(spec RunSpec) time.Duration {
	if spec.WaitTimeoutSeconds > 0 {
		return time.Duration(spec.WaitTimeoutSeconds) * time.Second
	}
	return 7 * 24 * time.Hour
}

func parkedDAGStatesForResume(states map[string]dagengine.State, results map[string]NodeResult) map[string]dagengine.State {
	out := maps.Clone(states)
	if out == nil {
		out = make(map[string]dagengine.State)
	}
	for id, st := range out {
		if st == dagengine.Running || st == dagengine.Blocked {
			out[id] = dagengine.Pending
		}
	}
	for id, nr := range results {
		if nr.State == string(StateWaiting) {
			out[id] = dagengine.Pending
		}
	}
	return out
}

func finalizeDAGResult(res RunResult, nodes []dagengine.Node, states map[string]dagengine.State) (RunResult, RunState, error) {
	if len(res.NodeDispatches) != 0 {
		return res, StateFailed, errDAGOutcomeUnknown
	}
	for _, node := range nodes {
		if nr := res.Nodes[node.ID]; nr.State == string(StateFailed) {
			return res, StateFailed, errors.New(nr.Error)
		}
	}
	for _, node := range nodes {
		nr, exists := res.Nodes[node.ID]
		if states[node.ID] != dagengine.Succeeded || !validDAGNodeCheckpoint(node.ID, max(res.NodeAttempts[node.ID], 1), states[node.ID], nr, exists) {
			return res, StateFailed, fmt.Errorf("%w: unfinished required node %q", errDAGOutcomeUnknown, node.ID)
		}
	}
	return res, StateCompleted, nil
}

func allWaitingLegacy(done []NodeResult) bool {
	waiting := false
	for _, nr := range done {
		if nr.State != string(StateWaiting) {
			continue
		}
		if nr.ExternalWait != nil || nr.PendingApproval != nil {
			return false
		}
		waiting = true
	}
	return waiting
}

// CheckpointNodeState maps a persisted dagengine.State checkpoint to a RunState.
func CheckpointNodeState(state dagengine.State) RunState {
	switch state {
	case dagengine.Succeeded:
		return StateCompleted
	case dagengine.Failed:
		return StateFailed
	case dagengine.Canceled:
		return StateCanceled
	case dagengine.Running:
		return StateRunning
	default:
		return ""
	}
}

func buildDAGInputs(spec RunSpec) ([]dagengine.Node, map[string]NodeSpec) {
	nodes := make([]dagengine.Node, 0, len(spec.Nodes))
	nodeByID := make(map[string]NodeSpec, len(spec.Nodes))
	for _, n := range spec.Nodes {
		nodes = append(nodes, dagengine.Node{ID: n.ID, DependsOn: n.DependsOn})
		nodeByID[n.ID] = n
	}
	return nodes, nodeByID
}

func (o *Orchestrator) prepareDAGNode(
	rec RunRecord,
	spec RunSpec,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	nodeSpec NodeSpec,
	results map[string]NodeResult,
	dirLocks *workDirLocks,
	stopDispatch func() bool,
) func(context.Context) NodeResult {
	id := nodeSpec.ID
	attempt := max(rec.Result.NodeAttempts[id], 1)
	renderErr := renderAutomationStep(&nodeSpec, results)
	nodeSpec = effectiveDAGNode(rec, nodeSpec, results)
	return func(nodeCtx context.Context) NodeResult {
		prepared, dispatched := false, false
		nr := dirLocks.withLock(nodeCtx, nodeWorkspaceLockKey(spec, nodeSpec), func() NodeResult {
			if stopDispatch() || nodeCtx.Err() != nil {
				return NodeResult{State: nodeNotDispatched}
			}
			prepared = true
			if renderErr != nil {
				return NodeResult{State: string(StateFailed), Error: renderErr.Error()}
			}
			execCtx := nodeCtx
			if step := nodeSpec.Automation; step != nil {
				var cancel context.CancelFunc
				execCtx, cancel = context.WithTimeout(nodeCtx, step.Timeout)
				defer cancel()
				if err := authorizeStep(execCtx, o, spec, nodeSpec); err != nil {
					return NodeResult{State: string(StateFailed), Error: err.Error()}
				}
			}
			if nodeSpec.TaskRequirementDigest != "" && (!o.defaultNodeExecution || nodeSpec.ChildTask != nil) {
				return NodeResult{State: string(StateFailed), Error: "task requirement needs the managed ACP executor"}
			}
			if err := validateTaskRequirement(nodeSpec); err != nil {
				return NodeResult{State: string(StateFailed), Error: err.Error()}
			}
			dispatched = true
			nodeRes, execErr := o.runObservedNode(execCtx, rec.Domain, nodeSpec, func(spanCtx context.Context) (NodeResult, error) {
				if nodeSpec.ChildTask != nil {
					_, childRes, childErr := o.tryHandleChildTaskNode(spanCtx, rec, nodeSpec)
					return childRes, childErr
				}
				return o.cfg.NodeExecutor(spanCtx, rec, client, target, nodeSpec)
			})
			if execErr == nil && execCtx.Err() != nil && nodeSpec.Automation != nil {
				execErr = execCtx.Err()
			}
			return validateAutomationOutput(nodeSpec, normalizeNodeResult(nodeRes, execErr))
		})
		switch {
		case !prepared:
			nr.State = nodeNotDispatched
		case dispatched && nodeCtx.Err() != nil && nr.State == string(StateFailed):
			nr.State = nodeOutcomeUnconfirmed
		}
		nr.NodeID = id
		if nodeSpec.Automation != nil || nr.Attempt <= 0 {
			nr.Attempt = attempt
		}
		return nr
	}
}

func effectiveDAGNode(rec RunRecord, nodeSpec NodeSpec, results map[string]NodeResult) NodeSpec {
	id := nodeSpec.ID
	if nodeSpec.Automation == nil {
		injectUpstreamOutputs(&nodeSpec, results)
	}
	if fb := strings.TrimSpace(rec.Result.ReworkFeedback[id]); fb != "" {
		nodeSpec.Prompt = strings.TrimSpace(nodeSpec.Prompt + "\n\nStage gate requested rework:\n" + fb)
	}
	if dir := strings.TrimSpace(rec.Result.StageDirectives[id]); dir != "" {
		nodeSpec.Prompt = strings.TrimSpace(nodeSpec.Prompt + "\n\nResume directive:\n" + dir)
	}
	return nodeSpec
}

func normalizeNodeResult(nr NodeResult, execErr error) NodeResult {
	if execErr != nil {
		if nr.recoveryErr != nil {
			return nr
		}
		nr.State = string(StateFailed)
		nr.Error = execErr.Error()
		return nr
	}
	switch nr.State {
	case "":
		nr.State = string(StateCompleted)
	case string(StateCompleted), string(StateWaiting):
	case string(StateFailed):
		if nr.Error == "" {
			nr.Error = "node execution failed"
		}
	default:
		nr.Error = fmt.Sprintf("unexpected node execution state %q", nr.State)
		nr.State = string(StateFailed)
	}
	return nr
}

func recordPassResults(done []NodeResult, results map[string]NodeResult, states map[string]dagengine.State, directives map[string]string) {
	for _, nr := range done {
		results[nr.NodeID] = nr
		switch nr.State {
		case string(StateFailed):
			states[nr.NodeID] = dagengine.Failed
		case string(StateWaiting):
			states[nr.NodeID] = dagengine.Blocked
		default:
			states[nr.NodeID] = dagengine.Succeeded
			delete(directives, nr.NodeID)
		}
	}
}

func nonWaitingNodes(done []NodeResult) []NodeResult {
	out := make([]NodeResult, 0, len(done))
	for _, nr := range done {
		if nr.State != string(StateWaiting) {
			out = append(out, nr)
		}
	}
	return out
}

func (o *Orchestrator) defaultNodeExecutor(ctx context.Context, rec RunRecord, client *e2bclient.Client, target e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
	if err := validateTaskRequirement(node); err != nil {
		return NodeResult{}, err
	}
	injectCompletedChildInvocations(ctx, o.cfg.Store, rec, &node)
	return runACPNodeWithGate(ctx, o, rec, client, target, node, rec.Result.PendingInput)
}

func injectCompletedChildInvocations(ctx context.Context, store Store, rec RunRecord, node *NodeSpec) {
	if store == nil || node == nil {
		return
	}
	invs, err := store.ListInvocations(ctx, rec.WorkspaceID, rec.RunID)
	if err != nil || len(invs) == 0 {
		return
	}
	attempt := max(rec.Result.NodeAttempts[node.ID], 1)
	var sb strings.Builder
	for _, inv := range invs {
		appendCompletedChildInvocation(&sb, node.ID, attempt, inv)
	}
	if sb.Len() > 0 {
		node.Prompt = strings.TrimSpace(node.Prompt + "\n\nCompleted child tasks:" + sb.String())
	}
}

func appendCompletedChildInvocation(sb *strings.Builder, nodeID string, attempt int, inv InvocationRecord) {
	if inv.NodeID != nodeID || inv.State != InvocationCompleted || !invocationMatchesAttempt(inv, attempt) {
		return
	}
	sb.WriteString("\n- [")
	sb.WriteString(inv.ChildTaskID)
	sb.WriteString("]: ")
	out := strings.TrimSpace(string(inv.ResultJSON))
	if out == "" {
		out = `{"status":"completed"}`
	}
	sb.WriteString(out)
}

func (o *Orchestrator) initializeSandbox(ctx context.Context, rec RunRecord, spec RunSpec, client *e2bclient.Client, target e2bclient.EnvdTarget, progress *runProgress, provision sandboxProvision) (err error) {
	if provision == sandboxCreated {
		defer func() {
			if err != nil {
				err = errors.Join(err, o.retireUnboundSandbox(ctx, rec))
			}
		}()
	}
	unbound := provision != sandboxBound
	if err := o.checkoutInitialRepo(ctx, client, target, spec.Git, rec.Result.BundleObjectKey, unbound || isFreshInitialSandbox(rec, spec)); err != nil {
		return err
	}
	if !unbound {
		return nil
	}
	if err := o.restoreWorkspaceFromS3(ctx, client, target, rec, spec); err != nil {
		return err
	}
	if err := progress.saveCheckpoint(ctx, o.cfg.Store, rec, nil, nil); err != nil {
		return fmt.Errorf("%w: %w", errDAGCheckpointWrite, err)
	}
	return nil
}
