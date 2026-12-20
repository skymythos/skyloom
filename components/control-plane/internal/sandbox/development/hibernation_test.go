package developmentenvironment

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type hibernatableFakeProvider struct {
	mu             sync.Mutex
	inner          *personalFakeProvider
	supportsCR     bool
	hibernateCount int
	hibernateErr   error
	wakeCount      int
	wakeErr        error
	wakeAsync      bool
}

func (p *hibernatableFakeProvider) EnsurePersistentWorkspace(ctx context.Context, w sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.EnsurePersistentWorkspace(ctx, w)
}

func (p *hibernatableFakeProvider) GetPersistentWorkspace(ctx context.Context, ref string) (sandbox.PersistentWorkspaceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.GetPersistentWorkspace(ctx, ref)
}

func (p *hibernatableFakeProvider) DeletePersistentWorkspace(ctx context.Context, ref, uid string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.DeletePersistentWorkspace(ctx, ref, uid)
}

func (p *hibernatableFakeProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Create(ctx, spec)
}

func (p *hibernatableFakeProvider) Get(ctx context.Context, handle sandbox.Handle) (sandbox.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Get(ctx, handle)
}

func (p *hibernatableFakeProvider) List(ctx context.Context) ([]sandbox.Handle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.List(ctx)
}

func (p *hibernatableFakeProvider) Bind(ctx context.Context, handle sandbox.Handle, a, b string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Bind(ctx, handle, a, b)
}

func (p *hibernatableFakeProvider) Delete(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Delete(ctx, handle)
}

func (p *hibernatableFakeProvider) Stop(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Stop(ctx, handle)
}

func (p *hibernatableFakeProvider) Start(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Start(ctx, handle)
}

func (p *hibernatableFakeProvider) FenceLifecycleOperation(ctx context.Context, handle sandbox.Handle, ref, uid string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.FenceLifecycleOperation(ctx, handle, ref, uid)
}

func (p *hibernatableFakeProvider) HibernationCapability(_ context.Context, _ sandbox.Handle) sandbox.HibernationCapability {
	p.mu.Lock()
	defer p.mu.Unlock()
	return sandbox.HibernationCapability{SupportsMemoryCheckpoint: p.supportsCR}
}

func (p *hibernatableFakeProvider) Hibernate(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hibernateCount++
	if p.hibernateErr != nil {
		return p.hibernateErr
	}
	return p.inner.Stop(ctx, handle)
}

func (p *hibernatableFakeProvider) Wake(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wakeCount++
	if p.wakeErr != nil {
		return p.wakeErr
	}
	if p.wakeAsync {
		p.inner.status.Phase = sandbox.PhasePending
		p.inner.status.Ready = false
		return nil
	}
	return p.inner.Start(ctx, handle)
}

type fakePostRestoreNotifier struct {
	mu      sync.Mutex
	calls   []PostRestoreTarget
	reqs    []PostRestoreRequest
	failErr error
}

func (f *fakePostRestoreNotifier) NotifyPostRestore(_ context.Context, target PostRestoreTarget, req PostRestoreRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, target)
	f.reqs = append(f.reqs, req)
	return f.failErr
}

func TestHTTPPostRestoreNotifier(t *testing.T) {
	var gotUser, gotGen string
	var gotReq PostRestoreRequest
	var statusCode = http.StatusOK

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != postRestorePath {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		gotUser = r.Header.Get("X-Forwarded-User")
		gotGen = r.Header.Get("X-Fusion-Runtime-Generation")
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.WriteHeader(statusCode)
	}))
	defer server.Close()

	host, portText, _ := net.SplitHostPort(server.Listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	notifier := newHTTPPostRestoreNotifier()

	req := PostRestoreRequest{RestoreEpoch: 3, Credentials: map[string]string{"FUSION_PROJECT_MEMORY_TOKEN": "tok-1"}}
	target := PostRestoreTarget{OwnerID: "user-a", Generation: 2, PodIP: host, Port: int32(port)}
	if err := notifier.NotifyPostRestore(t.Context(), target, req); err != nil {
		t.Fatalf("NotifyPostRestore() error = %v", err)
	}
	if gotUser != "user-a" || gotGen != "2" || gotReq.RestoreEpoch != 3 || gotReq.Credentials["FUSION_PROJECT_MEMORY_TOKEN"] != "tok-1" {
		t.Fatalf("captured = user:%q gen:%q req:%#v", gotUser, gotGen, gotReq)
	}

	statusCode = http.StatusConflict
	if err := notifier.NotifyPostRestore(t.Context(), target, req); err == nil {
		t.Fatal("expected error for non-200 status")
	}
	if err := notifier.NotifyPostRestore(t.Context(), target, PostRestoreRequest{RestoreEpoch: 0}); err == nil {
		t.Fatal("expected error for zero restoreEpoch")
	}
	if err := notifier.NotifyPostRestore(t.Context(), PostRestoreTarget{}, req); err == nil {
		t.Fatal("expected error for empty target")
	}
}

