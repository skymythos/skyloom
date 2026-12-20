package resilience

import (
	"context"
	"errors"
	"sync"
	"time"
)

// State 表示熔断器当前状态。
type State int

const (
	// StateClosed 允许正常流量通过并统计连续失败次数。
	StateClosed State = iota
	// StateOpen 熔断器打开，直接快速失败直到冷却期结束。
	StateOpen
	// StateHalfOpen 冷却期结束后的有限探测状态，探测成功则关闭，失败则重新打开。
	StateHalfOpen
)

// String 返回可读的状态名称。
func (s State) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// ErrCircuitOpen 在熔断器处于 Open 状态或 HalfOpen 探针额度已满时返回。
var ErrCircuitOpen = errors.New("resilience: circuit breaker open")

// BreakerConfig 定义熔断器参数与可注入时钟。
type BreakerConfig struct {
	FailureThreshold  int
	ResetTimeout      time.Duration
	HalfOpenMaxProbes int
	Now               func() time.Time
	ShouldTrip        func(error) bool
}

// CircuitBreaker 提供并发安全且支持注入时钟的三态熔断器。
type CircuitBreaker struct {
	mu                sync.Mutex
	state             State
	failures          int
	openedAt          time.Time
	halfOpenInFlight  int
	halfOpenSuccesses int
	failureThreshold  int
	resetTimeout      time.Duration
	halfOpenMaxProbes int
	now               func() time.Time
	shouldTrip        func(error) bool
}

// NewCircuitBreaker 构造熔断器；未填参数使用安全默认值。
func NewCircuitBreaker(cfg BreakerConfig) *CircuitBreaker {
	threshold := cfg.FailureThreshold
	if threshold <= 0 {
		threshold = 5
	}
	resetTimeout := cfg.ResetTimeout
	if resetTimeout <= 0 {
		resetTimeout = 30 * time.Second
	}
	maxProbes := cfg.HalfOpenMaxProbes
	if maxProbes <= 0 {
		maxProbes = 1
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	shouldTrip := cfg.ShouldTrip
	if shouldTrip == nil {
		shouldTrip = func(err error) bool {
			return err != nil && !errors.Is(err, context.Canceled)
		}
	}
	return &CircuitBreaker{
		state:             StateClosed,
		failureThreshold:  threshold,
		resetTimeout:      resetTimeout,
		halfOpenMaxProbes: maxProbes,
		now:               now,
		shouldTrip:        shouldTrip,
	}
}

// Snapshot 返回当前状态与连续失败计数，便于监控与测试断言。
func (cb *CircuitBreaker) Snapshot() (State, int) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.state == StateOpen && !cb.now().Before(cb.openedAt.Add(cb.resetTimeout)) {
		return StateHalfOpen, cb.failures
	}
	return cb.state, cb.failures
}

// Do 在熔断器保护下执行 fn。
func (cb *CircuitBreaker) Do(ctx context.Context, fn func(context.Context) error) error {
	if ctx == nil {
		return ErrNilContext
	}
	isProbe, err := cb.beforeCall()
	if err != nil {
		return err
	}
	callErr := fn(ctx)
	cb.afterCall(isProbe, callErr)
	return callErr
}

func (cb *CircuitBreaker) beforeCall() (bool, error) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	now := cb.now()
	if cb.state == StateOpen {
		if now.Before(cb.openedAt.Add(cb.resetTimeout)) {
			return false, ErrCircuitOpen
		}
		cb.state = StateHalfOpen
		cb.halfOpenInFlight = 0
		cb.halfOpenSuccesses = 0
	}
	if cb.state == StateHalfOpen {
		if cb.halfOpenInFlight >= cb.halfOpenMaxProbes {
			return false, ErrCircuitOpen
		}
		cb.halfOpenInFlight++
		return true, nil
	}
	return false, nil
}

func (cb *CircuitBreaker) afterCall(isProbe bool, err error) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if isProbe && cb.halfOpenInFlight > 0 {
		cb.halfOpenInFlight--
	}
	if err == nil {
		if cb.state == StateHalfOpen {
			cb.halfOpenSuccesses++
			if cb.halfOpenSuccesses >= cb.halfOpenMaxProbes {
				cb.state = StateClosed
				cb.failures = 0
				cb.halfOpenSuccesses = 0
			}
			return
		}
		cb.failures = 0
		return
	}
	if !cb.shouldTrip(err) {
		return
	}
	if cb.state == StateHalfOpen {
		cb.tripLocked()
		return
	}
	cb.failures++
	if cb.failures >= cb.failureThreshold {
		cb.tripLocked()
	}
}

func (cb *CircuitBreaker) tripLocked() {
	cb.state = StateOpen
	cb.openedAt = cb.now()
	cb.halfOpenInFlight = 0
	cb.halfOpenSuccesses = 0
}
