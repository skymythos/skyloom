package managed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

const cursorCheckpointInterval = 500 * time.Millisecond

// runProgress tracks mutable execution cursors thread-safely across concurrent DAG steps.
type runProgress struct {
	mu              sync.Mutex
	flushMu         sync.Mutex
	sandboxID       string
	incarnation     int
	acpSessionID    string
	shimPID         uint32
	cursorSeq       uint64
	flushedSeq      uint64
	nodeSessions    map[string]NodeSessionState
	flushedSessions map[string]NodeSessionState
	lastFlushed     time.Time
}

func newRunProgress(rec RunRecord) *runProgress {
	ns := maps.Clone(rec.Result.NodeSessions)
	if len(ns) == 0 && len(rec.Spec.Nodes) == 1 && (rec.ACPSessionID != "" || rec.ShimPID > 0) {
		ns = map[string]NodeSessionState{
			rec.Spec.Nodes[0].ID: {ACPSessionID: rec.ACPSessionID, ShimPID: rec.ShimPID},
		}
	}
	return &runProgress{
		sandboxID:       rec.SandboxID,
		incarnation:     rec.SandboxIncarnation,
		acpSessionID:    rec.ACPSessionID,
		shimPID:         rec.ShimPID,
		cursorSeq:       rec.CursorSeq,
		flushedSeq:      rec.CursorSeq,
		nodeSessions:    ns,
		flushedSessions: maps.Clone(ns),
	}
}

func (p *runProgress) nodeSession(nodeID string) NodeSessionState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nodeSessions[nodeID]
}

func (p *runProgress) setNodePID(nodeID string, pid uint32) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pid == 0 {
		return false
	}
	p.shimPID = pid
	if p.nodeSessions == nil {
		p.nodeSessions = make(map[string]NodeSessionState)
	}
	cur := p.nodeSessions[nodeID]
	cur.ShimPID = pid
	p.nodeSessions[nodeID] = cur
	return cur.ShimPID != p.flushedSessions[nodeID].ShimPID
}

func (p *runProgress) setNodeSession(nodeID, sessionID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if sessionID == "" {
		return false
	}
	p.acpSessionID = sessionID
	if p.nodeSessions == nil {
		p.nodeSessions = make(map[string]NodeSessionState)
	}
	cur := p.nodeSessions[nodeID]
	cur.ACPSessionID = sessionID
	p.nodeSessions[nodeID] = cur
	return cur.ACPSessionID != p.flushedSessions[nodeID].ACPSessionID
}

func (p *runProgress) clearNodePID(nodeID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shimPID = 0
	cur, ok := p.nodeSessions[nodeID]
	if !ok {
		return
	}
	cur.ShimPID = 0
	p.nodeSessions[nodeID] = cur
}

func (p *runProgress) nodeSessionsSnapshot() map[string]NodeSessionState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.nodeSessions)
}

func (p *runProgress) nextSeq() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cursorSeq++
	return p.cursorSeq
}

func (p *runProgress) currentCursor() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cursorSeq
}

func (p *runProgress) advanceCursor(seq uint64, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if seq > p.cursorSeq {
		p.cursorSeq = seq
	}
	if p.cursorSeq <= p.flushedSeq {
		return false
	}
	if p.lastFlushed.IsZero() || now.Sub(p.lastFlushed) >= cursorCheckpointInterval {
		p.lastFlushed = now
		return true
	}
	return false
}

func (p *runProgress) checkpoint(dagState map[string]dagengine.State) Checkpoint {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Checkpoint{
		SandboxID:          p.sandboxID,
		SandboxIncarnation: p.incarnation,
		ACPSessionID:       p.acpSessionID,
		ShimPID:            p.shimPID,
		CursorSeq:          p.cursorSeq,
		NodeSessions:       maps.Clone(p.nodeSessions),
		DAGState:           dagState,
	}
}

func (p *runProgress) markFlushed(cp Checkpoint) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if cp.CursorSeq > p.flushedSeq {
		p.flushedSeq = cp.CursorSeq
	}
	if cp.NodeSessions != nil {
		p.flushedSessions = maps.Clone(cp.NodeSessions)
	}
}

func (p *runProgress) applyTo(rec *RunRecord) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec.SandboxID = p.sandboxID
	rec.SandboxIncarnation = p.incarnation
	rec.ACPSessionID = p.acpSessionID
	rec.ShimPID = p.shimPID
	if p.nodeSessions != nil {
		rec.Result.NodeSessions = maps.Clone(p.nodeSessions)
	}
	if p.cursorSeq > rec.CursorSeq {
		rec.CursorSeq = p.cursorSeq
	}
}

