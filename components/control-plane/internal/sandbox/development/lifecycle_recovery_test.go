package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5/pgxpool"
)

type interleavedLifecycleProvider struct {
	*personalFakeProvider
	onDelete                      func()
	onStart                       func()
	stopErr                       error
	deleteErr, workspaceDeleteErr error
}

func (p *interleavedLifecycleProvider) Delete(ctx context.Context, handle sandbox.Handle) error {
	if p.onDelete != nil {
		p.onDelete()
	}
	if p.deleteErr != nil {
		return p.deleteErr
	}
	return p.personalFakeProvider.Delete(ctx, handle)
}

func (p *interleavedLifecycleProvider) DeletePersistentWorkspace(ctx context.Context, name, uid string) error {
	if p.workspaceDeleteErr != nil {
		return p.workspaceDeleteErr
	}
	return p.personalFakeProvider.DeletePersistentWorkspace(ctx, name, uid)
}

func (p *interleavedLifecycleProvider) Start(ctx context.Context, handle sandbox.Handle) error {
	if p.onStart != nil {
		p.onStart()
	}
	return p.personalFakeProvider.Start(ctx, handle)
}

func (p *interleavedLifecycleProvider) Stop(ctx context.Context, handle sandbox.Handle) error {
	if p.stopErr != nil {
		return p.stopErr
	}
	return p.personalFakeProvider.Stop(ctx, handle)
}

