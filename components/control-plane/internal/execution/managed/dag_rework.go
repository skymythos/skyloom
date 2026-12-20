package managed

import (
	"context"
	"sync/atomic"
	"time"

	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

var errGateRework = errors.New("stage gate requested rework")

type gateVerdictPayload struct {
	Decision     string `json:"decision"`
	Status       string `json:"status"`
	Verdict      string `json:"verdict"`
	Passed       *bool  `json:"passed"`
	ReworkTarget string `json:"rework_target"`
	TargetNodeID string `json:"target_node_id"`
	Target       string `json:"target"`
	Feedback     string `json:"feedback"`
	Reason       string `json:"reason"`
	Summary      string `json:"summary"`
}

type reworkState struct {
	attempts map[string]int
	counts   map[string]int
	total    int
	feedback map[string]string
}

func newReworkState(prior RunResult) *reworkState {
	attempts := maps.Clone(prior.NodeAttempts)
	if attempts == nil {
		attempts = make(map[string]int)
	}
	counts := maps.Clone(prior.ReworkCounts)
	if counts == nil {
		counts = make(map[string]int)
	}
	feedback := maps.Clone(prior.ReworkFeedback)
	if feedback == nil {
		feedback = make(map[string]string)
	}
	return &reworkState{
		attempts: attempts,
		counts:   counts,
		total:    prior.TotalReworks,
		feedback: feedback,
	}
}

func (r *reworkState) applyToRunResult(res *RunResult) {
	if res == nil {
		return
	}
	if len(r.attempts) > 0 {
		res.NodeAttempts = maps.Clone(r.attempts)
	}
	if len(r.counts) > 0 {
		res.ReworkCounts = maps.Clone(r.counts)
	}
	res.TotalReworks = r.total
	if len(r.feedback) > 0 {
		res.ReworkFeedback = maps.Clone(r.feedback)
	} else {
		res.ReworkFeedback = nil
	}
}

func (r *reworkState) evaluateCompletedGates(
	spec RunSpec,
	done []NodeResult,
	nodeByID map[string]NodeSpec,
	states map[string]dagengine.State,
	results map[string]NodeResult,
) (bool, error) {
	for _, nr := range done {
		delete(r.feedback, nr.NodeID)
	}
	reworkRequested := false
	for _, nr := range done {
		nodeSpec := nodeByID[nr.NodeID]
		if len(nodeSpec.GateOutputs) == 0 || states[nr.NodeID] != dagengine.Succeeded {
			continue
		}
		target, feedback, requested, err := inspectGateVerdict(nodeSpec, nr, nodeByID)
		if err != nil {
			failGateResult(nr, err, states, results)
			return false, err
		}
		if !requested {
			continue
		}
		if err := r.applyReworkTransition(spec, target, feedback, nodeByID, states, results); err != nil {
			failGateResult(nr, err, states, results)
			return false, err
		}
		reworkRequested = true
	}
	return reworkRequested, nil
}

func failGateResult(nr NodeResult, err error, states map[string]dagengine.State, results map[string]NodeResult) {
	nr.State = string(StateFailed)
	nr.Error = err.Error()
	states[nr.NodeID] = dagengine.Failed
	results[nr.NodeID] = nr
}

func inspectGateVerdict(
	gateNode NodeSpec,
	nr NodeResult,
	nodeByID map[string]NodeSpec,
) (target, feedback string, requested bool, err error) {
	for _, g := range gateNode.GateOutputs {
		raw := firstNonEmpty(nr.Outputs[g.Name], nr.Outputs[g.Path])
		if raw == "" {
			if g.Required {
				return "", "", false, fmt.Errorf("missing gate output %q for node %s", g.Name, gateNode.ID)
			}
			continue
		}
		verdict, ok := parseGateVerdict(raw)
		if !ok || !verdictRequestsRework(verdict) {
			continue
		}
		resolvedTarget, resolveErr := resolveReworkTarget(gateNode, verdict, nodeByID)
		if resolveErr != nil {
			return "", "", false, resolveErr
		}
		msg := firstNonEmpty(verdict.Feedback, verdict.Reason, verdict.Summary, raw)
		return resolvedTarget, msg, true, nil
	}
	return "", "", false, nil
}

func parseGateVerdict(raw string) (gateVerdictPayload, bool) {
	var p gateVerdictPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return gateVerdictPayload{}, false
	}
	return p, true
}

func verdictRequestsRework(p gateVerdictPayload) bool {
	if p.Passed != nil && !*p.Passed {
		return true
	}
	d := strings.ToLower(firstNonEmpty(p.Decision, p.Status, p.Verdict))
	switch d {
	case "rework", "changes_requested", "fail", "failed", "rejected":
		return true
	default:
		return false
	}
}