func (p *runProgress) flush(ctx context.Context, store Store, rec RunRecord, dagState map[string]dagengine.State) {
	err := p.saveCheckpoint(ctx, store, rec, dagState, nil)
	if err != nil && !errors.Is(err, ErrLeaseLost) && !errors.Is(err, transcriptstore.ErrStaleEpoch) && !errors.Is(err, context.Canceled) {
		slog.Warn("managed run checkpoint save failed", "workspaceId", rec.WorkspaceID, "runId", rec.RunID, "err", err)
	}
}

func (p *runProgress) saveCheckpoint(ctx context.Context, store Store, rec RunRecord, states map[string]dagengine.State, result *dagResultCheckpoint) error {
	if store == nil {
		return nil
	}
	p.flushMu.Lock()
	defer p.flushMu.Unlock()
	cp := p.checkpoint(states)
	cp.dagResult = result
	if err := store.SaveCheckpoint(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, cp); err != nil {
		return err
	}
	p.markFlushed(cp)
	return nil
}

var errDAGCheckpointWrite = errors.New("managed DAG checkpoint write failed")
var errDAGOutcomeUnknown = errors.New("managed DAG node outcome unknown")
var errDAGDependencyUnavailable = errors.New("managed DAG dependency unavailable")

func retryableDAGFailure(err error) bool {
	return errors.Is(err, errDAGCheckpointWrite) || errors.Is(err, errDAGDependencyUnavailable)
}

type nodeDispatch struct {
	Attempt    int            `json:"attempt"`
	Operation  string         `json:"operation"`
	Inputs     map[string]int `json:"inputs,omitempty"`
	Dispatched bool           `json:"dispatched,omitempty"`
}

type dagResultCheckpoint struct {
	Revision        uint64                  `json:"dagRevision"`
	Nodes           map[string]NodeResult   `json:"nodes"`
	RetryUsage      map[string]ModelUsage   `json:"retryUsage,omitempty"`
	Attempts        map[string]int          `json:"nodeAttempts"`
	Dispatches      map[string]nodeDispatch `json:"nodeDispatches"`
	ReworkCounts    map[string]int          `json:"reworkCounts"`
	TotalReworks    int                     `json:"totalReworks"`
	ReworkFeedback  map[string]string       `json:"reworkFeedback"`
	StageDirectives map[string]string       `json:"stageDirectives"`
}

func (cp *dagResultCheckpoint) applyTo(res *RunResult) {
	res.DAGRevision = cp.Revision
	res.Nodes = cloneNodeResults(cp.Nodes)
	res.NodeAttempts = maps.Clone(cp.Attempts)
	res.RetryUsage = maps.Clone(cp.RetryUsage)
	res.NodeDispatches = cloneNodeDispatches(cp.Dispatches)
	res.ReworkCounts = maps.Clone(cp.ReworkCounts)
	res.TotalReworks = cp.TotalReworks
	res.ReworkFeedback = maps.Clone(cp.ReworkFeedback)
	res.StageDirectives = maps.Clone(cp.StageDirectives)
}

func cloneNodeDispatches(source map[string]nodeDispatch) map[string]nodeDispatch {
	out := maps.Clone(source)
	for id, dispatch := range out {
		dispatch.Inputs = maps.Clone(dispatch.Inputs)
		out[id] = dispatch
	}
	return out
}

func cloneNodeResults(source map[string]NodeResult) map[string]NodeResult {
	out := maps.Clone(source)
	for id, nr := range out {
		nr.Outputs = maps.Clone(nr.Outputs)
		nr.AutomationOutput = maps.Clone(nr.AutomationOutput)
		nr.Artifacts = slices.Clone(nr.Artifacts)
		nr.PendingApproval = cloneToolApprovalRequest(nr.PendingApproval)
		if nr.ExternalWait != nil {
			wait := *nr.ExternalWait
			nr.ExternalWait = &wait
		}
		out[id] = nr
	}
	return out
}

func (r RunRecord) hasActiveLease(now time.Time) bool {
	return r.State == StateRunning && r.LeaseUntil != nil && r.LeaseUntil.After(now)
}

