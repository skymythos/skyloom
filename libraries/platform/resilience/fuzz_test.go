package resilience

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func FuzzTokenBucketAndCircuitBreaker(f *testing.F) {
	f.Add(10.0, 3, int64(250), 2, int64(1000), uint8(0b10110010))
	f.Add(-1.0, 0, int64(0), 1, int64(0), uint8(0xff))
	f.Add(1e6, 20, int64(10000), 5, int64(500), uint8(0x00))

	f.Fuzz(func(t *testing.T, rate float64, burst int, stepMs int64, threshold int, resetMs int64, mask uint8) {
		if rate != rate || rate > 1e6 { // guard NaN / Inf
			rate = 100
		}
		if burst > 128 {
			burst = 128
		}
		effectiveBurst := burst
		if effectiveBurst <= 0 {
			effectiveBurst = 1
		}
		if stepMs < -5000 {
			stepMs = -5000
		}
		if stepMs > 60000 {
			stepMs = 60000
		}

		now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
		var clock atomic.Int64
		clock.Store(now.UnixNano())
		nowFn := func() time.Time { return time.Unix(0, clock.Load()).UTC() }

		tb := NewTokenBucket(rate, burst, nowFn)
		if !tb.AllowN(0) {
			t.Fatal("AllowN(0) must return true")
		}
		if tb.AllowN(effectiveBurst + 1) {
			t.Fatalf("AllowN(%d) exceeded burst %d", effectiveBurst+1, effectiveBurst)
		}
		_ = tb.Allow()
		clock.Add(int64(stepMs) * int64(time.Millisecond))
		_ = tb.Allow()

		if threshold < 0 {
			threshold = -threshold
		}
		if resetMs < 0 {
			resetMs = -resetMs
		}
		cb := NewCircuitBreaker(BreakerConfig{
			FailureThreshold:  threshold%16 + 1,
			ResetTimeout:      time.Duration(resetMs%60000) * time.Millisecond,
			HalfOpenMaxProbes: 1,
			Now:               nowFn,
		})
		sentinel := errors.New("upstream failed")
		for i := range 8 {
			clock.Add(int64((stepMs%5000)+1) * int64(time.Millisecond))
			fail := (mask>>i)&1 == 1
			err := cb.Do(context.Background(), func(context.Context) error {
				if fail {
					return sentinel
				}
				return nil
			})
			if err != nil && !errors.Is(err, sentinel) && !errors.Is(err, ErrCircuitOpen) {
				t.Fatalf("unexpected circuit breaker error: %v", err)
			}
			st, _ := cb.Snapshot()
			if st != StateClosed && st != StateOpen && st != StateHalfOpen {
				t.Fatalf("invalid circuit state: %v", st)
			}
		}
	})
}