func resolveReworkTarget(gateNode NodeSpec, verdict gateVerdictPayload, nodeByID map[string]NodeSpec) (string, error) {
	explicit := firstNonEmpty(verdict.ReworkTarget, verdict.TargetNodeID, verdict.Target)
	if explicit != "" {
		if _, ok := nodeByID[explicit]; !ok {
			return "", fmt.Errorf("gate %s requested unknown rework target %q", gateNode.ID, explicit)
		}
		if !isAncestorNode(gateNode.ID, explicit, nodeByID) {
			return "", fmt.Errorf("gate %s rework target %q is not an upstream dependency", gateNode.ID, explicit)
		}
		return explicit, nil
	}
	if len(gateNode.DependsOn) == 1 {
		return gateNode.DependsOn[0], nil
	}
	return "", fmt.Errorf("gate %s requested rework without unambiguous upstream target", gateNode.ID)
}

func isAncestorNode(startID, wantID string, nodeByID map[string]NodeSpec) bool {
	visited := map[string]bool{}
	queue := append([]string(nil), nodeByID[startID].DependsOn...)
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr == wantID {
			return true
		}
		if visited[curr] {
			continue
		}
		visited[curr] = true
		queue = append(queue, nodeByID[curr].DependsOn...)
	}
	return false
}

func (r *reworkState) applyReworkTransition(
	spec RunSpec,
	target, feedback string,
	nodeByID map[string]NodeSpec,
	states map[string]dagengine.State,
	results map[string]NodeResult,
) error {
	nextTargetCount := r.counts[target] + 1
	nextTotal := r.total + 1
	if spec.Rework.MaxReworksPerTarget <= 0 || nextTargetCount > spec.Rework.MaxReworksPerTarget {
		return fmt.Errorf("rework budget exceeded for target %q (%d > %d)", target, nextTargetCount, spec.Rework.MaxReworksPerTarget)
	}
	if spec.Rework.MaxTotalReworks <= 0 || nextTotal > spec.Rework.MaxTotalReworks {
		return fmt.Errorf("total rework budget exceeded (%d > %d)", nextTotal, spec.Rework.MaxTotalReworks)
	}
	closure := downstreamClosure(target, nodeByID)
	for _, id := range closure {
		if states[id] == dagengine.Running {
			return fmt.Errorf("%w: gate rework would reset unfinished node %q", errDAGOutcomeUnknown, id)
		}
	}
	r.counts[target] = nextTargetCount
	r.total = nextTotal
	r.feedback[target] = feedback
	for _, resetID := range closure {
		states[resetID] = dagengine.Pending
		delete(results, resetID)
		r.attempts[resetID] = max(r.attempts[resetID], 1) + 1
	}
	return nil
}

func downstreamClosure(rootID string, nodeByID map[string]NodeSpec) []string {
	dependents := make(map[string][]string, len(nodeByID))
	for id, node := range nodeByID {
		for _, dep := range node.DependsOn {
			dependents[dep] = append(dependents[dep], id)
		}
	}
	seen := map[string]bool{rootID: true}
	order := []string{rootID}
	for i := 0; i < len(order); i++ {
		for _, next := range dependents[order[i]] {
			if !seen[next] {
				seen[next] = true
				order = append(order, next)
			}
		}
	}
	slices.Sort(order)
	return order
}

type dagPass struct {
	orchestrator      *Orchestrator
	ctx               context.Context
	spec              RunSpec
	nodeByID          map[string]NodeSpec
	dag               *dagRunProgress
	progress          *runProgress
	stopDispatch      atomic.Bool
	checkpointPending bool
	prepareFailed     string
}

func (o *Orchestrator) runOneDAGPass(
	dagCtx, runCtx context.Context,
	spec RunSpec,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	nodes []dagengine.Node,
	nodeByID map[string]NodeSpec,
	dag *dagRunProgress,
	progress *runProgress,
	dirLocks *workDirLocks,
) error {
	pass := &dagPass{orchestrator: o, ctx: runCtx, spec: spec, nodeByID: nodeByID, dag: dag, progress: progress}
	policy := dagengine.Policy{
		Parallelism: max(spec.Parallelism, 1),
		BatchBarrier: slices.ContainsFunc(spec.Nodes, func(node NodeSpec) bool {
			return len(node.GateOutputs) > 0
		}),
	}
	return dagengine.Run(dagCtx, nodes, policy, dagengine.Hooks[NodeResult]{
		State:    func(id string) dagengine.State { return dag.states[id] },
		Start:    pass.start,
		Complete: pass.complete,
		Abort:    pass.abort,
		Skip:     func(id string, state dagengine.State) { dag.states[id] = state },
		Prepare: func(id string) (func(context.Context) NodeResult, error) {
			if err := pass.dispatch(id); err != nil {
				return nil, err
			}
			rec := dag.rec
			dag.rework.applyToRunResult(&rec.Result)
			return o.prepareDAGNode(rec, spec, client, target, nodeByID[id], dag.results, dirLocks, pass.stopDispatch.Load), nil
		},
	})
}