type dagRunProgress struct {
	rec     RunRecord
	states  map[string]dagengine.State
	results map[string]NodeResult
	active  map[string]nodeDispatch
	rework  *reworkState
}

func newDAGRunProgress(rec RunRecord) *dagRunProgress {
	states := maps.Clone(rec.DAGCheckpoint)
	if states == nil {
		states = make(map[string]dagengine.State)
	}
	results := cloneNodeResults(rec.Result.Nodes)
	if results == nil || (rec.Domain == DomainSession && rec.Result.TurnCount > 0 && len(states) == 0) {
		results = make(map[string]NodeResult)
	}
	active := cloneNodeDispatches(rec.Result.NodeDispatches)
	if active == nil {
		active = make(map[string]nodeDispatch)
	}
	rec.Result.StageDirectives = maps.Clone(rec.Result.StageDirectives)
	rec.Result.RetryUsage = maps.Clone(rec.Result.RetryUsage)
	return &dagRunProgress{
		rec: rec, states: states, results: results, active: active, rework: newReworkState(rec.Result),
	}
}

func (d *dagRunProgress) save(ctx context.Context, store Store, progress *runProgress) error {
	cp := &dagResultCheckpoint{
		Revision: d.rec.Result.DAGRevision + 1, Nodes: d.results,
		RetryUsage: d.rec.Result.RetryUsage, Attempts: d.rework.attempts, Dispatches: d.active, ReworkCounts: d.rework.counts,
		TotalReworks: d.rework.total, ReworkFeedback: d.rework.feedback,
		StageDirectives: d.rec.Result.StageDirectives,
	}
	if err := progress.saveCheckpoint(ctx, store, d.rec, d.states, cp); err != nil {
		return fmt.Errorf("%w: %w", errDAGCheckpointWrite, err)
	}
	d.rec.Result.DAGRevision = cp.Revision
	return nil
}

func (d *dagRunProgress) result(progress *runProgress) RunResult {
	res := d.rec.Result
	res.Nodes = d.results
	res.NodeDispatches = d.active
	res.NodeSessions = progress.nodeSessionsSnapshot()
	d.rework.applyToRunResult(&res)
	return res
}

func (d *dagRunProgress) reserve(ids []string, nodes map[string]NodeSpec) {
	for _, id := range ids {
		attempt := max(d.rework.attempts[id], 1)
		d.rework.attempts[id] = attempt
		inputs := make(map[string]int, len(nodes[id].DependsOn))
		for _, depID := range nodes[id].DependsOn {
			inputs[depID] = max(d.results[depID].Attempt, 1)
		}
		operation := fmt.Sprintf("managed:%s:%s:%s:%d:%d", d.rec.WorkspaceID, d.rec.RunID, id, attempt, d.rec.Result.DAGRevision+1)
		if nodes[id].ChildTask != nil {
			operation = childTaskIdempotencyKey(d.rec.WorkspaceID, d.rec.RunID, id, attempt)
		}
		d.active[id] = nodeDispatch{Attempt: attempt, Operation: operation, Inputs: inputs}
		d.states[id] = dagengine.Running
		delete(d.results, id)
	}
}

func (d *dagRunProgress) recover(ctx context.Context, store Store, nodes []NodeSpec, lookup childAcceptanceRecovery) error {
	loadInvocations := sync.OnceValues(func() ([]InvocationRecord, error) {
		if store == nil {
			return nil, nil
		}
		return store.ListInvocations(ctx, d.rec.WorkspaceID, d.rec.RunID)
	})
	for _, node := range nodes {
		if err := d.recoverNode(ctx, node, loadInvocations, lookup); err != nil {
			return err
		}
	}
	return nil
}

func (d *dagRunProgress) recoverNode(ctx context.Context, node NodeSpec, loadInvocations func() ([]InvocationRecord, error), lookup childAcceptanceRecovery) error {
	id := node.ID
	dispatch, active := d.active[id]
	state := d.states[id]
	attempt := max(d.rework.attempts[id], 1)
	if active && !dispatch.matchesAttempt(attempt) {
		return fmt.Errorf("%w: invalid dispatch for node %q", errDAGOutcomeUnknown, id)
	}
	if d.recoverReservedNode(id, state, dispatch, active) {
		return nil
	}
	nr, exists := d.results[id]
	if !active && validDAGNodeCheckpoint(id, attempt, state, nr, exists) {
		return nil
	}
	if node.ChildTask == nil && !legacyInvocationCheckpoint(state, exists, active) {
		return unknownNodeOutcome(id, state, attempt)
	}
	found, err := d.recoverInvocation(node, dispatch.Operation, attempt, loadInvocations)
	if found || err != nil {
		return err
	}
	return d.recoverDispatchedChild(ctx, node, dispatch, state, attempt, lookup)
}

