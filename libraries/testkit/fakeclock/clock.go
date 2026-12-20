// Package fakeclock provides an injectable Clock abstraction with a deterministic
// fake implementation for fast, sleep-free concurrency and backoff tests.
package fakeclock

import (
	"container/heap"
	"sync"
	"time"
)

// Timer models a cancellable single-shot timer.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(d time.Duration) bool
}

// Ticker models a cancellable periodic ticker.
type Ticker interface {
	C() <-chan time.Time
	Stop()
	Reset(d time.Duration)
}

// Clock abstracts time reading, timers, and tickers so tests avoid wall-clock sleeps.
type Clock interface {
	Now() time.Time
	Since(t time.Time) time.Duration
	After(d time.Duration) <-chan time.Time
	NewTimer(d time.Duration) Timer
	NewTicker(d time.Duration) Ticker
}

type realClock struct{}

// Real returns the standard wall-clock implementation.
func Real() Clock { return realClock{} }

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) Since(t time.Time) time.Duration        { return time.Since(t) }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
func (realClock) NewTimer(d time.Duration) Timer         { return realTimer{time.NewTimer(d)} }
func (realClock) NewTicker(d time.Duration) Ticker       { return realTicker{time.NewTicker(d)} }

type realTimer struct{ t *time.Timer }

func (rt realTimer) C() <-chan time.Time        { return rt.t.C }
func (rt realTimer) Stop() bool                 { return rt.t.Stop() }
func (rt realTimer) Reset(d time.Duration) bool { return rt.t.Reset(d) }

type realTicker struct{ t *time.Ticker }

func (rk realTicker) C() <-chan time.Time   { return rk.t.C }
func (rk realTicker) Stop()                 { rk.t.Stop() }
func (rk realTicker) Reset(d time.Duration) { rk.t.Reset(d) }

type fakeWaiter struct {
	deadline time.Time
	period   time.Duration
	ch       chan time.Time
	index    int
	active   bool
}

type waiterHeap []*fakeWaiter

func (h waiterHeap) Len() int           { return len(h) }
func (h waiterHeap) Less(i, j int) bool { return h[i].deadline.Before(h[j].deadline) }
func (h waiterHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}
func (h *waiterHeap) Push(x any) {
	w := x.(*fakeWaiter)
	w.index = len(*h)
	*h = append(*h, w)
}
func (h *waiterHeap) Pop() any {
	old := *h
	n := len(old)
	w := old[n-1]
	w.index = -1
	old[n-1] = nil
	*h = old[:n-1]
	return w
}

// Fake is a thread-safe controllable Clock driven monotonically via Advance.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	waiters waiterHeap
	notify  []chan struct{}
}

// New creates a Fake clock starting at start (or Unix epoch if zero).
func New(start time.Time) *Fake {
	if start.IsZero() {
		start = time.Unix(1_700_000_000, 0).UTC()
	}
	return &Fake{now: start}
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *Fake) Since(t time.Time) time.Duration {
	return f.Now().Sub(t)
}

func (f *Fake) After(d time.Duration) <-chan time.Time {
	return f.NewTimer(d).C()
}

func (f *Fake) NewTimer(d time.Duration) Timer {
	return f.addWaiter(d, 0)
}

func (f *Fake) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("fakeclock: non-positive interval for NewTicker")
	}
	return &fakeTicker{f.addWaiter(d, d)}
}

// Waiters returns the count of active pending timers and tickers.
func (f *Fake) Waiters() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.waiters)
}

// BlockUntil waits until at least n active timers or tickers are registered or timeout elapses.
func (f *Fake) BlockUntil(n int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		f.mu.Lock()
		if len(f.waiters) >= n {
			f.mu.Unlock()
			return true
		}
		ch := make(chan struct{})
		f.notify = append(f.notify, ch)
		f.mu.Unlock()

		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		select {
		case <-ch:
		case <-time.After(rem):
			return f.Waiters() >= n
		}
	}
}

// Advance moves the clock forward by d (clamped to non-negative) and fires ready timers/tickers in deadline order.
func (f *Fake) Advance(d time.Duration) {
	if d < 0 {
		return
	}
	f.mu.Lock()
	target := f.now.Add(d)
	for len(f.waiters) > 0 && !f.waiters[0].deadline.After(target) {
		w := heap.Pop(&f.waiters).(*fakeWaiter)
		f.now = w.deadline
		select {
		case w.ch <- w.deadline:
		default:
		}
		if w.period > 0 && w.active {
			w.deadline = w.deadline.Add(w.period)
			heap.Push(&f.waiters, w)
		} else {
			w.active = false
		}
	}
	f.now = target
	f.mu.Unlock()
}

func (f *Fake) addWaiter(d, period time.Duration) *fakeTimer {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := &fakeWaiter{
		deadline: f.now.Add(d),
		period:   period,
		ch:       make(chan time.Time, 1),
		active:   true,
	}
	if d <= 0 && period == 0 {
		w.ch <- f.now
		w.active = false
		return &fakeTimer{clock: f, waiter: w}
	}
	heap.Push(&f.waiters, w)
	for _, ch := range f.notify {
		close(ch)
	}
	f.notify = nil
	return &fakeTimer{clock: f, waiter: w}
}

type fakeTimer struct {
	clock  *Fake
	waiter *fakeWaiter
}

func (ft *fakeTimer) C() <-chan time.Time { return ft.waiter.ch }

func (ft *fakeTimer) Stop() bool {
	ft.clock.mu.Lock()
	defer ft.clock.mu.Unlock()
	if !ft.waiter.active {
		return false
	}
	ft.waiter.active = false
	if ft.waiter.index >= 0 {
		heap.Remove(&ft.clock.waiters, ft.waiter.index)
	}
	return true
}

func (ft *fakeTimer) Reset(d time.Duration) bool {
	ft.clock.mu.Lock()
	defer ft.clock.mu.Unlock()
	wasActive := ft.waiter.active
	if wasActive && ft.waiter.index >= 0 {
		heap.Remove(&ft.clock.waiters, ft.waiter.index)
	}
	ft.waiter.deadline = ft.clock.now.Add(d)
	ft.waiter.active = true
	heap.Push(&ft.clock.waiters, ft.waiter)
	for _, ch := range ft.clock.notify {
		close(ch)
	}
	ft.clock.notify = nil
	return wasActive
}

type fakeTicker struct{ *fakeTimer }

func (ft *fakeTicker) Stop()                 { _ = ft.fakeTimer.Stop() }
func (ft *fakeTicker) Reset(d time.Duration) { _ = ft.fakeTimer.Reset(d) }
