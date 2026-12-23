package resilience

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSingleflightCoalescesAndIsolatesCallerCancel(t *testing.T) {
	t.Parallel()

	var sf Singleflight[string, string]
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	var wg sync.WaitGroup
	wg.Add(1)
	var firstVal string
	var firstErr error
	go func() {
		defer wg.Done()
		firstVal, _, firstErr = sf.Do(t.Context(), "k1", func(ctx context.Context) (string, error) {
			calls.Add(1)
			close(started)
			<-release
			if err := ctx.Err(); err != nil {
				return "", err
			}
			return "ok", nil
		})
	}()

	<-started

	// 第二个调用方取消，不能取消正在为第一个调用方服务的底层 fn。
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	_, shared, cancelErr := sf.Do(cancelCtx, "k1", func(context.Context) (string, error) {
		t.Fatal("shared call should not invoke fn a second time")
		return "", nil
	})
	if !shared || !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("second caller got shared=%v err=%v", shared, cancelErr)
	}

	close(release)
	wg.Wait()
	if firstErr != nil || firstVal != "ok" || calls.Load() != 1 {
		t.Fatalf("first caller got val=%q err=%v calls=%d", firstVal, firstErr, calls.Load())
	}
}

func TestSingleflightCancelsFlightWhenAllWaitersLeave(t *testing.T) {
	t.Parallel()

	var sf Singleflight[string, int]
	flightCanceled := make(chan struct{})
	started := make(chan struct{})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, _, err := sf.Do(ctx, "k-cancel", func(inner context.Context) (int, error) {
			close(started)
			<-inner.Done()
			close(flightCanceled)
			return 0, inner.Err()
		})
		done <- err
	}()

	<-started
	cancel()

	select {
	case <-flightCanceled:
	case <-time.After(time.Second):
		t.Fatal("expected underlying context cancellation when all callers cancel")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestSingleflightRecoversPanic(t *testing.T) {
	t.Parallel()

	var sf Singleflight[string, int]
	_, _, err := sf.Do(t.Context(), "k-panic", func(context.Context) (int, error) {
		panic("kaboom")
	})
	if err == nil || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("expected recovered panic error, got %v", err)
	}
}

func TestCircuitBreakerStateTransitions(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	cb := NewCircuitBreaker(BreakerConfig{
		FailureThreshold:  2,
		ResetTimeout:      10 * time.Second,
		HalfOpenMaxProbes: 1,
		Now:               func() time.Time { return now },
	})

	sentinel := errors.New("upstream 503")
	if err := cb.Do(t.Context(), func(context.Context) error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected err: %v", err)
	}
	if st, fails := cb.Snapshot(); st != StateClosed || fails != 0 {
		t.Fatalf("canceled should not trip: st=%v fails=%d", st, fails)
	}

	_ = cb.Do(t.Context(), func(context.Context) error { return sentinel })
	_ = cb.Do(t.Context(), func(context.Context) error { return sentinel })
	if st, _ := cb.Snapshot(); st != StateOpen {
		t.Fatalf("expected StateOpen, got %v", st)
	}
	if err := cb.Do(t.Context(), func(context.Context) error { return nil }); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("expected ErrCircuitOpen, got %v", err)
	}

	now = now.Add(11 * time.Second)
	if st, _ := cb.Snapshot(); st != StateHalfOpen {
		t.Fatalf("expected StateHalfOpen after resetTimeout, got %v", st)
	}

	// 半开探针失败应立刻重开熔断器。
	_ = cb.Do(t.Context(), func(context.Context) error { return sentinel })
	if st, _ := cb.Snapshot(); st != StateOpen {
		t.Fatalf("expected reopen on failed probe, got %v", st)
	}

	now = now.Add(11 * time.Second)
	if err := cb.Do(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("half-open probe err = %v", err)
	}
	if st, fails := cb.Snapshot(); st != StateClosed || fails != 0 {
		t.Fatalf("expected closed & reset after success probe, got st=%v fails=%d", st, fails)
	}
}

func TestTokenBucketAllowAndWait(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	tb := NewTokenBucket(10, 2, func() time.Time { return now })
	if !tb.Allow() {
		t.Fatal("expected 1st burst token to pass")
	}
	if !tb.Allow() {
		t.Fatal("expected 2nd burst token to pass")
	}
	if tb.Allow() {
		t.Fatal("expected 3rd token to be rejected without time advance")
	}
	now = now.Add(150 * time.Millisecond)
	if !tb.Allow() || tb.Allow() {
		t.Fatal("expected 1 refilled token after 150ms at 10 req/s")
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := tb.Wait(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait on canceled ctx = %v", err)
	}
	var nilCtx context.Context
	if err := tb.Wait(nilCtx); !errors.Is(err, ErrNilContext) {
		t.Fatalf("Wait on nil ctx = %v, want ErrNilContext", err)
	}
	var sf Singleflight[string, int]
	if _, _, err := sf.Do(nilCtx, "k", func(context.Context) (int, error) { return 1, nil }); !errors.Is(err, ErrNilContext) {
		t.Fatalf("Singleflight.Do on nil ctx = %v, want ErrNilContext", err)
	}
	cb := NewCircuitBreaker(BreakerConfig{})
	if err := cb.Do(nilCtx, func(context.Context) error { return nil }); !errors.Is(err, ErrNilContext) {
		t.Fatalf("CircuitBreaker.Do on nil ctx = %v, want ErrNilContext", err)
	}
}

func BenchmarkCircuitBreakerDo(b *testing.B) {
	cb := NewCircuitBreaker(BreakerConfig{})
	b.ReportAllocs()
	for b.Loop() {
		if err := cb.Do(b.Context(), func(context.Context) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTokenBucketAllow(b *testing.B) {
	tb := NewTokenBucket(1e9, 1<<20, time.Now)
	b.ReportAllocs()
	for b.Loop() {
		_ = tb.Allow()
	}
}
