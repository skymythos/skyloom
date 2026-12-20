package safego

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
)

// Group runs panic-safe background tasks with bounded concurrency, context-aware
// semaphore acquisition, and joined error reporting on Wait.
type Group struct {
	ctx  context.Context
	sem  chan struct{}
	wg   sync.WaitGroup
	mu   sync.Mutex
	errs []error
}

// NewGroup creates a Group bound to ctx. When maxConcurrency > 0, at most that
// many tasks execute concurrently; non-positive values leave concurrency unbounded.
func NewGroup(ctx context.Context, maxConcurrency int) *Group {
	if ctx == nil {
		panic("safego.NewGroup: nil context")
	}
	var sem chan struct{}
	if maxConcurrency > 0 {
		sem = make(chan struct{}, maxConcurrency)
	}
	return &Group{ctx: ctx, sem: sem}
}

// Go schedules fn with panic recovery and optional concurrency bounding.
// If the group's context cancels while waiting for a concurrency slot, fn is skipped
// and Wait receives the context cancellation error.
func (g *Group) Go(name string, fn func(context.Context) error) {
	g.wg.Go(func() {
		if err := g.ctx.Err(); err != nil {
			g.recordErr(err)
			return
		}
		if g.sem != nil {
			select {
			case g.sem <- struct{}{}:
				if err := g.ctx.Err(); err != nil {
					<-g.sem
					g.recordErr(err)
					return
				}
				defer func() { <-g.sem }()
			case <-g.ctx.Done():
				g.recordErr(g.ctx.Err())
				return
			}
		}
		if err := runNamed(g.ctx, name, fn); err != nil {
			g.recordErr(err)
		}
	})
}

// Wait blocks until all scheduled tasks complete and returns any joined errors.
func (g *Group) Wait() error {
	g.wg.Wait()
	g.mu.Lock()
	defer g.mu.Unlock()
	return errors.Join(g.errs...)
}

func (g *Group) recordErr(err error) {
	if err == nil {
		return
	}
	g.mu.Lock()
	g.errs = append(g.errs, err)
	g.mu.Unlock()
}

func runNamed(ctx context.Context, name string, fn func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("background task panicked", "task", name, "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("task %s panicked: %v", name, r)
		}
	}()
	return fn(ctx)
}

// GoContext runs fn inside wg.Go with ctx and uniform panic recovery.
func GoContext(wg *sync.WaitGroup, ctx context.Context, name string, fn func(context.Context)) {
	wg.Go(func() {
		Run(name, func() {
			fn(ctx)
		})
	})
}
