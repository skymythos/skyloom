package developmentenvironment

import (
	"context"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStartExcludesConcurrentStopAndObservation(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	if _, err := service.Restore(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Stop(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	service.provider = &interleavedLifecycleProvider{personalFakeProvider: provider, onStart: func() {
		if _, err := service.Stop(t.Context(), owner, created.ID); !errors.Is(err, ErrBusy) {
			t.Errorf("concurrent stop must be rejected before provider effects: %v", err)
		}
		if err := service.ReconcileObservedState(t.Context()); err != nil {
			t.Fatal(err)
		}
	}}
	if _, err := service.Start(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.DesiredState != DesiredRunning || !provider.status.Ready {
		t.Fatalf("database and runtime diverged: %+v ready=%t", stored, provider.status.Ready)
	}
}

type transientWorkspaceProvider struct {
	*personalFakeProvider
	err error
}

func (p *transientWorkspaceProvider) GetPersistentWorkspace(ctx context.Context, name string) (sandbox.PersistentWorkspaceStatus, error) {
	if p.err != nil {
		return sandbox.PersistentWorkspaceStatus{}, p.err
	}
	return p.personalFakeProvider.GetPersistentWorkspace(ctx, name)
}

func TestInterruptedRestoreKeepsIntentAcrossTransientWorkspaceFailure(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	fault := &recoveryFaultRepository{memoryPersonalEnvironmentRepository: repository, failFinalRestore: true}
	service.repository = fault
	if _, err := service.Restore(t.Context(), owner, created.ID); err == nil {
		t.Fatal("expected interrupted final write")
	}
	fault.failFinalRestore = false
	workspace := &transientWorkspaceProvider{personalFakeProvider: provider, err: errors.New("temporary Kubernetes outage")}
	service.workspaces = workspace
	if err := service.ReconcilePurges(t.Context()); err == nil {
		t.Fatal("expected dependency error")
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.ObservedState != statusRestoring || !provider.status.Ready {
		t.Fatalf("lost running restoration intent: state=%s ready=%t", stored.ObservedState, provider.status.Ready)
	}
	workspace.err = nil
	if err := service.ReconcilePurges(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, _ = repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.DeletedAt != nil {
		t.Fatal("restoration did not resume")
	}
}

func TestObservedReconcileRetriesPendingReservation(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	ledger := newReservationLedger()
	service := newReservedPersonalService(t, repository, provider, &now, ledger)
	owner := identity.Principal{SubjectID: "user-a"}
	ledger.fail = errors.New("ledger unavailable")
	if _, err := service.Create(t.Context(), owner, CreateRequest{Name: "cloud", Size: "standard"}); err == nil {
		t.Fatal("expected reservation failure")
	}
	visible, err := service.Get(t.Context(), owner)
	if err != nil || visible.Ready || visible.Status != StatusCreating {
		t.Fatalf("unregistered runtime became usable: %+v %v", visible, err)
	}
	if err := service.ReconcileObservedState(t.Context()); err == nil {
		t.Fatal("observed readiness must not conceal reservation failure")
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.ObservedState != statusReservationPending {
		t.Fatalf("lost pending reservation: %s", stored.ObservedState)
	}
	ledger.fail = nil
	if err := service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	if provider.createCount != 1 || ledger.cpu[stored.ID] != 500 {
		t.Fatal("pending reservation did not converge without a new runtime")
	}
}

func TestStartRecordsResourcesBeforeProviderAndRetriesUnknownResult(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	ledger := newReservationLedger()
	service := newReservedPersonalService(t, repository, provider, &now, ledger)
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "cloud", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Stop(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	ledger.fail = errors.New("ledger unavailable")
	if _, err = service.Start(t.Context(), owner, created.ID); err == nil || provider.startCount != 0 {
		t.Fatalf("started before recording resources: starts=%d err=%v", provider.startCount, err)
	}
	ledger.fail = nil
	provider.startErr = errors.New("provider response lost")
	if _, err = service.Start(t.Context(), owner, created.ID); err == nil {
		t.Fatal("expected unknown start result")
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	active, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || stored.ObservedState != StatusStarting || len(active) != 1 {
		t.Fatalf("unknown start lost intent/accounting: state=%s active=%v err=%v", stored.ObservedState, active, err)
	}
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !provider.status.Ready {
		t.Fatal("pending start was not retried")
	}
}

func TestDeleteRetryMustFinishStopping(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	if _, err := service.Restore(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	wrapper := &interleavedLifecycleProvider{personalFakeProvider: provider, stopErr: errors.New("provider unavailable")}
	service.provider = wrapper
	for range 2 {
		if _, err := service.Delete(t.Context(), owner, created.ID); err == nil {
			t.Fatal("delete succeeded before stopping the runtime")
		}
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.DeletedAt != nil || stored.ObservedState != StatusStopping {
		t.Fatal("failed deletion discarded pending stop")
	}
	wrapper.stopErr = nil
	if err := service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Delete(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
}

type retirementProvider struct {
	*personalFakeProvider
	err      error
	onRetire func(context.Context)
}

func (p *retirementProvider) RetireRuntime(ctx context.Context, handle sandbox.Handle) error {
	if p.onRetire != nil {
		p.onRetire(ctx)
	}
	if p.err != nil {
		return p.err
	}
	return p.Stop(ctx, handle)
}

func TestStopWaitsForRuntimeRetirementBeforeReleasingCapacity(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	ledger := newReservationLedger()
	service := newReservedPersonalService(t, repository, provider, &now, ledger)
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "cloud", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	retirer := &retirementProvider{personalFakeProvider: provider, err: errors.New("runtime still present")}
	retirer.onRetire = func(ctx context.Context) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("retirement requires a deadline")
		}
		if ledger.released[created.ID] {
			t.Error("capacity released before retirement")
		}
		if _, err := service.Start(ctx, owner, created.ID); !errors.Is(err, ErrBusy) {
			t.Errorf("start raced retirement: %v", err)
		}
	}
	service.provider = retirer
	if _, err = service.Stop(t.Context(), owner, created.ID); err == nil {
		t.Fatal("stop succeeded before runtime retirement")
	}
	active, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || len(active) != 1 || ledger.released[created.ID] {
		t.Fatalf("unfinished stop lost capacity: %v %v", active, err)
	}
	retirer.err, retirer.onRetire = nil, nil
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !ledger.released[created.ID] || provider.status.Ready {
		t.Fatal("pending stop did not converge after retirement")
	}
}

type developmentAllocationWitness struct{ service *Service }

func (w developmentAllocationWitness) ListActiveAllocations(ctx context.Context) ([]sandboxcatalog.ActiveAllocation, error) {
	return w.service.ActiveResourceAllocations(ctx)
}

func TestCapacityReadDuringReleaseCannotReviveReservation(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newReservedPersonalService(t, repository, provider, &now, newReservationLedger())
	catalogRepository := sandboxcatalogtest.NewMemoryRepository()
	catalog, err := sandboxcatalog.New(catalogRepository)
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.SetAllocationWitness(developmentAllocationWitness{service}); err != nil {
		t.Fatal(err)
	}
	service.reserveResources = catalog.RecordReservation
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	service.releaseResources = func(ctx context.Context, instanceID, id string) error {
		if err := catalog.ReleaseReservation(ctx, instanceID, id); err != nil {
			return err
		}
		_, err := catalog.ListInstances(ctx, admin)
		return err
	}
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "cloud", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Stop(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	rows, err := catalogRepository.ListReservations(t.Context())
	if err != nil || len(rows) != 1 || !rows[0].Released {
		t.Fatalf("released capacity revived: %v %v", rows, err)
	}
}

func TestReplacedWorkspaceExitsRestorationWithoutDeletingNewPVC(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	service.repository = &recoveryFaultRepository{memoryPersonalEnvironmentRepository: repository, failFinalRestore: true}
	if _, err := service.Restore(t.Context(), owner, created.ID); err == nil {
		t.Fatal("expected interrupted restore")
	}
	service.repository = repository
	provider.workspaceStatus.Identity = "replacement-pvc"
	if err := service.ReconcilePurges(t.Context()); !errors.Is(err, errWorkspaceReplaced) {
		t.Fatalf("replacement error: %v", err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.ObservedState == statusRestoring || provider.status.Ready {
		t.Fatal("unrecoverable restoration did not stop")
	}
	if err := service.Purge(t.Context(), owner, PurgeRequest{ID: created.ID, Confirmation: "machine"}); err == nil || errors.Is(err, ErrBusy) {
		t.Fatalf("purge should fail on UID fence, not an endless restoration: %v", err)
	}
	if provider.deleteWorkspaceCount != 0 {
		t.Fatal("replacement PVC was deleted")
	}
}

func TestPostgresLifecycleLockBoundsDedicatedConnections(t *testing.T) {
	config, err := pgxpool.ParseConfig(pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if _, err := pool.Exec(t.Context(), "CREATE SEQUENCE personal_environment_lifecycle_version"); err != nil {
		t.Fatal(err)
	}
	err = repository.WithLifecycleLock(t.Context(), "first", func() error {
		return repository.WithLifecycleLock(t.Context(), "second", func() error {
			return repository.WithLifecycleLock(t.Context(), "third", func() error {
				t.Fatal("lock connection budget exceeded")
				return nil
			})
		})
	})
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("admission error: %v", err)
	}
	if err = repository.WithLifecycleLock(t.Context(), "first", func() error { return nil }); err != nil {
		t.Fatal("lock admission was not released")
	}
}

func TestPostgresLifecycleLockReportsLostSession(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if _, err := pool.Exec(t.Context(), "CREATE SEQUENCE personal_environment_lifecycle_version"); err != nil {
		t.Fatal(err)
	}
	err = repository.WithLifecycleLock(t.Context(), "owner", func() error {
		var terminated bool
		query := "SELECT pg_terminate_backend(l.pid) FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid WHERE l.locktype='advisory' AND l.granted AND a.datname=current_database() AND l.pid<>pg_backend_pid() LIMIT 1"
		if err := pool.QueryRow(t.Context(), query).Scan(&terminated); err != nil {
			return err
		}
		if !terminated {
			t.Fatal("lock session was not terminated")
		}
		return nil
	})
	if err == nil {
		t.Fatal("lost lock session was reported as success")
	}
}
