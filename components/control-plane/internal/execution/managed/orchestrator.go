package managed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// NodeExecutorFunc runs one DAG node inside a leased sandbox environment.
type NodeExecutorFunc func(ctx context.Context, rec RunRecord, client *e2bclient.Client, target e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error)

// Config configures a bounded Orchestrator worker pool.
type Config struct {
	AuthorizeAutomationStep func(context.Context, RunSpec, NodeSpec) error
	Pool                    *e2bpool.Pool
	Templates               *e2bpool.TemplateSyncer
	Store                   Store
	Secrets                 SecretStore
	SecretVault             SandboxPlaceholderVault
	EgressProxyURL          string
	Blobs                   transcriptstore.BlobSink
	Live                    *LiveHub
	ModelProxy              *ModelProxy
	MCPBridge               *MCPBridge
	ChildDispatcher         ChildTaskDispatcher
	Observability           ObservabilityRecorder
	Tracer                  trace.Tracer
	Meter                   metric.Meter
	InstallationID          string
	WorkerID                string
	SelfPeerURL             string
	LivePeerToken           string
	PeerHTTPClient          *http.Client
	WorkerCount             int
	PollInterval            time.Duration
	LeaseDuration           time.Duration
	ShimBinary              string
	NodeExecutor            NodeExecutorFunc
	AttachPlatformCLI       func(context.Context, *RunSpec) error
	Sanitize                transcriptstore.SanitizerFunc
}

// Orchestrator executes managed runs in a bounded worker pool over E2B sandboxes and S3 segments.
type Orchestrator struct {
	cfg                  Config
	metrics              *managedMetrics
	defaultNodeExecution bool

	wakeup chan struct{}

	mu        sync.Mutex
	specs     map[string]RunSpec
	cancels   map[string]context.CancelFunc
	stopCh    chan struct{}
	stopOnce  sync.Once
	workersWG sync.WaitGroup
}

// NewOrchestrator validates cfg and initializes an Orchestrator.
func NewOrchestrator(cfg Config) (*Orchestrator, error) {
	if cfg.Pool == nil || cfg.Store == nil || cfg.Blobs == nil {
		return nil, fmt.Errorf("%w: pool, store, and blobs are required", ErrInvalidSpec)
	}
	applyOrchestratorDefaults(&cfg)
	metrics := newManagedMetrics(cfg.Meter)
	cfg.Blobs = wrapObservedBlobSink(cfg.Blobs, metrics)
	o := &Orchestrator{
		cfg:     cfg,
		metrics: metrics,
		wakeup:  make(chan struct{}, cfg.WorkerCount),
		specs:   make(map[string]RunSpec),
		cancels: make(map[string]context.CancelFunc),
		stopCh:  make(chan struct{}),
	}
	if o.cfg.NodeExecutor == nil {
		o.defaultNodeExecution = true
		o.cfg.NodeExecutor = o.defaultNodeExecutor
	}
	return o, nil
}

func (o *Orchestrator) SupportsTaskRequirements() bool {
	return o != nil && o.defaultNodeExecution
}

