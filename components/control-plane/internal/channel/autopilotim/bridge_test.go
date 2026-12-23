package autopilotim

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type timeoutErrorBox struct{ err error }

type stubTurnTimeoutProvider struct {
	timeout atomic.Int64
	err     atomic.Value
}

func (s *stubTurnTimeoutProvider) EffectiveTurnTimeout(context.Context) (time.Duration, error) {
	if raw := s.err.Load(); raw != nil {
		if box, ok := raw.(timeoutErrorBox); ok && box.err != nil {
			return 0, box.err
		}
	}
	return time.Duration(s.timeout.Load()), nil
}

func TestBridgeDynamicTurnTimeoutProviderAndFallback(t *testing.T) {
	t.Parallel()
	provider := &stubTurnTimeoutProvider{}
	provider.timeout.Store(int64(42 * time.Minute))

	b := newBridge(nil, nil, nil, 0, provider, 0, nil, nil)
	if got := b.effectiveTurnTimeout(t.Context()); got != 42*time.Minute {
		t.Fatalf("effectiveTurnTimeout() = %v, want 42m", got)
	}

	// Dynamic update takes effect immediately without recreating the bridge.
	provider.timeout.Store(int64(60 * time.Minute))
	if got := b.effectiveTurnTimeout(t.Context()); got != 60*time.Minute {
		t.Fatalf("updated effectiveTurnTimeout() = %v, want 60m", got)
	}

	// Provider error or non-positive duration falls back safely to configured default.
	provider.err.Store(timeoutErrorBox{err: errors.New("db temporarily unavailable")})
	if got := b.effectiveTurnTimeout(t.Context()); got != defaultTurnTimeout {
		t.Fatalf("error fallback effectiveTurnTimeout() = %v, want %v", got, defaultTurnTimeout)
	}

	provider.err.Store(timeoutErrorBox{})
	provider.timeout.Store(0)
	bWithCustomFallback := newBridge(nil, nil, nil, 25*time.Minute, provider, 0, nil, nil)
	if got := bWithCustomFallback.effectiveTurnTimeout(t.Context()); got != 25*time.Minute {
		t.Fatalf("zero duration fallback effectiveTurnTimeout() = %v, want 25m", got)
	}
}
