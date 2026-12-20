// Package pollbackoff 为控制面后台轮询器提供空闲指数退避与事件唤醒重置能力。
package pollbackoff

import (
	"context"
	"time"
)

const defaultMaxIdleInterval = 5 * time.Second

// Backoff 在无工作处理时按指数退避放大等待时长，并在收到唤醒或完成工作后重置到最小值。
type Backoff struct {
	min     time.Duration
	max     time.Duration
	current time.Duration
}

// New 创建退避窗口为 [min, max] 的空闲退避器；max 小于 min 时自动抬高到 min。
func New(min, max time.Duration) *Backoff {
	if min <= 0 {
		min = time.Second
	}
	if max < min {
		max = min
	}
	return &Backoff{min: min, max: max, current: min}
}

// NewIdle 创建用于轮询器的默认退避器：生产最小间隔默认平滑退避至 5s，极短测试间隔限制在 5*min 以内。
func NewIdle(min time.Duration) *Backoff {
	if min <= 0 {
		min = time.Second
	}
	if min < 100*time.Millisecond {
		return New(min, min*5)
	}
	max := defaultMaxIdleInterval
	if min > max {
		max = min
	}
	return New(min, max)
}

// Reset 将当前等待间隔立即恢复为最小值。
func (b *Backoff) Reset() {
	b.current = b.min
}

// Current 返回下一次空闲等待将使用的时长。
func (b *Backoff) Current() time.Duration {
	return b.current
}

// NextIdle 返回本次空闲等待时长，并将后续间隔翻倍直至达到 max。
func (b *Backoff) NextIdle() time.Duration {
	d := b.current
	next := d * 2
	if next > b.max || next <= 0 {
		next = b.max
	}
	b.current = next
	return d
}

// Wait 等待一次空闲间隔、唤醒通道或上下文取消；收到唤醒时会自动重置退避并返回 woken=true。
func (b *Backoff) Wait(ctx context.Context, wake <-chan struct{}) (woken bool, done bool) {
	return b.WaitOrStop(ctx, wake, nil)
}

// WaitOrStop 在 Wait 的基础上额外监听 stop 停止信号。
func (b *Backoff) WaitOrStop(ctx context.Context, wake, stop <-chan struct{}) (woken bool, done bool) {
	timer := time.NewTimer(b.NextIdle())
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, true
	case <-stop:
		return false, true
	case <-wake:
		b.Reset()
		return true, false
	case <-timer.C:
		return false, false
	}
}

// Notify 以非阻塞方式向带缓冲唤醒通道投递一次唤醒信号。
func Notify(wake chan<- struct{}) {
	if wake == nil {
		return
	}
	select {
	case wake <- struct{}{}:
	default:
	}
}