func applyOrchestratorDefaults(cfg *Config) {
	if cfg.WorkerID == "" {
		cfg.WorkerID = "control-plane-worker"
	}
	if cfg.InstallationID == "" {
		cfg.InstallationID = "fusion-control-plane"
	}
	if cfg.WorkerCount <= 0 {
		cfg.WorkerCount = 4
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.LeaseDuration <= 0 {
		cfg.LeaseDuration = 2 * time.Minute
	}
	if cfg.Live == nil {
		cfg.Live = NewLiveHub(defaultRingCapacity)
	}
}

// Start launches the bounded worker pool until Stop is called or ctx cancels.
func (o *Orchestrator) Start(ctx context.Context) {
	o.workersWG.Go(func() { o.maintenanceLoop(ctx) })
	if store, ok := o.cfg.Store.(childWaitStore); ok {
		o.workersWG.Go(func() { o.childReceiptLoop(ctx, store) })
	}
	for range o.cfg.WorkerCount {
		o.workersWG.Go(func() {
			o.workerLoop(ctx)
		})
	}
}

// Stop stops background polling and waits for active workers to exit.
func (o *Orchestrator) Stop() {
	o.stopOnce.Do(func() { close(o.stopCh) })
	o.workersWG.Wait()
}

// Live returns the associated in-memory LiveHub.
func (o *Orchestrator) Live() *LiveHub { return o.cfg.Live }

// Store returns the underlying durable Store.
func (o *Orchestrator) Store() Store { return o.cfg.Store }

// Blobs returns the transcript/bundle BlobSink.
func (o *Orchestrator) Blobs() transcriptstore.BlobSink { return o.cfg.Blobs }

// GetRun retrieves durable run state.
func (o *Orchestrator) GetRun(ctx context.Context, workspaceID, runID string) (RunRecord, error) {
	return o.cfg.Store.GetRun(ctx, workspaceID, runID)
}

// CancelRun transitions a run to StateCanceled, cancels active local or remote execution, and releases any sandbox.
func (o *Orchestrator) CancelRun(ctx context.Context, workspaceID, runID, reason string) (RunRecord, error) {
	rec, err := o.cfg.Store.CancelRun(ctx, workspaceID, runID, reason)
	if err != nil {
		return RunRecord{}, err
	}
	o.purgeRunSecrets(ctx, workspaceID, runID)
	o.CancelLocalExecution(workspaceID, runID)
	if rec.State == StateCanceled {
		o.notifyRemoteCancelIfNeeded(ctx, rec.LeaseOwner, workspaceID, runID)
	}
	if rec.State == StateCanceled && !rec.Spec.RetainSandboxOnExit {
		o.cleanupTerminalSandbox(ctx, rec)
	}
	o.cancelPendingChildTasks(ctx, workspaceID, runID, reason)
	if o.cfg.Observability != nil && rec.State == StateCanceled {
		_ = o.cfg.Observability.FinishRun(ctx, ObservabilityFinish{
			WorkspaceID: workspaceID, RunID: runID, Status: string(StateCanceled), EndedAt: time.Now().UTC(),
		})
	}
	return rec, nil
}

// CancelLocalExecution aborts an in-flight local execution goroutine for (workspaceID, runID)
// and publishes run.terminal to the local LiveHub.
func (o *Orchestrator) CancelLocalExecution(workspaceID, runID string) bool {
	k := runMapKey(workspaceID, runID)
	o.mu.Lock()
	cancel := o.cancels[k]
	delete(o.cancels, k)
	delete(o.specs, k)
	o.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	o.publishTerminal(workspaceID, runID)
	return cancel != nil
}

func (o *Orchestrator) notifyRemoteCancelIfNeeded(ctx context.Context, leaseOwner, workspaceID, runID string) {
	peerURL := ExtractWorkerPeerURL(leaseOwner)
	if peerURL == "" || strings.TrimSpace(o.cfg.LivePeerToken) == "" {
		return
	}
	if self := strings.TrimRight(strings.TrimSpace(o.cfg.SelfPeerURL), "/"); self != "" && peerURL == self {
		return
	}
	if err := NotifyPeerCancel(ctx, o.cfg.PeerHTTPClient, peerURL, o.cfg.LivePeerToken, workspaceID, runID); err != nil {
		slog.Warn("notify remote managed run cancel failed", "workspaceId", workspaceID, "runId", runID, "peer", peerURL, "err", err)
	}
}

// ParkForChildTask records an idempotent parent->child task invocation, checkpoints waiting state,
// and pauses or deletes the parent's idle sandbox so zero sandbox compute is held while waiting.
func (o *Orchestrator) ParkForChildTask(
	ctx context.Context,
	rec RunRecord,
	nodeID string,
	attempt int,
	idempotencyKey, childTaskID string,
	dagState map[string]dagengine.State,
) (InvocationRecord, error) {
	inv, err := recordChildTaskInvocation(ctx, o.cfg.Store, rec, nodeID, attempt, idempotencyKey, childTaskID)
	if err != nil {
		return InvocationRecord{}, err
	}
	err = o.parkSandboxAndPersist(ctx, rec.ClusterID, rec.SandboxID, func(sandboxRef string) error {
		return o.cfg.Store.ParkWaitingRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, sandboxRef, dagState, inv)
	})
	if err != nil {
		return InvocationRecord{}, err
	}
	o.reconcileParkedChildTasks(ctx, rec.WorkspaceID, rec.RunID)
	return inv, nil
}

