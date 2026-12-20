package developmentenvironment

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestEnsureAvailableCreatesDefaultEnvironmentOnceAndWakesStopped(t *testing.T) {
	now := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.9"}}
	service, err := New(Config{
		Provider:              provider,
		EnvironmentRepository: repository,
		InstallationID:        "fusion-local",
		ResolveDevelopment: func(_ context.Context, imageID, sizeID string) (sandboxsettings.DevelopmentSelection, error) {
			if imageID != "" || sizeID != "" {
				t.Fatalf("unexpected explicit selection %q/%q", imageID, sizeID)
			}
			return sandboxsettings.DevelopmentSelection{
				Revision: 3,
				Image:    sandboxsettings.ImageTemplate{ID: "ubuntu-24.04", Name: "Ubuntu", OperatingSystem: "linux", Image: "registry.example/dev@sha256:" + strings.Repeat("b", 64)},
				Resources: sandboxsettings.ResourceTemplate{
					ID: "standard", CPURequestMillis: 2000, MemoryRequestMiB: 4096, CPULimitMillis: 2000, MemoryLimitMiB: 4096, DiskGiB: 50,
				},
				ManagedServices: sandboxsettings.DefaultManagedServices(),
			}, nil
		},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}

	if _, exists, stateErr := service.PersonalSandboxState(t.Context(), principal); stateErr != nil || exists {
		t.Fatalf("initial state = (%v, %v)", exists, stateErr)
	}
	created, err := service.EnsureAvailable(t.Context(), principal, "ws-1")
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != defaultSeamlessEnvironmentName || created.DesiredState != DesiredRunning || provider.createCount != 1 {
		t.Fatalf("created = %#v, createCount=%d", created, provider.createCount)
	}
	pvcRef := created.WorkspaceReference
	if _, err = service.Stop(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	woken, err := service.EnsureAvailable(t.Context(), principal, "ws-1")
	if err != nil {
		t.Fatal(err)
	}
	if woken.ID != created.ID || woken.WorkspaceReference != pvcRef || woken.DesiredState != DesiredRunning {
		t.Fatalf("woken = %#v, want id=%s pvc=%s", woken, created.ID, pvcRef)
	}
	if provider.createCount != 1 || provider.startCount != 1 {
		t.Fatalf("provider counts create=%d start=%d", provider.createCount, provider.startCount)
	}
}

func TestEnsureAvailableRejectsDeletedRecoveryFailedAndBusy(t *testing.T) {
	now := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)
	principal := identity.Principal{SubjectID: "user-a"}
	for _, tc := range []struct {
		name    string
		mutate  func(*PersonalEnvironment)
		wantErr error
	}{
		{name: "deleted", mutate: func(r *PersonalEnvironment) { ts := now; r.DeletedAt = &ts; r.ObservedState = StatusDeleted }, wantErr: ErrRecoveryRequired},
		{name: "recovery_failed", mutate: func(r *PersonalEnvironment) { r.ObservedState = StatusRecoveryFailed }, wantErr: ErrRecoveryRequired},
		{name: "legacy_unrecoverable", mutate: func(r *PersonalEnvironment) { r.LegacyMigrationStatus = StatusLegacyUnrecoverable }, wantErr: ErrRecoveryRequired},
		{name: "upgrading", mutate: func(r *PersonalEnvironment) { r.ObservedState = StatusUpgrading }, wantErr: ErrBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository := newMemoryPersonalEnvironmentRepository()
			provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.9"}}
			service := newPersonalService(t, repository, provider, &now)
			env, err := service.Create(t.Context(), principal, CreateRequest{Name: "dev", Size: "standard", IdleTimeoutMinutes: new(60)})
			if err != nil {
				t.Fatal(err)
			}
			stored := repository.values[principal.SubjectID]
			tc.mutate(&stored)
			repository.values[principal.SubjectID] = stored
			if _, ensureErr := service.EnsureAvailable(t.Context(), principal, "ws-1"); !errors.Is(ensureErr, tc.wantErr) {
				t.Fatalf("EnsureAvailable error = %v, want %v (env=%s)", ensureErr, tc.wantErr, env.ID)
			}
			if _, _, stateErr := service.PersonalSandboxState(t.Context(), principal); errors.Is(tc.wantErr, ErrRecoveryRequired) && !errors.Is(stateErr, ErrRecoveryRequired) {
				t.Fatalf("PersonalSandboxState error = %v, want ErrRecoveryRequired", stateErr)
			}
			if provider.createCount != 1 || provider.startCount != 0 {
				t.Fatalf("unexpected provider mutations create=%d start=%d", provider.createCount, provider.startCount)
			}
		})
	}
}

