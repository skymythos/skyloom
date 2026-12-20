package resilience

import (
	"context"
	"sync"
	"time"
)

// TokenBucket 提供线程安全、支持时钟注入的令牌桶限流器。
type TokenBucket struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

// NewTokenBucket 构造每秒补充 ratePerSec 个令牌、最大突发容量为 burst 的限流器。
func NewTokenBucket(ratePerSec float64, burst int, now func() time.Time) *TokenBucket {
	if ratePerSec <= 0 {
		ratePerSec = 1
	}
	if burst <= 0 {
		burst = 1
	}
	if now == nil {
		now = time.Now
	}
	return &TokenBucket{
		rate:   ratePerSec,
		burst:  float64(burst),
		tokens: float64(burst),
		last:   now(),
		now:    now,
	}
}

// Allow 尝试立即获取 1 个令牌。
func (b *TokenBucket) Allow() bool {
	return b.AllowN(1)
}

// AllowN 尝试立即获取 n 个令牌，成功返回 true。
func (b *TokenBucket) AllowN(n int) bool {
	if n <= 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refillLocked(b.now())
	need := float64(n)
	if b.tokens < need {
		return false
	}
	b.tokens -= need
	return true
}

// Wait 阻塞等待直到获取 1 个令牌或 ctx 被取消。
func (b *TokenBucket) Wait(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	for {
		delay, ok := b.reserveDelay()
		if ok {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (b *TokenBucket) reserveDelay() (time.Duration, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refillLocked(b.now())
	if b.tokens >= 1 {
		b.tokens -= 1
		return 0, true
	}
	deficit := 1 - b.tokens
	waitSec := deficit / b.rate
	delay := max(time.Duration(waitSec*float64(time.Second)), time.Millisecond)
	return delay, false
}

func (b *TokenBucket) refillLocked(now time.Time) {
	if !now.After(b.last) {
		return
	}
	elapsed := now.Sub(b.last).Seconds()
	b.last = now
	b.tokens = min(b.burst, b.tokens+elapsed*b.rate)
}