// WakeChildTask completes the child task invocation and re-queues waiting parent runs.
func (o *Orchestrator) WakeChildTask(ctx context.Context, childTaskID string, state InvocationState, resultJSON []byte) (InvocationRecord, bool, error) {
	inv, woke, err := o.cfg.Store.CompleteInvocationByChildTask(ctx, childTaskID, state, resultJSON)
	if err != nil {
		return InvocationRecord{}, false, err
	}
	if woke {
		o.notifyWorker()
	}
	return inv, woke, nil
}

// ResumeWithInput delivers human reply/approval input to a StateWaiting run and re-queues it.
func (o *Orchestrator) ResumeWithInput(ctx context.Context, workspaceID, runID, message string) (RunRecord, bool, error) {
	rec, woke, err := o.cfg.Store.ResumeWaitingRun(ctx, workspaceID, runID, message)
	if err != nil {
		return RunRecord{}, false, err
	}
	if woke {
		o.notifyWorker()
	}
	return rec, woke, nil
}

// ProcessOne claims and executes a single runnable item (exposed for synchronous testing).
func (o *Orchestrator) ProcessOne(ctx context.Context) (bool, error) {
	rec, claimed, err := o.cfg.Store.ClaimNextRun(ctx, o.cfg.WorkerID, o.cfg.LeaseDuration, time.Now().UTC())
	if err != nil || !claimed {
		return claimed, err
	}
	return true, o.executeClaimed(ctx, rec)
}

func (o *Orchestrator) notifyWorker() {
	select {
	case o.wakeup <- struct{}{}:
	default:
	}
}

// ErrManagedRunTimeout indicates a run exceeded its active execution timeout budget.
var ErrManagedRunTimeout = errors.New("run_timeout")

// ExpireWaitingRuns marks due waiting runs as failed/wait_expired and cascades child task cancellation.
func (o *Orchestrator) ExpireWaitingRuns(ctx context.Context, now time.Time) (int, error) {
	expired, err := o.cfg.Store.ExpireWaitingRuns(ctx, now, 50)
	if err != nil {
		return 0, err
	}
	for _, rec := range expired {
		o.purgeRunSecrets(ctx, rec.WorkspaceID, rec.RunID)
		o.cancelPendingChildTasks(ctx, rec.WorkspaceID, rec.RunID, "wait_expired")
		o.publishTerminal(rec.WorkspaceID, rec.RunID)
	}
	return len(expired), nil
}

func (o *Orchestrator) workerLoop(ctx context.Context) {
	backoff := pollbackoff.NewIdle(o.cfg.PollInterval)
	for {
		exit, worked := o.drainQueuedRuns(ctx)
		if exit {
			return
		}
		if worked {
			backoff.Reset()
		}
		if _, stopped := backoff.WaitOrStop(ctx, o.wakeup, o.stopCh); stopped {
			return
		}
	}
}

func (o *Orchestrator) drainQueuedRuns(ctx context.Context) (bool, bool) {
	worked := false
	for {
		select {
		case <-ctx.Done():
			return true, worked
		case <-o.stopCh:
			return true, worked
		default:
		}
		claimed, _ := o.ProcessOne(ctx)
		if !claimed {
			return false, worked
		}
		worked = true
	}
}

