package group

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type hibernatableGroupProvider struct {
	*fakeProvider
	supportsCR     bool
	hibernateCount int
	wakeCount      int
	wakeErr        error
}

func (p *hibernatableGroupProvider) HibernationCapability(_ context.Context, _ sandbox.Handle) sandbox.HibernationCapability {
	return sandbox.HibernationCapability{SupportsMemoryCheckpoint: p.supportsCR}
}

func (p *hibernatableGroupProvider) Hibernate(ctx context.Context, handle sandbox.Handle) error {
	p.hibernateCount++
	return p.Stop(ctx, handle)
}

func (p *hibernatableGroupProvider) Wake(ctx context.Context, handle sandbox.Handle) error {
	p.wakeCount++
	if p.wakeErr != nil {
		return p.wakeErr
	}
	return p.Start(ctx, handle)
}

type fakeGroupPostRestore struct {
	mu      sync.Mutex
	targets []PostRestoreTarget
	reqs    []PostRestoreRequest
	failErr error
}

func (f *fakeGroupPostRestore) NotifyPostRestore(_ context.Context, target PostRestoreTarget, req PostRestoreRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.targets = append(f.targets, target)
	f.reqs = append(f.reqs, req)
	return f.failErr
}

func TestGroupHibernationWakeAndIncompatibleFallback(t *testing.T) {
	f := newFixture(t)
	hp := &hibernatableGroupProvider{fakeProvider: f.p, supportsCR: true}
	notifier := &fakeGroupPostRestore{}
	cfg := f.s.cfg
	cfg.Provider = hp
	cfg.PostRestore = notifier
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.s = svc

	a := f.acquire(t, "alice")
	f.now = f.now.Add(f.s.cfg.IdleTimeout + f.s.cfg.LeaseTTL)
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if hp.hibernateCount != 1 || !f.record(t).Hibernated {
		t.Fatalf("expected hibernated group record, count=%d rec=%+v", hp.hibernateCount, f.record(t))
	}

	b := f.acquire(t, "bob")
	if b.EnvironmentID != a.EnvironmentID || hp.wakeCount != 1 {
		t.Fatalf("wake failed: b=%+v wakeCount=%d", b, hp.wakeCount)
	}
	if len(notifier.targets) != 1 || notifier.targets[0].OwnerID != "group-a" || notifier.reqs[0].RestoreEpoch != 1 {
		t.Fatalf("group post-restore = %#v %#v", notifier.targets, notifier.reqs)
	}

	// Hibernate again and simulate ErrCheckpointIncompatible -> falls back to cold Start retaining volume.
	f.now = f.now.Add(f.s.cfg.IdleTimeout + f.s.cfg.LeaseTTL)
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	hp.wakeErr = sandbox.ErrCheckpointIncompatible
	c := f.acquire(t, "alice")
	if c.EnvironmentID != a.EnvironmentID || hp.wakeCount != 2 || f.p.starts < 2 || f.p.volumeDeletes != 0 {
		t.Fatalf("cold fallback failed: c=%+v wake=%d starts=%d volDeletes=%d", c, hp.wakeCount, f.p.starts, f.p.volumeDeletes)
	}
	if len(notifier.targets) != 1 {
		t.Fatalf("cold fallback should not call post-restore: %#v", notifier.targets)
	}
	if err := errors.Unwrap(hp.wakeErr); err != nil {
		t.Fatalf("unexpected wrapped err: %v", err)
	}
}

func TestGroupHTTPPostRestoreNotifier(t *testing.T) {
	var gotUser, gotGen string
	var gotReq PostRestoreRequest
	statusCode := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser = r.Header.Get("X-Forwarded-User")
		gotGen = r.Header.Get("X-Fusion-Runtime-Generation")
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.WriteHeader(statusCode)
	}))
	defer server.Close()
	host, portText, _ := net.SplitHostPort(server.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	notifier := newHTTPPostRestoreNotifier()
	target := PostRestoreTarget{OwnerID: "group-a", Generation: 1, PodIP: host, Port: int32(port)}
	if err := notifier.NotifyPostRestore(t.Context(), target, PostRestoreRequest{RestoreEpoch: 2}); err != nil {
		t.Fatal(err)
	}
	if gotUser != "group-a" || gotGen != "1" || gotReq.RestoreEpoch != 2 {
		t.Fatalf("got user=%q gen=%q req=%#v", gotUser, gotGen, gotReq)
	}
	statusCode = http.StatusForbidden
	if err := notifier.NotifyPostRestore(t.Context(), target, PostRestoreRequest{RestoreEpoch: 2}); err == nil {
		t.Fatal("expected error on 403")
	}
	if err := notifier.NotifyPostRestore(t.Context(), target, PostRestoreRequest{RestoreEpoch: 0}); err == nil {
		t.Fatal("expected error on zero epoch")
	}
	if err := notifier.NotifyPostRestore(t.Context(), PostRestoreTarget{}, PostRestoreRequest{RestoreEpoch: 1}); err == nil {
		t.Fatal("expected error on empty target")
	}
}

func TestGroupHibernationAndWakeErrorBranches(t *testing.T) {
	f := newFixture(t)
	hp := &hibernatableGroupProvider{fakeProvider: f.p, supportsCR: true}
	notifier := &fakeGroupPostRestore{}
	cfg := f.s.cfg
	cfg.Provider = hp
	cfg.PostRestore = notifier
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.s = svc
	_ = f.acquire(t, "alice")
	f.now = f.now.Add(f.s.cfg.IdleTimeout + f.s.cfg.LeaseTTL)
	if err := f.s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Non-incompatible Wake error prevents falling back to cold Start.
	hp.wakeErr = context.DeadlineExceeded
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded on Wake, got %v", err)
	}
	hp.wakeErr = nil

	// Post-restore failure aborts transition to Running so retry re-notifies.
	notifier.failErr = context.DeadlineExceeded
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected post-restore error, got %v", err)
	}
	notifier.failErr = nil
	if _, err := f.s.Acquire(t.Context(), "group-a", "alice"); err != nil {
		t.Fatalf("Acquire retry error = %v", err)
	}
}