func (p *dagPass) save(ctx context.Context) error {
	err := p.dag.save(ctx, p.orchestrator.cfg.Store, p.progress)
	p.checkpointPending = err != nil
	if err != nil {
		p.stopDispatch.Store(true)
	}
	return err
}

func (p *dagPass) start(ids []string) error {
	p.dag.reserve(ids, p.nodeByID)
	return p.save(p.ctx)
}

func (p *dagPass) dispatch(id string) error {
	dispatch := p.dag.active[id]
	dispatch.Dispatched = true
	p.dag.active[id] = dispatch
	if err := p.save(p.ctx); err != nil {
		p.prepareFailed = id
		return err
	}
	return nil
}

func (p *dagPass) complete(done []NodeResult) error {
	if err := p.ctx.Err(); err != nil {
		p.stopDispatch.Store(true)
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(p.ctx), 5*time.Second)
		defer cancel()
		return errors.Join(err, p.commitResults(saveCtx, done))
	}
	return p.commitResults(p.ctx, done)
}

func (p *dagPass) commitResults(ctx context.Context, done []NodeResult) error {
	if allWaitingLegacy(done) {
		if err := p.checkLegacyPark(ctx); err != nil {
			return err
		}
	}
	dag := p.dag
	done, recoveryErr := dag.collectReceipts(done)
	for _, nr := range done {
		p.progress.setNodeSession(nr.NodeID, nr.ACPSessionID)
	}
	dag.record(done)
	dag.retryInvalidOutputs(done, p.nodeByID)
	reworkRequested, err := dag.rework.evaluateCompletedGates(p.spec, nonWaitingNodes(done), p.nodeByID, dag.states, dag.results)
	if saveErr := p.save(ctx); saveErr != nil {
		return errors.Join(saveErr, recoveryErr)
	}
	if recoveryErr != nil {
		return errors.Join(recoveryErr, err)
	}
	if reworkRequested {
		return errGateRework
	}
	return err
}

func (p *dagPass) checkLegacyPark(ctx context.Context) error {
	rec := p.dag.rec
	latest, err := p.orchestrator.cfg.Store.GetRun(ctx, rec.WorkspaceID, rec.RunID)
	if err != nil {
		return fmt.Errorf("%w: read legacy wait: %w", errDAGCheckpointWrite, err)
	}
	if latest.WriterEpoch == rec.WriterEpoch && (latest.State == StateWaiting || latest.State == StateQueued) {
		return errRunParked
	}
	return nil
}

func (p *dagPass) abort(done []NodeResult) error {
	p.stopDispatch.Store(true)
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(p.ctx), 5*time.Second)
	defer cancel()
	if p.checkpointPending {
		if err := p.save(saveCtx); err != nil {
			return err
		}
	}
	if p.prepareFailed != "" {
		p.dag.markReserved(p.prepareFailed)
	}
	changed := p.dag.releaseReservations()
	if len(done) > 0 || p.prepareFailed != "" || changed {
		return p.commitResults(saveCtx, done)
	}
	return nil
}

func (d *dagRunProgress) retryInvalidOutputs(done []NodeResult, nodes map[string]NodeSpec) {
	for _, nr := range done {
		step := nodes[nr.NodeID].Automation
		if step == nil {
			continue
		}
		if previous, ok := d.rec.Result.RetryUsage[nr.NodeID]; ok {
			nr.Usage.InputTokens += previous.InputTokens
			nr.Usage.OutputTokens += previous.OutputTokens
			nr.Usage.CacheReadTokens += previous.CacheReadTokens
			nr.Usage.CacheWriteTokens += previous.CacheWriteTokens
			d.results[nr.NodeID] = nr
			delete(d.rec.Result.RetryUsage, nr.NodeID)
		}
		if !nr.retryOutput || nr.Attempt > step.Retries {
			continue
		}
		if d.rec.Result.RetryUsage == nil {
			d.rec.Result.RetryUsage = make(map[string]ModelUsage)
		}
		d.rec.Result.RetryUsage[nr.NodeID] = nr.Usage
		d.rework.attempts[nr.NodeID] = nr.Attempt + 1
		d.states[nr.NodeID] = dagengine.Pending
		delete(d.results, nr.NodeID)
	}
}