func TestHibernateWakeAndIncompatibleFallbackRetainsPVC(t *testing.T) {
	now := time.Date(2026, time.November, 25, 10, 0, 0, 0, time.UTC)
	repo := newMemoryPersonalEnvironmentRepository()
	inner := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.15", NodeName: "node-sticky-1", ObservedGeneration: 2}}
	provider := &hibernatableFakeProvider{inner: inner, supportsCR: true}
	notifier := &fakePostRestoreNotifier{}

	svc, err := New(Config{
		Provider:              provider,
		EnvironmentRepository: repo,
		SecretLeases:          sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now }),
		InstallationID:        "fusion-local",
		Image:                 "registry.example/dev@sha256:" + strings.Repeat("a", 64),
		MountedInstanceID:     "cluster-a",
		PostRestoreNotifier:   notifier,
		RuntimeActivity:       fixedIdleActivity{lastActivity: now},
		ProjectMemoryEndpoint: "http://memory:8085",
		ProjectMemoryToken:    func(userID string) (string, error) { return "mem-" + userID, nil },
		Now:                   func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := svc.Create(t.Context(), principal, CreateRequest{Name: "cr-dev", IdleTimeoutMinutes: new(15)})
	if err != nil {
		t.Fatal(err)
	}
	if created.NodeName != "node-sticky-1" {
		t.Fatalf("NodeName = %q, want node-sticky-1", created.NodeName)
	}

	// Idle reconciliation triggers memory hibernation when SupportsMemoryCheckpoint is true.
	now = now.Add(20 * time.Minute)
	if err := svc.ReconcileIdle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if provider.hibernateCount != 1 || inner.stopCount != 1 {
		t.Fatalf("hibernateCount=%d stopCount=%d", provider.hibernateCount, inner.stopCount)
	}
	stored, err := repo.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != StatusHibernated {
		t.Fatalf("stored record after hibernate = %+v err=%v", stored, err)
	}
	state, exists, err := svc.PersonalSandboxState(t.Context(), principal)
	if err != nil || !exists || state.Status != StatusStopped || !state.Hibernated || state.NodeName != "node-sticky-1" {
		t.Fatalf("state after hibernate = %#v exists=%v err=%v", state, exists, err)
	}

	// Waking calls Wake + PostRestoreNotifier and keeps the PVC.
	woken, err := svc.EnsureAvailable(t.Context(), principal, "")
	if err != nil {
		t.Fatal(err)
	}
	if woken.WorkspaceReference != created.WorkspaceReference || provider.wakeCount != 1 || inner.startCount != 1 {
		t.Fatalf("wake=%#v wakeCount=%d startCount=%d", woken, provider.wakeCount, inner.startCount)
	}
	if len(notifier.calls) != 1 || notifier.reqs[0].RestoreEpoch != 1 || notifier.reqs[0].Credentials["FUSION_PROJECT_MEMORY_TOKEN"] != "mem-user-a" {
		t.Fatalf("post-restore calls=%#v reqs=%#v", notifier.calls, notifier.reqs)
	}

	// Hibernate again, then force ErrCheckpointIncompatible on Wake -> falls back to cold Start retaining PVC.
	hibernatedEnv, err := svc.Hibernate(t.Context(), principal, created.ID)
	if err != nil || hibernatedEnv.Status != StatusStopped || !hibernatedEnv.Hibernated {
		t.Fatalf("Hibernate() = %#v, err=%v", hibernatedEnv, err)
	}
	storedAfterHibernate, err := repo.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || storedAfterHibernate.ObservedState != StatusHibernated {
		t.Fatalf("stored observed state = %q, want %q (err=%v)", storedAfterHibernate.ObservedState, StatusHibernated, err)
	}
	// Public status projects StatusHibernating -> StatusStopping and StatusHibernated -> StatusStopped even on provider.Get error.
	if envFromHibernating := environmentFromRecord(PersonalEnvironment{ObservedState: StatusHibernating}); envFromHibernating.Status != StatusStopping || envFromHibernating.Hibernated {
		t.Fatalf("environmentFromRecord(hibernating) = %#v", envFromHibernating)
	}
	inner.getErr = context.DeadlineExceeded
	degradedState, _, err := svc.PersonalSandboxState(t.Context(), principal)
	if err != nil || degradedState.Status != StatusStopped || !degradedState.Hibernated {
		t.Fatalf("degraded hibernated state = %#v err=%v", degradedState, err)
	}
	inner.getErr = nil
	provider.wakeErr = sandbox.ErrCheckpointIncompatible
	coldFallback, err := svc.Start(t.Context(), principal, created.ID)
	if err != nil {
		t.Fatalf("cold fallback Start() error = %v", err)
	}
	if coldFallback.WorkspaceReference != created.WorkspaceReference || inner.deleteWorkspaceCount != 0 {
		t.Fatalf("cold fallback mutated PVC: %#v deletes=%d", coldFallback, inner.deleteWorkspaceCount)
	}
	if provider.wakeCount != 2 || inner.startCount != 2 || len(notifier.calls) != 1 {
		t.Fatalf("expected cold Start fallback without PostRestore: wake=%d start=%d notify=%d", provider.wakeCount, inner.startCount, len(notifier.calls))
	}
}

