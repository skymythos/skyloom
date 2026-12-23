package dagrun

import (
	"context"
	"sync"
	"time"
)

// activeBudget 只计执行时间，结构化提问等待期间暂停；父任务取消始终向下传播。
// 零时长不启动计时器，表示用户未设置执行时限，仍保留父任务取消能力。
// 支持一个节点并行发起多个问题，最后一个等待结束才恢复剩余预算。
type activeBudget struct {
	mu        sync.Mutex
	timer     *time.Timer
	remaining time.Duration
	resumedAt time.Time
	waits     int
	cancel    context.CancelCauseFunc
	expired   bool
	epoch     uint64
}

func newActiveBudget(parent context.Context, duration time.Duration) (context.Context, *activeBudget) {
	ctx, cancel := context.WithCancelCause(parent)
	b := &activeBudget{remaining: duration, resumedAt: time.Now(), cancel: cancel}
	if duration > 0 {
		b.armLocked()
	}

	return activeBudgetContext{ctx}, b
}
func (b *activeBudget) pause() func() {
	b.mu.Lock()
	if b.waits == 0 && b.timer != nil && !b.expired {
		b.timer.Stop()
		b.epoch++
		b.remaining -= time.Since(b.resumedAt)
		if b.remaining <= 0 {
			b.expired = true
			b.cancel(context.DeadlineExceeded)
		}
	}
	b.waits++
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.waits--
			if b.waits == 0 && b.timer != nil && !b.expired {
				b.resumedAt = time.Now()
				b.armLocked()
			}
		})
	}
}
func (b *activeBudget) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expired = true
	if b.timer != nil {
		b.timer.Stop()
	}
	b.cancel(context.Canceled)
}

// Err 保持标准 timeout 语义，但 Deadline 不暴露会因人工等待改变的墙钟时间。
type activeBudgetContext struct{ context.Context }

func (c activeBudgetContext) Err() error {
	if c.Context.Err() != nil && context.Cause(c.Context) == context.DeadlineExceeded {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}
func (b *activeBudget) armLocked() {
	b.epoch++
	epoch := b.epoch
	b.timer = time.AfterFunc(max(b.remaining, 0), func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.epoch == epoch && b.waits == 0 && !b.expired {
			b.expired = true
			b.cancel(context.DeadlineExceeded)
		}
	})
}
