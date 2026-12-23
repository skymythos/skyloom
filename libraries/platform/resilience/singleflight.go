// Package resilience 提供零三方依赖的防雪崩稳定性基座：上下文感知 Singleflight 合并、确定性熔断器与令牌桶限流器。
package resilience

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// ErrNilContext 在调用方传入 nil context 时返回。
var ErrNilContext = errors.New("resilience: nil context")

type flightCall[V any] struct {
	done     chan struct{}
	val      V
	err      error
	waiters  int
	canceled bool
	cancel   context.CancelFunc
}

// Singleflight 将同一 key 的并发请求合并为单次下游执行，并在所有调用方都取消时才联动取消底层执行。
type Singleflight[K comparable, V any] struct {
	mu    sync.Mutex
	wg    sync.WaitGroup
	calls map[K]*flightCall[V]
}

// Do 执行或加入 key 对应的在途请求；shared 表示是否命中了并发合并。
func (g *Singleflight[K, V]) Do(ctx context.Context, key K, fn func(context.Context) (V, error)) (V, bool, error) {
	if ctx == nil {
		var zero V
		return zero, false, ErrNilContext
	}
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[K]*flightCall[V])
	}
	if call, exists := g.calls[key]; exists {
		call.waiters++
		g.mu.Unlock()
		return g.await(ctx, key, call, true)
	}

	call := &flightCall[V]{
		done:    make(chan struct{}),
		waiters: 1,
	}
	g.calls[key] = call
	g.mu.Unlock()

	safego.Go(&g.wg, "resilience.singleflight", func() {
		g.runCall(ctx, key, call, fn)
	})
	return g.await(ctx, key, call, false)
}

func (g *Singleflight[K, V]) runCall(callerCtx context.Context, key K, call *flightCall[V], fn func(context.Context) (V, error)) {
	callCtx, cancel := context.WithCancel(context.WithoutCancel(callerCtx))
	defer cancel()

	defer func() {
		if r := recover(); r != nil {
			call.err = fmt.Errorf("resilience: singleflight panic: %v", r)
		}
		g.mu.Lock()
		if g.calls[key] == call {
			delete(g.calls, key)
		}
		g.mu.Unlock()
		close(call.done)
	}()

	g.mu.Lock()
	if call.canceled {
		g.mu.Unlock()
		call.err = context.Canceled
		return
	}
	call.cancel = cancel
	g.mu.Unlock()

	call.val, call.err = fn(callCtx)
}

func (g *Singleflight[K, V]) await(ctx context.Context, key K, call *flightCall[V], shared bool) (V, bool, error) {
	select {
	case <-call.done:
		return call.val, shared, call.err
	case <-ctx.Done():
		var zero V
		g.mu.Lock()
		call.waiters--
		if call.waiters <= 0 {
			if g.calls[key] == call {
				delete(g.calls, key)
			}
			call.canceled = true
			if call.cancel != nil {
				call.cancel()
			}
		}
		g.mu.Unlock()
		return zero, shared, ctx.Err()
	}
}
