// Package flowschedule 把定时编排变成 Kubernetes CronJob。
//
// 本包不持有时钟。Kubernetes 持有时钟（每个定时编排一个 CronJob，由 cronjob.go 渲染、
// scheduler.go 应用），HMAC 入口把每次触发变成持久的编排事件。进程内没有定时器，
// 所以两个 Control Plane 副本不会重复触发。
package flowschedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalid  = errors.New("invalid flow schedule request")
	ErrNotFound = errors.New("flow schedule object not found")
)

// MinIngressSecretBytes is the floor for the root ingress secret. The derived
// per-schedule secret is a 64-character hex digest, so this only guards the root.
const MinIngressSecretBytes = 32

// ReconcilerConfig assembles the CronJob reconciler.
type ReconcilerConfig struct {
	Applier   Applier
	Namespace string
	// IngressBaseURL is the externally or cluster-internally reachable origin of
	// the Control Plane, without a trailing slash. Each schedule's webhook path is
	// appended to it.
	IngressBaseURL string
	RootSecret     string
	ProducerImage  string
	// FlowSchedules 列出定时编排。它是必需的。
	FlowSchedules FlowSchedules
	// CollectEvery bounds how often the reconciler compares the cluster against
	// the schedule list to delete objects whose schedule is gone. Zero uses a
	// five-minute default.
	CollectEvery time.Duration
}

// Reconciler turns flow schedules into CronJobs. It never fires a schedule
// itself: Kubernetes owns the clock, so a second Control Plane replica running
// this loop is harmless.
type Reconciler struct {
	applier       Applier
	namespace     string
	ingressBase   string
	rootSecret    string
	producerImage string
	collectEvery  time.Duration
	flows         FlowSchedules

	// failures dedupes the error log of a target that keeps failing to apply,
	// so a permanently broken schedule cannot drown the log at the tick rate.
	mu            sync.Mutex
	failures      map[string]string
	lastCollected time.Time
	// flowApplied 记录本进程已应用的定时编排状态。Collect 清空它，所以集群漂移最晚在下一次回收后修正。
	flowApplied map[string]flowState
}

func NewReconciler(config ReconcilerConfig) (*Reconciler, error) {
	base := strings.TrimRight(strings.TrimSpace(config.IngressBaseURL), "/")
	namespace := strings.TrimSpace(config.Namespace)
	if config.FlowSchedules == nil || config.Applier == nil || namespace == "" || base == "" {
		return nil, fmt.Errorf("%w: the flow schedule reconciler is not configured", ErrInvalid)
	}
	if len(config.RootSecret) < MinIngressSecretBytes {
		return nil, fmt.Errorf("%w: the flow schedule ingress root secret must be at least %d bytes", ErrInvalid, MinIngressSecretBytes)
	}
	if !strings.Contains(config.ProducerImage, "@sha256:") {
		return nil, fmt.Errorf("%w: the flow schedule producer image must be digest-pinned", ErrInvalid)
	}
	every := config.CollectEvery
	if every <= 0 {
		every = 5 * time.Minute
	}
	return &Reconciler{applier: config.Applier, namespace: namespace,
		ingressBase: base, rootSecret: config.RootSecret, producerImage: config.ProducerImage,
		collectEvery: every, flows: config.FlowSchedules, failures: map[string]string{}, flowApplied: map[string]flowState{}}, nil
}

// Run reconciles on a ticker until the context is cancelled.
func (r *Reconciler) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.tick(ctx)
		}
	}
}

// tick 调和全部定时编排，然后按间隔回收。
func (r *Reconciler) tick(ctx context.Context) {
	if err := r.ReconcileFlows(ctx); err != nil {
		slog.Warn("Fusion Agents flow schedules were not reconciled")
	}
	if err := r.Collect(ctx); err != nil {
		slog.Warn("Fusion Agents flow schedule garbage collection failed")
	}
}

// applyTarget 渲染并应用一个目标。
func (r *Reconciler) applyTarget(ctx context.Context, target RenderTarget, secret string) error {
	objects, err := Render(RenderRequest{Target: target, Namespace: r.namespace,
		IngressBaseURL: r.ingressBase, Secret: secret, ProducerImage: r.producerImage})
	if err == nil {
		err = r.applier.Apply(ctx, objects)
	}
	if err != nil {
		r.logFailure(target.ID, err)
		return err
	}
	r.clearFailure(target.ID)
	return nil
}

// Collect deletes the cluster objects of targets that no longer have a source:
// a flow schedule that was removed, paused out of the list or unpublished, and
// every object of a retired assistant routine.
func (r *Reconciler) Collect(ctx context.Context) error {
	r.mu.Lock()
	if time.Since(r.lastCollected) < r.collectEvery {
		r.mu.Unlock()
		return nil
	}
	r.lastCollected = time.Now()
	r.flowApplied = map[string]flowState{}
	r.mu.Unlock()
	ids, err := r.applier.ListTargetIDs(ctx, r.namespace)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	live, err := r.liveIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if live[id] {
			continue
		}
		if err = r.applier.DeleteTarget(ctx, id, r.namespace); err != nil {
			return err
		}
		slog.Info("Removed the CronJobs of a target without a flow schedule", "targetId", id)
	}
	return nil
}

// logFailure emits one line per distinct reason per target. ErrInvalid means the
// schedule itself cannot be rendered, which is an operator problem rather than a
// transient one, so it is logged at error level.
func (r *Reconciler) logFailure(targetID string, cause error) {
	reason := cause.Error()
	r.mu.Lock()
	previous, seen := r.failures[targetID]
	r.failures[targetID] = reason
	r.mu.Unlock()
	if seen && previous == reason {
		return
	}
	if errors.Is(cause, ErrInvalid) {
		slog.Error("Fusion Agents flow schedule cannot be rendered", "targetId", targetID, "reason", reason)
		return
	}
	slog.Warn("Fusion Agents flow schedule was not applied to the cluster", "targetId", targetID, "reason", reason)
}

func (r *Reconciler) clearFailure(targetID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, seen := r.failures[targetID]; seen {
		delete(r.failures, targetID)
		slog.Info("Fusion Agents flow schedule is applied again", "targetId", targetID)
	}
}
