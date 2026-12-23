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

func TestDevelopmentReservationUsesRequestsAndRetriesFailedLedger(t *testing.T) {
	now := time.Date(2026, time.October, 1, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
	ledger := newReservationLedger()
	service := newReservedPersonalService(t, repository, provider, &now, ledger)
	principal := identity.Principal{SubjectID: "user-a"}

	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if provider.createCount != 1 || provider.created.Resources.Requests["cpu"] != "500m" || provider.created.Resources.Limits["cpu"] != "4000m" || ledger.cpu[created.ID] != 500 || ledger.memory[created.ID] != 512 {
		t.Fatalf("create reservation cpu=%v memory=%v spec=%#v creates=%d", ledger.cpu, ledger.memory, provider.created.Resources, provider.createCount)
	}
	active, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || len(active) != 1 || active[0].Unattributed || active[0].CPUMillis != 500 || active[0].ProviderInstanceID != "fusion-agent-sandbox-local" {
		t.Fatalf("active after create = %#v, %v", active, err)
	}

	ledger.fail = errors.New("ledger down")
	if _, err = service.Stop(t.Context(), principal, created.ID); err == nil {
		t.Fatal("stop succeeded while release failed")
	}
	stored, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.DesiredState != DesiredStopped || stored.ObservedState != StatusStopping || ledger.released[created.ID] {
		t.Fatalf("failed release stored=%#v released=%v err=%v", stored, ledger.released, err)
	}
	ledger.fail = nil
	stopped, err := service.Stop(t.Context(), principal, created.ID)
	if err != nil || stopped.DesiredState != DesiredStopped || !ledger.released[created.ID] || provider.stopCount != 2 {
		t.Fatalf("retried stop = %#v releases=%v stops=%d err=%v", stopped, ledger.released, provider.stopCount, err)
	}
	active, err = service.ActiveResourceAllocations(t.Context())
	if err != nil || len(active) != 0 {
		t.Fatalf("stopped environment still occupies capacity: %#v, %v", active, err)
	}

	provider.startErr = errors.New("runtime unavailable")
	if _, err = service.Start(t.Context(), principal, created.ID); err == nil {
		t.Fatal("start succeeded")
	}
	stored, err = repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != StatusStarting || ledger.cpu[created.ID] != 500 {
		t.Fatalf("failed start stored=%#v ledger=%#v err=%v", stored, ledger, err)
	}
	active, err = service.ActiveResourceAllocations(t.Context())
	if err != nil || len(active) != 1 {
		t.Fatalf("unknown start lost capacity: %#v, %v", active, err)
	}
	ledger.released[created.ID] = false
	ledger.fail = errors.New("ledger down")
	if _, err = service.Start(t.Context(), principal, created.ID); err == nil {
		t.Fatal("start reservation succeeded")
	}
	stored, err = repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != StatusStarting || stored.DesiredState != DesiredRunning {
		t.Fatalf("reservation failure stored=%#v err=%v", stored, err)
	}
	ledger.fail = nil
	started, err := service.Start(t.Context(), principal, created.ID)
	if err != nil || started.Status == StatusRecoveryFailed || ledger.cpu[created.ID] != 500 {
		t.Fatalf("retried start = %#v cpu=%v err=%v", started, ledger.cpu[created.ID], err)
	}
}

func TestDevelopmentReservationFailureDoesNotCreateAnotherSandbox(t *testing.T) {
	now := time.Date(2026, time.October, 1, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	ledger := newReservationLedger()
	ledger.fail = errors.New("ledger down")
	service := newReservedPersonalService(t, repository, provider, &now, ledger)
	principal := identity.Principal{SubjectID: "user-a"}
	if _, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"}); err == nil {
		t.Fatal("create succeeded without a ledger")
	}
	stored, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != statusReservationPending || provider.createCount != 1 || stored.CPUMillis != 500 {
		t.Fatalf("pending record = %#v creates=%d err=%v", stored, provider.createCount, err)
	}
	provider.getErr = errors.New("runtime not observed")
	visible, err := service.Get(t.Context(), principal)
	if err != nil || visible.Status != StatusCreating {
		t.Fatalf("pending environment = %#v, %v", visible, err)
	}
	provider.getErr = nil
	active, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || len(active) != 1 || active[0].CPUMillis != 500 {
		t.Fatalf("pending allocation = %#v, %v", active, err)
	}
	ledger.fail = nil
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil || provider.createCount != 1 || ledger.cpu[created.ID] != 500 {
		t.Fatalf("retried reservation = %#v creates=%d cpu=%v err=%v", created, provider.createCount, ledger.cpu[created.ID], err)
	}
}

func TestDevelopmentRestoreKeepsDeletedRowWhenReservationFails(t *testing.T) {
	now := time.Date(2026, time.October, 1, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
	ledger := newReservationLedger()
	service := newReservedPersonalService(t, repository, provider, &now, ledger)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Stop(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Delete(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	ledger.fail = errors.New("ledger down")
	if _, err = service.Restore(t.Context(), principal, created.ID); err == nil {
		t.Fatal("restore succeeded without a ledger")
	}
	stored, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.DeletedAt == nil || provider.startCount != 0 || provider.status.Ready {
		t.Fatalf("restore reservation stored=%#v starts=%d err=%v", stored, provider.startCount, err)
	}
	ledger.fail = nil
	restored, err := service.Restore(t.Context(), principal, created.ID)
	if err != nil || restored.DesiredState != DesiredRunning || ledger.cpu[created.ID] != 500 || provider.startCount != 1 {
		t.Fatalf("retried restore = %#v cpu=%v starts=%d err=%v", restored, ledger.cpu[created.ID], provider.startCount, err)
	}
}

func newReservedPersonalService(t *testing.T, repository PersonalEnvironmentRepository, provider *personalFakeProvider, now *time.Time, ledger *reservationLedger) *Service {
	t.Helper()
	image := "registry.example/development-environment@sha256:" + strings.Repeat("a", 64)
	service, err := New(Config{
		Provider: provider, EnvironmentRepository: repository, InstallationID: "fusion-local", Image: image,
		MountedInstanceID: "fusion-agent-sandbox-local", RuntimeActivity: fixedIdleActivity{lastActivity: *now}, Now: func() time.Time { return *now },
		ResolveDevelopment: func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
			return sandboxsettings.DevelopmentSelection{
				Revision: 4, DefaultClusterID: "fusion-agent-sandbox-local", ManagedServices: sandboxsettings.DefaultManagedServices(),
				Image:     sandboxsettings.ImageTemplate{ID: "dev", Name: "开发", OperatingSystem: "linux", Image: image},
				Resources: sandboxsettings.ResourceTemplate{ID: "standard", Name: "标准", CPURequestMillis: 500, MemoryRequestMiB: 512, CPULimitMillis: 4000, MemoryLimitMiB: 8192},
			}, nil
		},
		ReserveResources: ledger.reserve, ReleaseResources: ledger.release,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

type reservationLedger struct {
	mu       sync.Mutex
	fail     error
	cpu      map[string]int64
	memory   map[string]int64
	released map[string]bool
}

func newReservationLedger() *reservationLedger {
	return &reservationLedger{cpu: map[string]int64{}, memory: map[string]int64{}, released: map[string]bool{}}
}

func (ledger *reservationLedger) reserve(_ context.Context, instanceID, identity string, cpu, memory int64) error {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.fail != nil {
		return ledger.fail
	}
	if instanceID != "fusion-agent-sandbox-local" {
		return errors.New("unexpected instance")
	}
	ledger.cpu[identity] = cpu
	ledger.memory[identity] = memory
	ledger.released[identity] = false
	return nil
}

func (ledger *reservationLedger) release(_ context.Context, instanceID, identity string) error {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.fail != nil {
		return ledger.fail
	}
	if instanceID != "fusion-agent-sandbox-local" {
		return errors.New("unexpected instance")
	}
	ledger.released[identity] = true
	ledger.cpu[identity] = 0
	return nil
}