func (o *Orchestrator) executeClaimed(ctx context.Context, rec RunRecord) error {
	runCtx, cancel := context.WithCancelCause(ctx)
	cancelClaim := func() { cancel(context.Canceled) }
	k := runMapKey(rec.WorkspaceID, rec.RunID)
	defer o.releaseClaimedCancel(cancelClaim, k)
	spec, err := o.resolveClaimedSpec(runCtx, &rec, k, cancelClaim)
	if err != nil {
		if errors.Is(err, ErrInvalidSpec) && o.cfg.Secrets != nil {
			rec.Result.ReconciliationRequired = true
			if settleErr := o.cfg.Store.FailRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, "managed run material requires reconciliation", rec.Result); settleErr != nil {
				return errors.Join(err, settleErr)
			}
			o.publishTerminal(rec.WorkspaceID, rec.RunID)
		}
		return err
	}

	stopLease := o.startLeaseRenewLoop(runCtx, cancel, rec)
	defer stopLease()

	obsCtx, finishObs := o.startRunObservability(runCtx, rec, spec)
	execCtx, cancelExec := activeBudgetContext(obsCtx, spec, rec.ActiveElapsedMs)
	defer cancelExec()
	if execCtx.Err() != nil && errors.Is(context.Cause(execCtx), ErrManagedRunTimeout) {
		finishObs(StateFailed, rec.Result, ErrManagedRunTimeout)
		if err := o.cfg.Store.FailRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, ErrManagedRunTimeout.Error(), rec.Result); err != nil {
			return errors.Join(ErrManagedRunTimeout, err)
		}
		o.purgeRunSecrets(ctx, rec.WorkspaceID, rec.RunID)
		o.publishTerminal(rec.WorkspaceID, rec.RunID)
		return ErrManagedRunTimeout
	}

	startedAt := time.Now()
	segCtx := context.WithValue(execCtx, segmentStartCtxKey{}, startedAt)
	res, state, err := o.runWithSandbox(segCtx, &rec, spec)
	if err != nil {
		return o.settleFailedClaimed(ctx, execCtx, rec, res, err, startedAt, finishObs)
	}
	if state == StateWaiting {
		finishObs(StateWaiting, res, nil)
		return nil
	}
	_ = o.cfg.Store.AddActiveElapsed(context.WithoutCancel(ctx), rec.WorkspaceID, rec.RunID, rec.WriterEpoch, max(time.Since(startedAt).Milliseconds(), 0))
	if err := o.cfg.Store.CompleteRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, res); err != nil {
		finishObs(StateFailed, res, err)
		return err
	}
	o.cleanupTerminalSandbox(ctx, rec)
	o.purgeRunSecrets(ctx, rec.WorkspaceID, rec.RunID)
	finishObs(StateCompleted, res, nil)
	o.publishTerminal(rec.WorkspaceID, rec.RunID)
	return nil
}

func activeBudgetContext(ctx context.Context, spec RunSpec, activeElapsedMs int64) (context.Context, context.CancelFunc) {
	if spec.TimeoutSeconds <= 0 {
		return ctx, func() {}
	}
	remaining := time.Duration(spec.TimeoutSeconds)*time.Second - time.Duration(activeElapsedMs)*time.Millisecond
	if remaining <= 0 {
		expiredCtx, cancel := context.WithCancelCause(ctx)
		cancel(ErrManagedRunTimeout)
		return expiredCtx, func() {}
	}
	timedCtx, cancel := context.WithTimeoutCause(ctx, remaining, ErrManagedRunTimeout)
	return timedCtx, cancel
}

func (o *Orchestrator) settleFailedClaimed(
	ctx, execCtx context.Context,
	rec RunRecord,
	res RunResult,
	err error,
	startedAt time.Time,
	finishObs func(RunState, RunResult, error),
) error {
	if cause := context.Cause(execCtx); errors.Is(cause, errDAGCheckpointWrite) {
		err = errors.Join(err, cause)
	}
	if retryableDAGFailure(err) || errors.Is(err, ErrLeaseLost) {
		finishObs(StateRunning, res, err)
		return err
	}
	latest, readErr := o.cfg.Store.GetRun(ctx, rec.WorkspaceID, rec.RunID)
	if readErr != nil {
		finishObs(StateRunning, res, err)
		return errors.Join(err, readErr)
	}
	if latest.WriterEpoch != rec.WriterEpoch {
		finishObs(StateRunning, res, err)
		return errors.Join(err, ErrLeaseLost)
	}
	if latest.State == StateWaiting {
		finishObs(StateWaiting, res, nil)
		return nil
	}
	if latest.Result.DAGRevision > res.DAGRevision {
		res = latest.Result
	}
	res.ReconciliationRequired = errors.Is(err, errDAGOutcomeUnknown)
	_ = o.cfg.Store.AddActiveElapsed(context.WithoutCancel(ctx), rec.WorkspaceID, rec.RunID, rec.WriterEpoch, max(time.Since(startedAt).Milliseconds(), 0))
	msg := err.Error()
	if errors.Is(context.Cause(execCtx), ErrManagedRunTimeout) {
		msg = ErrManagedRunTimeout.Error()
	}
	if settleErr := o.cfg.Store.FailRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, msg, res); settleErr != nil {
		finishObs(StateRunning, res, err)
		return errors.Join(err, settleErr)
	}
	if !res.ReconciliationRequired {
		o.cleanupTerminalSandbox(ctx, rec)
		o.purgeRunSecrets(ctx, rec.WorkspaceID, rec.RunID)
	}
	finishObs(StateFailed, res, err)
	o.publishTerminal(rec.WorkspaceID, rec.RunID)
	return err
}

