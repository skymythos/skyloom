package workbench

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const (
	observerSlots        = 4
	observerInterval     = 100 * time.Millisecond
	observerIdleInterval = 350 * time.Millisecond
	observerTimeout      = 15 * time.Second
)

func RunObserver(ctx context.Context, observe func(context.Context) (bool, error), concurrent bool) {
	slots, interval, idleInterval := 1, time.Second, time.Second
	if concurrent {
		slots, interval, idleInterval = observerSlots, observerInterval, observerIdleInterval
	}
	var workers sync.WaitGroup
	for range slots {
		safego.GoContext(&workers, ctx, "project-workbench-observer", func(ctx context.Context) {
			runObserverSlot(ctx, observe, interval, idleInterval)
		})
	}
	workers.Wait()
}

func runObserverSlot(ctx context.Context, observe func(context.Context) (bool, error), interval, idleInterval time.Duration) {
	backoff := pollbackoff.NewIdle(idleInterval)
	var nextWarning time.Time
	for ctx.Err() == nil {
		started := time.Now()
		worked, err := observeOnce(ctx, observe)
		if err != nil && ctx.Err() == nil && started.After(nextWarning) {
			nextWarning = time.Now().Add(30 * time.Second)
			slog.Warn("项目工作台投影暂未同步，将从持久游标恢复", "error", err)
		}
		delay := time.Until(started.Add(interval))
		if worked && err == nil {
			backoff.Reset()
		} else {
			delay = backoff.NextIdle()
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func observeOnce(ctx context.Context, observe func(context.Context) (bool, error)) (bool, error) {
	attempt, cancel := context.WithTimeout(ctx, observerTimeout)
	defer cancel()
	return observe(attempt)
}