type listCountingRepo struct {
	*concurrentPersonalEnvRepo
	listCalls atomic.Int32
}

func (r *listCountingRepo) ListPersonalEnvironments(ctx context.Context) ([]PersonalEnvironment, error) {
	r.listCalls.Add(1)
	return r.concurrentPersonalEnvRepo.ListPersonalEnvironments(ctx)
}

func TestTargetedFastConvergenceAvoidsFullTableScansAndUses300msBurst(t *testing.T) {
	if fastConvergenceBurstInterval != 300*time.Millisecond {
		t.Fatalf("fastConvergenceBurstInterval = %v, want 300ms", fastConvergenceBurstInterval)
	}
	now := time.Date(2026, time.November, 25, 11, 0, 0, 0, time.UTC)
	repo := &listCountingRepo{concurrentPersonalEnvRepo: &concurrentPersonalEnvRepo{inner: newMemoryPersonalEnvironmentRepository()}}
	provider := &concurrentPersonalProvider{inner: &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.22"}}}
	healthy := make(chan Environment, 2)
	svc, err := New(Config{
		Provider:              provider,
		EnvironmentRepository: repo,
		InstallationID:        "fusion-local",
		Image:                 "registry.example/dev@sha256:" + strings.Repeat("a", 64),
		ManagedServiceProber:  &fakeManagedServiceProber{},
		RuntimeActivity:       fixedIdleActivity{lastActivity: now},
		Now:                   func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetStateObserver(func(_ context.Context, env Environment) error {
		if env.Ready && len(env.ManagedServices) > 0 && env.ManagedServices[0].Health.State == ManagedServiceHealthHealthy {
			select {
			case healthy <- env:
			default:
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	principal := identity.Principal{SubjectID: "user-fast"}
	if _, err := svc.Create(t.Context(), principal, CreateRequest{Name: "fast"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Stop(t.Context(), principal, svc.observedEnvironmentIDForTest(t, principal)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.RunManagedServiceHealthReconciler(ctx, time.Hour, nil)
	}()

	// Wait for initial tick reconciliation to finish before counting fast-convergence scans.
	time.Sleep(50 * time.Millisecond)
	beforeListCalls := repo.listCalls.Load()

	if _, err := svc.EnsureAvailable(t.Context(), principal, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-healthy:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for targeted fast convergence")
	}
	afterListCalls := repo.listCalls.Load()
	if afterListCalls != beforeListCalls {
		t.Fatalf("targeted fast convergence performed full-table ListPersonalEnvironments (%d -> %d)", beforeListCalls, afterListCalls)
	}
	cancel()
	<-done
}

func (service *Service) observedEnvironmentIDForTest(t *testing.T, principal identity.Principal) string {
	t.Helper()
	env, err := service.Get(t.Context(), principal)
	if err != nil {
		t.Fatal(err)
	}
	return env.ID
}

func TestHibernateFallbacksAndAsyncPostRestore(t *testing.T) {
	now := time.Date(2026, time.November, 25, 12, 0, 0, 0, time.UTC)
	repo := newMemoryPersonalEnvironmentRepository()
	inner := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.30"}}
	inner.handle.ProviderInstanceID = "cluster-a"
	provider := &hibernatableFakeProvider{inner: inner, supportsCR: false}
	notifier := &fakePostRestoreNotifier{}
	released := 0
	svc, err := New(Config{
		Provider:              provider,
		EnvironmentRepository: repo,
		InstallationID:        "fusion-local",
		Image:                 "registry.example/dev@sha256:" + strings.Repeat("a", 64),
		MountedInstanceID:     "cluster-a",
		PostRestoreNotifier:   notifier,
		ReserveResources:      func(context.Context, string, string, int64, int64) error { return nil },
		ReleaseResources:      func(context.Context, string, string) error { released++; return nil },
		RuntimeActivity:       fixedIdleActivity{lastActivity: now},
		Now:                   func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-b"}
	created, err := svc.Create(t.Context(), principal, CreateRequest{Name: "async-cr"})
	if err != nil {
		t.Fatal(err)
	}
	// EnsureAvailable on an already running environment triggers fast convergence without Start.
	if _, err := svc.EnsureAvailable(t.Context(), principal, ""); err != nil {
		t.Fatal(err)
	}
	// Hibernate when SupportsMemoryCheckpoint == false falls back cleanly to Stop.
	stopped, err := svc.Hibernate(t.Context(), principal, created.ID)
	if err != nil || stopped.Status != StatusStopped || provider.hibernateCount != 0 || released != 1 {
		t.Fatalf("disabled hibernate = %#v count=%d released=%d err=%v", stopped, provider.hibernateCount, released, err)
	}
	// Enable CR, Start back up, then Hibernate with transient failure and recover via ReconcileObservedState.
	if _, err := svc.Start(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	provider.supportsCR = true
	provider.hibernateErr = context.DeadlineExceeded
	if _, err := svc.Hibernate(t.Context(), principal, created.ID); err == nil {
		t.Fatal("expected hibernate failure")
	}
	provider.hibernateErr = nil
	if err := svc.ReconcileObservedState(t.Context()); err != nil {
		t.Fatalf("ReconcileObservedState() retry hibernate error = %v", err)
	}
	// Async wake: Ready is false during Start, then turns true before ReconcileObservedState.
	provider.wakeAsync = true
	if _, err := svc.Start(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	if len(notifier.calls) != 0 {
		t.Fatalf("post-restore should wait until Pod is Ready: %#v", notifier.calls)
	}
	provider.wakeAsync = false
	inner.status.Phase = sandbox.PhaseRunning
	inner.status.Ready = true
	notifier.failErr = context.DeadlineExceeded
	if err := svc.ReconcileObservedState(t.Context()); err == nil {
		t.Fatal("expected ReconcileObservedState to report post-restore failure")
	}
	notifier.failErr = nil
	if err := svc.ReconcileObservedState(t.Context()); err != nil {
		t.Fatalf("ReconcileObservedState() post-restore retry error = %v", err)
	}
	if len(notifier.calls) != 2 || notifier.reqs[1].RestoreEpoch != 1 {
		t.Fatalf("expected async post-restore retry with same epoch 1: %#v", notifier.reqs)
	}
	// Non-incompatible Wake error stops Start and preserves Starting state.
	if _, err := svc.Hibernate(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	provider.wakeErr = context.DeadlineExceeded
	if _, err := svc.Start(t.Context(), principal, created.ID); err == nil {
		t.Fatal("expected non-incompatible wake error")
	}
}