func (o *Orchestrator) resolveClaimedSpec(ctx context.Context, rec *RunRecord, key string, cancel context.CancelFunc) (RunSpec, error) {
	o.mu.Lock()
	o.cancels[key] = cancel
	spec, hasTransient := o.specs[key]
	o.mu.Unlock()
	if hasTransient {
		spec.MaterialDigest = rec.Spec.MaterialDigest
		rec.Spec = spec
		return spec, spec.validateMaterial()
	}
	spec = rec.Spec
	if spec.RequiresSecrets && o.cfg.Secrets == nil {
		return RunSpec{}, fmt.Errorf("%w: missing required managed secret store", ErrInvalidSpec)
	}
	if o.cfg.Secrets != nil {
		if err := o.cfg.Secrets.HydrateRunSpec(ctx, &spec); err != nil {
			return RunSpec{}, fmt.Errorf("hydrate managed run secrets: %w", err)
		}
	}
	rec.Spec = spec
	return spec, spec.validateMaterial()
}

func (o *Orchestrator) releaseClaimedCancel(cancel context.CancelFunc, key string) {
	cancel()
	o.mu.Lock()
	delete(o.cancels, key)
	o.mu.Unlock()
}

func (o *Orchestrator) purgeRunSecrets(ctx context.Context, workspaceID, runID string) {
	k := runMapKey(workspaceID, runID)
	if db, ok := o.cfg.Store.(*MemoryStore); ok {
		db.mu.Lock()
		defer db.mu.Unlock()
		rec, found := db.runs[k]
		if found && (!rec.State.Terminal() || rec.Result.ReconciliationRequired) {
			return
		}
	}
	if db, ok := o.cfg.Store.(*PostgresStore); ok {
		if pg, ok := o.cfg.Secrets.(*PostgresSecretStore); ok && pg.query == db.query {
			pg.purgeTerminal(context.WithoutCancel(ctx), workspaceID, runID)
			return
		}
	}
	o.mu.Lock()
	delete(o.specs, k)
	o.mu.Unlock()
	if o.cfg.Secrets != nil {
		_ = o.cfg.Secrets.DeleteRunSecrets(context.WithoutCancel(ctx), workspaceID, runID)
	}
}

func (o *Orchestrator) publishTerminal(workspaceID, runID string) {
	o.cfg.Live.Publish(LiveEvent{
		WorkspaceID: workspaceID,
		RunID:       runID,
		Kind:        "run.terminal",
		Timestamp:   time.Now().UTC(),
	})
}

func (o *Orchestrator) startLeaseRenewLoop(ctx context.Context, cancel context.CancelCauseFunc, rec RunRecord) func() {
	leaseCtx, leaseCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	interval := max(o.cfg.LeaseDuration/3, 50*time.Millisecond)
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-ticker.C:
				if o.renewLeaseOnce(leaseCtx, cancel, rec) {
					return
				}
			}
		}
	}()
	return func() {
		leaseCancel()
		<-done
	}
}

func (o *Orchestrator) renewLeaseOnce(ctx context.Context, cancel context.CancelCauseFunc, rec RunRecord) bool {
	err := o.cfg.Store.RenewLease(ctx, rec.WorkspaceID, rec.RunID, o.cfg.WorkerID, rec.WriterEpoch, time.Now().UTC().Add(o.cfg.LeaseDuration))
	if err == nil {
		return false
	}
	if ctx.Err() == nil {
		o.metrics.recordLeaseLost(ctx, rec)
		cancel(fmt.Errorf("%w: renew execution lease: %w", errDAGCheckpointWrite, err))
	}
	return true
}

// parkSandboxAndPersist 按 T1 并发状态机安全暂停或回收闲置沙盒：
// 支持 Pause 时先暂停再以 writer_epoch CAS 落库；无 Pause 或 Pause 失败时先 CAS 落库，
// 仅在落库确认当前协程仍持有代次所有权后再删除旧沙盒，杜绝误删新接管沙盒。
