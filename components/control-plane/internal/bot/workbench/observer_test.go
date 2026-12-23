package workbench

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestObserverBoundsConcurrencyAndPacesBacklog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		blocked := make(chan struct{})
		done := make(chan struct{})
		var calls atomic.Int32
		go func() {
			defer close(done)
			RunObserver(ctx, func(attempt context.Context) (bool, error) {
				calls.Add(1)
				select {
				case <-blocked:
					return true, nil
				case <-attempt.Done():
					return false, attempt.Err()
				}
			}, true)
		}()
		synctest.Wait()
		if got := calls.Load(); got != 4 {
			t.Fatalf("started %d blocked projects, want 4", got)
		}
		close(blocked)
		time.Sleep(99 * time.Millisecond)
		synctest.Wait()
		if got := calls.Load(); got != 4 {
			t.Fatalf("issued %d calls inside the throughput interval, want 4", got)
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if got := calls.Load(); got != 8 {
			t.Fatalf("issued %d calls after the first interval with work pending, want 8", got)
		}
		cancel()
		<-done
	})
}

func TestObserverTimesOutOnlyTheSlowProjectAndWaitsForShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		timedOut := make(chan error, 1)
		done := make(chan struct{})
		var calls, active atomic.Int32
		go func() {
			defer close(done)
			RunObserver(ctx, func(attempt context.Context) (bool, error) {
				active.Add(1)
				defer active.Add(-1)
				switch calls.Add(1) {
				case 1:
					<-attempt.Done()
					timedOut <- attempt.Err()
					return true, attempt.Err()
				case 2, 3, 4, 5, 6:
					return true, nil
				default:
					<-attempt.Done()
					return false, attempt.Err()
				}
			}, true)
		}()
		time.Sleep(14*time.Second + 999*time.Millisecond)
		synctest.Wait()
		if got := calls.Load(); got < 6 {
			t.Fatalf("slow project blocked other projects, calls=%d", got)
		}
		select {
		case err := <-timedOut:
			t.Fatalf("slow project ended before 15 seconds: %v", err)
		default:
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		select {
		case err := <-timedOut:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("slow project ending error=%v", err)
			}
		default:
			t.Fatal("slow project kept its slot past its deadline")
		}
		cancel()
		<-done
		if got := active.Load(); got != 0 {
			t.Fatalf("observer returned with %d active projects", got)
		}
	})
}

func TestObserverBacksOffWhenIdleOrFailingAndKeepsLegacyCadence(t *testing.T) {
	for _, tc := range []struct {
		name       string
		concurrent bool
		worked     bool
		err        error
		calls      int32
		interval   time.Duration
	}{
		{name: "idle", concurrent: true, calls: 4, interval: 350 * time.Millisecond},
		{name: "failed", concurrent: true, worked: true, err: errors.New("source unavailable"), calls: 4, interval: 350 * time.Millisecond},
		{name: "legacy", worked: true, calls: 1, interval: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan struct{})
				var calls atomic.Int32
				go func() {
					defer close(done)
					RunObserver(ctx, func(context.Context) (bool, error) {
						calls.Add(1)
						return tc.worked, tc.err
					}, tc.concurrent)
				}()
				time.Sleep(tc.interval - time.Millisecond)
				synctest.Wait()
				if got := calls.Load(); got != tc.calls {
					t.Fatalf("started %d calls before first wait completed, want %d", got, tc.calls)
				}
				time.Sleep(tc.interval)
				synctest.Wait()
				if got := calls.Load(); got != 2*tc.calls {
					t.Fatalf("started %d calls by the second wait, want %d", got, 2*tc.calls)
				}
				if tc.concurrent {
					time.Sleep(tc.interval)
					synctest.Wait()
					if got := calls.Load(); got != 2*tc.calls {
						t.Fatalf("idle backoff did not increase, calls=%d", got)
					}
				}
				cancel()
				<-done
			})
		})
	}
}
