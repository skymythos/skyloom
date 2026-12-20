// Package dagengine provides a shared completion-driven DAG scheduler used across control-plane and runner runtimes.
package dagengine

import (
	"context"
	"errors"
	"fmt"
)

// State projects caller-owned node execution state during one scheduling pass.
type State uint8

const (
	Pending State = iota
	Running
	Succeeded
	Failed
	Blocked
	Canceled
)

// Node defines scheduling dependencies for a single DAG node.
type Node struct {
	ID        string
	DependsOn []string
}

// Policy controls concurrency and whether ready children wait for the active batch.
type Policy struct {
	Parallelism  int
	BatchBarrier bool
}

// Hooks are serialized callbacks invoked by the scheduler loop; only Prepare work functions run concurrently.
type Hooks[T any] struct {
	State    func(string) State
	Start    func([]string) error
	Prepare  func(string) (func(context.Context) T, error)
	Complete func([]T) error
	Abort    func([]T) error
	Skip     func(string, State)
}

type runner[T any] struct {
	nodes     []Node
	policy    Policy
	hooks     Hooks[T]
	completed chan T
	running   int
}

// Run executes the dependency graph with bounded concurrency and drains all running workers before returning.
func Run[T any](ctx context.Context, nodes []Node, policy Policy, hooks Hooks[T]) error {
	if policy.Parallelism < 1 {
		return errors.New("execution parallelism must be positive")
	}
	runCtx, cancel := context.WithCancel(ctx)
	r := &runner[T]{
		nodes:     nodes,
		policy:    policy,
		hooks:     hooks,
		completed: make(chan T, policy.Parallelism),
	}
	defer r.drain(cancel)

	for {
		done, err := r.step(runCtx)
		if err != nil {
			if r.hooks.Abort != nil {
				cancel()
				return errors.Join(err, r.collectRemaining())
			}
			return err
		}
		if done {
			return nil
		}
	}
}

func (r *runner[T]) drain(cancel context.CancelFunc) {
	cancel()
	for r.running > 0 {
		<-r.completed
		r.running--
	}
}

func (r *runner[T]) collectRemaining() error {
	results := make([]T, 0, r.running)
	for r.running > 0 {
		results = append(results, <-r.completed)
		r.running--
	}
	return r.hooks.Abort(results)
}

func (r *runner[T]) step(ctx context.Context) (bool, error) {
	if ctx.Err() != nil && r.hooks.Skip == nil {
		return true, ctx.Err()
	}
	ids, pending, changed, err := r.planRound(ctx)
	if err != nil {
		return true, err
	}
	syncDone, launched, err := r.launchRound(ctx, ids)
	if err != nil {
		return true, err
	}
	changed = changed || launched
	if syncDone && !r.policy.BatchBarrier {
		return false, nil
	}
	if r.running == 0 {
		return r.idleOutcome(ctx, pending, changed)
	}
	return false, r.collectRound()
}

func (r *runner[T]) planRound(ctx context.Context) ([]string, bool, bool, error) {
	ids := make([]string, 0)
	pending := false
	changed := false
	for _, node := range r.nodes {
		admit, isPending, isChanged, err := r.classifyNode(ctx, node, len(ids))
		if err != nil {
			return nil, false, false, err
		}
		pending = pending || isPending
		changed = changed || isChanged
		if admit {
			ids = append(ids, node.ID)
		}
	}
	return ids, pending, changed, nil
}

func (r *runner[T]) classifyNode(ctx context.Context, node Node, queued int) (bool, bool, bool, error) {
	state := r.hooks.State(node.ID)
	if state != Pending {
		return false, state == Running, false, nil
	}
	ready, blocked := r.dependencyStatus(node.DependsOn)
	skipped := skippedState(ctx, blocked)
	if skipped != Pending {
		if r.hooks.Skip == nil {
			return false, true, false, fmt.Errorf("node %q has a failed dependency", node.ID)
		}
		r.hooks.Skip(node.ID, skipped)
		return false, true, true, nil
	}
	admit := ready && r.running+queued < r.policy.Parallelism
	return admit, true, false, nil
}

func (r *runner[T]) dependencyStatus(deps []string) (bool, bool) {
	ready := true
	for _, parent := range deps {
		switch r.hooks.State(parent) {
		case Succeeded:
		case Failed, Blocked, Canceled:
			return false, true
		default:
			ready = false
		}
	}
	return ready, false
}

func skippedState(ctx context.Context, blocked bool) State {
	if ctx.Err() != nil {
		return Canceled
	}
	if blocked {
		return Blocked
	}
	return Pending
}

func (r *runner[T]) launchRound(ctx context.Context, ids []string) (bool, bool, error) {
	if len(ids) > 0 && r.hooks.Start != nil {
		if err := r.hooks.Start(ids); err != nil {
			return false, false, err
		}
	}
	syncDone := false
	changed := false
	for _, id := range ids {
		if err := ctx.Err(); err != nil && r.hooks.Abort != nil {
			return false, changed, err
		}
		work, err := r.hooks.Prepare(id)
		if err != nil {
			return false, changed, err
		}
		changed = true
		if work == nil {
			syncDone = true
			continue
		}
		r.running++
		go func(fn func(context.Context) T) {
			r.completed <- fn(ctx)
		}(work)
	}
	return syncDone, changed, nil
}

func (r *runner[T]) idleOutcome(ctx context.Context, pending, changed bool) (bool, error) {
	if changed {
		return false, nil
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if pending {
		return true, errors.New("flow cannot make progress")
	}
	return true, nil
}

func (r *runner[T]) collectRound() error {
	count := 1
	if r.policy.BatchBarrier {
		count = r.running
	}
	results := make([]T, 0, count)
	for range count {
		results = append(results, <-r.completed)
		r.running--
	}
	return r.hooks.Complete(results)
}