func (d *dagRunProgress) recoverReservedNode(id string, state dagengine.State, dispatch nodeDispatch, active bool) bool {
	if !active || dispatch.Dispatched || state != dagengine.Running {
		return false
	}
	delete(d.active, id)
	d.states[id] = dagengine.Pending
	return true
}

func unknownNodeOutcome(id string, state dagengine.State, attempt int) error {
	return fmt.Errorf("%w: node %q, checkpoint state %d, attempt %d", errDAGOutcomeUnknown, id, state, attempt)
}

func (d nodeDispatch) matchesAttempt(attempt int) bool {
	return d.Attempt == attempt && d.Operation != ""
}

func legacyInvocationCheckpoint(state dagengine.State, hasResult, active bool) bool {
	return !hasResult && (state == dagengine.Succeeded || (state == dagengine.Pending && active))
}

func (d *dagRunProgress) recoverInvocation(node NodeSpec, operation string, attempt int, loadInvocations func() ([]InvocationRecord, error)) (bool, error) {
	invocations, err := loadInvocations()
	if err != nil {
		return false, fmt.Errorf("%w: read invocation evidence: %w", errDAGDependencyUnavailable, err)
	}
	inv, ok := latestInvocationForNode(invocations, node.ID, attempt)
	if !ok || (node.ChildTask != nil && operation != "" && inv.IdempotencyKey != operation) {
		return false, nil
	}
	if d.states[node.ID] == dagengine.Pending && node.ChildTask == nil && inv.State == InvocationCompleted {
		delete(d.active, node.ID)
		return true, nil
	}
	nr, _ := resumeResultFromInvocation(inv)
	d.record([]NodeResult{nr})
	return true, nil
}

func validDAGNodeCheckpoint(id string, attempt int, state dagengine.State, result NodeResult, exists bool) bool {
	if !exists {
		return state == dagengine.Pending || state == dagengine.Blocked
	}
	if result.NodeID != id || max(result.Attempt, 1) < attempt {
		return false
	}
	return validDAGNodeState(state, result)
}

func validDAGNodeState(state dagengine.State, result NodeResult) bool {
	switch state {
	case dagengine.Succeeded:
		return result.State == string(StateCompleted) && result.Error == ""
	case dagengine.Failed:
		return result.State == string(StateFailed) && result.Error != ""
	case dagengine.Blocked, dagengine.Pending:
		return result.State == string(StateWaiting)
	default:
		return false
	}
}

func (d *dagRunProgress) record(done []NodeResult) {
	recordPassResults(done, d.results, d.states, d.rec.Result.StageDirectives)
	for _, nr := range done {
		delete(d.active, nr.NodeID)
	}
}

func (d *dagRunProgress) hasCommittedWait() bool {
	for id, nr := range d.results {
		if d.states[id] == dagengine.Blocked && nr.State == string(StateWaiting) {
			return true
		}
	}
	return false
}

const (
	nodeNotDispatched      = "not_dispatched"
	nodeOutcomeUnconfirmed = "outcome_unconfirmed"
)

func (d *dagRunProgress) markReserved(id string) {
	dispatch := d.active[id]
	dispatch.Dispatched = false
	d.active[id] = dispatch
}

func (d *dagRunProgress) collectReceipts(receipts []NodeResult) ([]NodeResult, error) {
	done := receipts[:0]
	var recoveryErr error
	for _, nr := range receipts {
		if nr.State == nodeNotDispatched {
			delete(d.active, nr.NodeID)
			d.states[nr.NodeID] = dagengine.Pending
			continue
		}
		if nr.State == nodeOutcomeUnconfirmed {
			recoveryErr = errors.Join(recoveryErr, nr.recoveryErr)
			continue
		}
		done = append(done, nr)
	}
	return done, recoveryErr
}

func (d *dagRunProgress) releaseReservations() bool {
	changed := false
	for id, dispatch := range d.active {
		if dispatch.Dispatched {
			continue
		}
		delete(d.active, id)
		d.states[id] = dagengine.Pending
		changed = true
	}
	return changed
}
