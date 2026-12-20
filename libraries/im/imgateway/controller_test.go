package imgateway

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeSource struct {
	mu     sync.Mutex
	config ChannelConfig
	err    error
}

func (s *fakeSource) ResolveChannel(context.Context) (ChannelConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config, s.err
}

func (s *fakeSource) set(config ChannelConfig, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config, s.err = config, err
}

type fakeSession struct {
	closed chan struct{}
	once   sync.Once
}

func (s *fakeSession) Close() { s.once.Do(func() { close(s.closed) }) }

type fakeFactory struct {
	mu       sync.Mutex
	started  []ChannelConfig
	sessions []*fakeSession
	reports  []func(string, error)
	fail     error
}

func (f *fakeFactory) start(_ context.Context, config ChannelConfig, report func(string, error)) (ManagedSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, config)
	f.reports = append(f.reports, report)
	if f.fail != nil {
		return nil, f.fail
	}
	session := &fakeSession{closed: make(chan struct{})}
	f.sessions = append(f.sessions, session)
	return session, nil
}

func (f *fakeFactory) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

func closed(session *fakeSession) bool {
	select {
	case <-session.closed:
		return true
	default:
		return false
	}
}

func TestControllerStartsReplacesAndStopsSessionsFromConfig(t *testing.T) {
	t.Parallel()
	source := &fakeSource{}
	factory := &fakeFactory{}
	controller, err := NewController(source, factory.start)
	if err != nil {
		t.Fatal(err)
	}
	controller.Reconcile(t.Context())
	if status := controller.Status(); status.State != StateDisabled || factory.count() != 0 {
		t.Fatalf("disabled status=%#v started=%d", status, factory.count())
	}
	first := ChannelConfig{OrganizationID: "org", Provider: "feishu", TenantID: "tenant-a", AppID: "cli_a", AppSecret: "s", Revision: 1, Enabled: true}
	source.set(first, nil)
	controller.Reconcile(t.Context())
	if status := controller.Status(); status.State != StateConnecting || status.Provider != "feishu" || status.Revision != 1 || factory.count() != 1 {
		t.Fatalf("connecting status=%#v started=%d", status, factory.count())
	}
	// Same config: no restart.
	controller.Reconcile(t.Context())
	if factory.count() != 1 {
		t.Fatalf("unchanged config restarted the session: %d", factory.count())
	}
	factory.reports[0](StateConnected, nil)
	if status := controller.Status(); status.State != StateConnected || status.LastError != "" {
		t.Fatalf("connected status=%#v", status)
	}
	// A new revision (rotated secret) replaces the session.
	second := first
	second.Revision, second.AppSecret = 2, "rotated"
	source.set(second, nil)
	controller.Reconcile(t.Context())
	if factory.count() != 2 || !closed(factory.sessions[0]) || closed(factory.sessions[1]) {
		t.Fatalf("rotation: started=%d closed0=%v closed1=%v", factory.count(), closed(factory.sessions[0]), closed(factory.sessions[1]))
	}
	// A stale report from the replaced generation must not leak into status.
	factory.reports[0](StateConnectionFailed, errors.New("old"))
	if status := controller.Status(); status.State != StateConnecting || status.Revision != 2 {
		t.Fatalf("stale report changed status: %#v", status)
	}
	// Disabling stops the session.
	source.set(ChannelConfig{}, nil)
	controller.Reconcile(t.Context())
	if status := controller.Status(); status.State != StateDisabled || !closed(factory.sessions[1]) {
		t.Fatalf("disabled: status=%#v closed=%v", status, closed(factory.sessions[1]))
	}
	// Configuration read failure stops an active session and reports it.
	source.set(first, nil)
	controller.Reconcile(t.Context())
	source.set(ChannelConfig{}, errors.New("database unavailable"))
	controller.Reconcile(t.Context())
	if status := controller.Status(); status.State != StateConfigurationUnavailable || status.LastError != "database unavailable" || !closed(factory.sessions[2]) {
		t.Fatalf("unavailable: status=%#v", status)
	}
}

func TestControllerBacksOffAfterFactoryFailureAndSanitizesErrors(t *testing.T) {
	t.Parallel()
	source := &fakeSource{config: ChannelConfig{Provider: "lark", TenantID: "t", AppID: "a", AppSecret: "s", Revision: 3, Enabled: true}}
	factory := &fakeFactory{fail: errors.New("dial failed: app_secret=xyz invalid\nsecond line")}
	controller, err := NewController(source, factory.start)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)
	controller.now = func() time.Time { return now }
	controller.Reconcile(t.Context())
	status := controller.Status()
	if status.State != StateConnectionFailed || status.LastError != "provider error (details withheld)" || status.Revision != 3 {
		t.Fatalf("failed status=%#v", status)
	}
	controller.Reconcile(t.Context())
	if factory.count() != 1 {
		t.Fatalf("retried before backoff elapsed: %d", factory.count())
	}
	now = now.Add(16 * time.Second)
	controller.Reconcile(t.Context())
	if factory.count() != 2 {
		t.Fatalf("did not retry after backoff: %d", factory.count())
	}
	if got := SanitizeChannelError(errors.New("websocket: close 1006\nstack")); got != "websocket: close 1006" {
		t.Fatalf("sanitized=%q", got)
	}
	if got := SanitizeChannelError(nil); got != "" {
		t.Fatalf("nil sanitized=%q", got)
	}
}

func TestControllerRunReactsToKickAndClosesOnCancel(t *testing.T) {
	t.Parallel()
	source := &fakeSource{}
	factory := &fakeFactory{}
	controller, err := NewController(source, factory.start)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	kick := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() { defer close(done); controller.Run(ctx, time.Hour, kick) }()
	source.set(ChannelConfig{Provider: "feishu", TenantID: "t", AppID: "a", AppSecret: "s", Revision: 1, Enabled: true}, nil)
	kick <- struct{}{}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for factory.count() == 0 {
		select {
		case <-deadline.C:
			goto doneKick
		case <-ticker.C:
		}
	}
doneKick:
	if factory.count() != 1 {
		t.Fatalf("kick did not reconcile: %d", factory.count())
	}
	cancel()
	<-done
	if status := controller.Status(); status.State != StateDisabled || !closed(factory.sessions[0]) {
		t.Fatalf("after cancel status=%#v", status)
	}
	if _, err = NewController(nil, factory.start); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil source error=%v", err)
	}
}