func TestFastConvergenceReconcilesHealthImmediatelyAfterWake(t *testing.T) {
	now := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)
	repository := &concurrentPersonalEnvRepo{inner: newMemoryPersonalEnvironmentRepository()}
	provider := &concurrentPersonalProvider{inner: &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.12"}}}
	healthy := make(chan Environment, 4)
	service, err := New(Config{
		Provider:              provider,
		EnvironmentRepository: repository,
		InstallationID:        "fusion-local",
		Image:                 "registry.example/dev@sha256:" + strings.Repeat("a", 64),
		ManagedServiceProber:  &fakeManagedServiceProber{},
		RuntimeActivity:       fixedIdleActivity{lastActivity: now},
		Now:                   func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SetStateObserver(func(_ context.Context, value Environment) error {
		if value.Ready && len(value.ManagedServices) > 0 && value.ManagedServices[0].Health.State == ManagedServiceHealthHealthy {
			select {
			case healthy <- value:
			default:
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.RunManagedServiceHealthReconciler(ctx, time.Hour, nil)
	}()

	principal := identity.Principal{SubjectID: "user-a"}
	if _, err := service.EnsureAvailable(t.Context(), principal, "ws-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case observed := <-healthy:
		if observed.ManagedServices[0].Health.State != ManagedServiceHealthHealthy {
			t.Fatalf("observed health = %#v", observed.ManagedServices[0].Health)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fast convergence health observer")
	}
	cancel()
	<-done
}

type concurrentPersonalEnvRepo struct {
	mu    sync.Mutex
	inner *memoryPersonalEnvironmentRepository
}

func (r *concurrentPersonalEnvRepo) WithLifecycleLock(ctx context.Context, userID string, action func() error) error {
	return r.inner.WithLifecycleLock(ctx, userID, action)
}
func (r *concurrentPersonalEnvRepo) WithLifecycleOperation(ctx context.Context, userID string, action func(context.Context) error) error {
	return r.inner.WithLifecycleOperation(ctx, userID, action)
}
func (r *concurrentPersonalEnvRepo) CreatePersonalEnvironment(ctx context.Context, value PersonalEnvironment) (PersonalEnvironment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner.CreatePersonalEnvironment(ctx, value)
}
func (r *concurrentPersonalEnvRepo) GetPersonalEnvironment(ctx context.Context, userID string) (PersonalEnvironment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner.GetPersonalEnvironment(ctx, userID)
}
func (r *concurrentPersonalEnvRepo) ListPersonalEnvironments(ctx context.Context) ([]PersonalEnvironment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner.ListPersonalEnvironments(ctx)
}
func (r *concurrentPersonalEnvRepo) SavePersonalEnvironment(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner.SavePersonalEnvironment(ctx, value, expected)
}
func (r *concurrentPersonalEnvRepo) SavePersonalEnvironmentResourceUpgrade(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner.SavePersonalEnvironmentResourceUpgrade(ctx, value, expected)
}
func (r *concurrentPersonalEnvRepo) SavePersonalEnvironmentRuntimeUpgrade(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner.SavePersonalEnvironmentRuntimeUpgrade(ctx, value, expected)
}
func (r *concurrentPersonalEnvRepo) PurgePersonalEnvironment(ctx context.Context, userID, id string, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inner.PurgePersonalEnvironment(ctx, userID, id, expected)
}

type concurrentPersonalProvider struct {
	mu    sync.Mutex
	inner *personalFakeProvider
}

func (p *concurrentPersonalProvider) EnsurePersistentWorkspace(ctx context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.EnsurePersistentWorkspace(ctx, workspace)
}
func (p *concurrentPersonalProvider) GetPersistentWorkspace(ctx context.Context, ref string) (sandbox.PersistentWorkspaceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.GetPersistentWorkspace(ctx, ref)
}
func (p *concurrentPersonalProvider) DeletePersistentWorkspace(ctx context.Context, ref, uid string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.DeletePersistentWorkspace(ctx, ref, uid)
}
func (p *concurrentPersonalProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Create(ctx, spec)
}
func (p *concurrentPersonalProvider) Get(ctx context.Context, handle sandbox.Handle) (sandbox.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Get(ctx, handle)
}
func (p *concurrentPersonalProvider) List(ctx context.Context) ([]sandbox.Handle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.List(ctx)
}
func (p *concurrentPersonalProvider) Bind(ctx context.Context, handle sandbox.Handle, a, b string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Bind(ctx, handle, a, b)
}
func (p *concurrentPersonalProvider) Delete(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Delete(ctx, handle)
}
func (p *concurrentPersonalProvider) Start(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Start(ctx, handle)
}
func (p *concurrentPersonalProvider) Stop(ctx context.Context, handle sandbox.Handle) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.Stop(ctx, handle)
}
func (p *concurrentPersonalProvider) FenceLifecycleOperation(ctx context.Context, handle sandbox.Handle, ref, uid string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inner.FenceLifecycleOperation(ctx, handle, ref, uid)
}