func deletedLifecycleFixture(t *testing.T) (*Service, *memoryPersonalEnvironmentRepository, *personalFakeProvider, identity.Principal, Environment) {
	t.Helper()
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Delete(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	return service, repository, provider, owner, created
}

// 模拟清理已进入运行时副作用后，另一个请求尝试恢复：恢复必须在启动前被拒绝。
func TestPurgeFencesConcurrentRestore(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	service.provider = &interleavedLifecycleProvider{personalFakeProvider: provider, onDelete: func() {
		stored, err := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
		if err != nil || stored.ObservedState != statusPurging {
			t.Fatalf("purge intent not persisted: %+v %v", stored, err)
		}
		if _, err = service.Restore(t.Context(), owner, created.ID); !errors.Is(err, ErrBusy) {
			t.Fatalf("restore while purge is active: %v", err)
		}
	}}
	if err := service.Purge(t.Context(), owner, PurgeRequest{ID: created.ID, Confirmation: "machine"}); err != nil {
		t.Fatal(err)
	}
	if provider.startCount != 0 || provider.deleteWorkspaceCount != 1 {
		t.Fatalf("starts=%d PVC deletes=%d", provider.startCount, provider.deleteWorkspaceCount)
	}
}

func TestRestoreFencesConcurrentPurge(t *testing.T) {
	service, _, provider, owner, created := deletedLifecycleFixture(t)
	service.provider = &interleavedLifecycleProvider{personalFakeProvider: provider, onStart: func() {
		if err := service.Purge(t.Context(), owner, PurgeRequest{ID: created.ID, Confirmation: "machine"}); !errors.Is(err, ErrBusy) {
			t.Fatalf("purge while restore is active: %v", err)
		}
	}}
	if _, err := service.Restore(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	if provider.deleteWorkspaceCount != 0 || !provider.status.Ready {
		t.Fatal("restored workspace was deleted or stopped")
	}
}

func TestPurgeClaimConflictHasNoPhysicalSideEffects(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	repository.saveConflictsRemaining = 1
	if err := service.Purge(t.Context(), owner, PurgeRequest{ID: created.ID, Confirmation: "machine"}); !errors.Is(err, ErrPersonalEnvironmentRevisionConflict) {
		t.Fatal(err)
	}
	if provider.deleteCount != 0 || provider.deleteWorkspaceCount != 0 {
		t.Fatal("CAS conflict was detected after deleting runtime or PVC")
	}
}

func TestInterruptedPurgeRemainsIrreversibleAndReconciles(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	stored.ObservedState = statusPurging
	if _, err := repository.SavePersonalEnvironment(t.Context(), stored, stored.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Restore(t.Context(), owner, created.ID); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if err := service.ReconcilePurges(t.Context()); err != nil {
		t.Fatal(err)
	}
	if provider.deleteWorkspaceCount != 1 {
		t.Fatal("purge intent did not resume before the grace period expired")
	}
}

func TestRestoreCompensationFailureKeepsAccountedRecoveryIntent(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	// 启动结果未知且停止失败时不能清掉恢复意图；下一轮由相同意图接续。
	provider.startErr = errors.New("start result unknown")
	service.provider = &interleavedLifecycleProvider{personalFakeProvider: provider, stopErr: errors.New("stop unavailable")}
	if _, err := service.Restore(t.Context(), owner, created.ID); err == nil {
		t.Fatal("expected failed restoration")
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.DeletedAt == nil || stored.ObservedState != statusRestoring {
		t.Fatal("lost restoration intent")
	}
	allocations, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || len(allocations) != 1 {
		t.Fatalf("pending restoration dropped resource accounting: %+v %v", allocations, err)
	}
	service.provider = provider
	if err := service.ReconcilePurges(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, _ = repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.DeletedAt != nil || !provider.status.Ready {
		t.Fatal("interrupted restoration did not converge")
	}
}

func TestPostgresLifecycleLockIsSharedAcrossInstancesAndReleased(t *testing.T) {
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
	first, second := NewPostgresRepository(pool), NewPostgresRepository(pool)
	if _, err := pool.Exec(t.Context(), "CREATE SEQUENCE personal_environment_lifecycle_version"); err != nil {
		t.Fatal(err)
	}
	called := false
	err = first.WithLifecycleLock(t.Context(), "owner", func() error {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, queryErr := pool.Exec(ctx, "SELECT 1"); queryErr != nil {
			t.Fatalf("lifecycle lock exhausted the query pool: %v", queryErr)
		}
		if nested := second.WithLifecycleLock(t.Context(), "owner", func() error { called = true; return nil }); !errors.Is(nested, ErrBusy) {
			t.Fatalf("second instance acquired the same lock: %v", nested)
		}
		return second.WithLifecycleLock(t.Context(), "other-owner", func() error { return nil })
	})
	if err != nil || called {
		t.Fatalf("lock result=%v called=%t", err, called)
	}
	if err = second.WithLifecycleLock(t.Context(), "owner", func() error { called = true; return nil }); err != nil || !called {
		t.Fatal("lock was not released after callback")
	}
}

type recoveryFaultRepository struct {
	*memoryPersonalEnvironmentRepository
	failFinalRestore, failPurge bool
}

func (r *recoveryFaultRepository) SavePersonalEnvironment(ctx context.Context, record PersonalEnvironment, revision uint64) (PersonalEnvironment, error) {
	if r.failFinalRestore && record.DeletedAt == nil && record.ObservedState == StatusStarting {
		return PersonalEnvironment{}, errors.New("final restoration write unavailable")
	}
	return r.memoryPersonalEnvironmentRepository.SavePersonalEnvironment(ctx, record, revision)
}

func (r *recoveryFaultRepository) PurgePersonalEnvironment(ctx context.Context, userID, id string, revision uint64) error {
	if r.failPurge {
		return errors.New("final purge write unavailable")
	}
	return r.memoryPersonalEnvironmentRepository.PurgePersonalEnvironment(ctx, userID, id, revision)
}

func TestRestoreFinalWriteFailureResumesDurableIntent(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	fault := &recoveryFaultRepository{memoryPersonalEnvironmentRepository: repository, failFinalRestore: true}
	service.repository = fault
	if _, err := service.Restore(t.Context(), owner, created.ID); err == nil {
		t.Fatal("expected final write failure")
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.ObservedState != statusRestoring || stored.DeletedAt == nil || !provider.status.Ready {
		t.Fatal("final write failure lost the recoverable intent or stopped a restored runtime")
	}
	fault.failFinalRestore = false
	if err := service.ReconcilePurges(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, _ = repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.DeletedAt != nil {
		t.Fatal("restoration did not converge after the database recovered")
	}
}

func TestInterruptedPurgeAtEachExternalBoundaryResumesSafely(t *testing.T) {
	for _, boundary := range []string{"runtime", "ledger", "workspace", "record"} {
		t.Run(boundary, func(t *testing.T) {
			service, repository, provider, owner, created := deletedLifecycleFixture(t)
			stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
			handle, _ := decodeHandle(stored.Handle)
			handle.ProviderInstanceID = "pool-a"
			encoded, err := json.Marshal(handle)
			if err != nil {
				t.Fatal(err)
			}
			stored.Handle = string(encoded)
			repository.values[owner.SubjectID] = stored
			wrapper := &interleavedLifecycleProvider{personalFakeProvider: provider}
			fault := &recoveryFaultRepository{memoryPersonalEnvironmentRepository: repository}
			service.provider, service.workspaces, service.repository = wrapper, wrapper, fault
			switch boundary {
			case "runtime":
				wrapper.deleteErr = errors.New("runtime deletion failed")
			case "ledger":
				service.releaseResources = func(context.Context, string, string) error { return errors.New("ledger unavailable") }
			case "workspace":
				wrapper.workspaceDeleteErr = errors.New("PVC deletion failed")
			case "record":
				fault.failPurge = true
			}
			if err = service.Purge(t.Context(), owner, PurgeRequest{ID: created.ID, Confirmation: "machine"}); err == nil {
				t.Fatal("expected interruption")
			}
			stored, _ = repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
			if stored.ObservedState != statusPurging {
				t.Fatal("partial deletion lost its irreversible intent")
			}
			if _, err = service.Restore(t.Context(), owner, created.ID); !errors.Is(err, ErrBusy) {
				t.Fatal("partial deletion allowed restoration")
			}
			wrapper.deleteErr, wrapper.workspaceDeleteErr, service.releaseResources, fault.failPurge = nil, nil, nil, false
			if err = service.ReconcilePurges(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err = repository.GetPersonalEnvironment(t.Context(), owner.SubjectID); !errors.Is(err, ErrPersonalEnvironmentNotFound) {
				t.Fatal("purge did not converge")
			}
		})
	}
}

func TestRestoreAuthorizationExpiryAndClaimConflictHaveNoStartSideEffects(t *testing.T) {
	service, repository, provider, owner, created := deletedLifecycleFixture(t)
	if _, err := service.Restore(t.Context(), identity.Principal{}, created.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err := service.Purge(t.Context(), identity.Principal{}, PurgeRequest{ID: created.ID}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := service.Restore(t.Context(), owner, "other-environment"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	repository.saveConflictsRemaining = 1
	if _, err := service.Restore(t.Context(), owner, created.ID); !errors.Is(err, ErrPersonalEnvironmentRevisionConflict) {
		t.Fatal(err)
	}
	stored := repository.values[owner.SubjectID]
	expired := service.now().Add(-time.Second)
	stored.PurgeAfter = &expired
	repository.values[owner.SubjectID] = stored
	if _, err := service.Restore(t.Context(), owner, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if provider.startCount != 0 {
		t.Fatal("rejected restoration started the runtime")
	}
}
