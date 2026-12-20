package developmentenvironment

import (
	"context"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// Provider readiness 和托管服务健康不一定落在环境记录中，原来仅监听PG会漏掉这些变化。
func TestStateObserverIncludesProviderReadinessAndManagedHealth(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 2}}
	service := newPersonalServiceWithProber(t, repository, provider, &now, &fakeManagedServiceProber{})
	if _, err := service.Create(t.Context(), iam.Principal{SubjectID: "user-a"}, CreateRequest{Name: "machine", Size: "standard"}); err != nil {
		t.Fatal(err)
	}
	var observed []Environment
	if err := service.SetStateObserver(func(_ context.Context, value Environment) error {
		observed = append(observed, value)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.ReconcileManagedServiceHealth(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(observed) != 1 || !observed[0].Ready || observed[0].Generation != 2 || observed[0].ManagedServices[0].Health.State != ManagedServiceHealthHealthy {
		t.Fatalf("missing readiness/health: %+v", observed)
	}
	provider.status.Ready, provider.status.Phase = false, sandbox.PhasePending
	if err := service.ReconcileManagedServiceHealth(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(observed) != 2 || observed[1].Ready || observed[1].Status != string(sandbox.PhasePending) {
		t.Fatalf("provider transition was skipped: %+v", observed)
	}
	provider.getErr = errors.New("provider disconnected")
	if err := service.ReconcileManagedServiceHealth(t.Context()); !errors.Is(err, provider.getErr) {
		t.Fatalf("provider error hidden: %v", err)
	}
	if len(observed) != 3 || observed[2].Ready {
		t.Fatal("provider failure did not revoke readiness")
	}
}

func TestStateObserverFailureRemainsVisibleToReconciler(t *testing.T) {
	now := time.Now()
	service := newPersonalServiceWithProber(t, newMemoryPersonalEnvironmentRepository(), &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}, &now, &fakeManagedServiceProber{})
	if _, err := service.Create(t.Context(), iam.Principal{SubjectID: "user-a"}, CreateRequest{Name: "machine", Size: "standard"}); err != nil {
		t.Fatal(err)
	}
	unavailable := errors.New("notification projection unavailable")
	observer := func(context.Context, Environment) error { return unavailable }
	if service.SetStateObserver(nil) == nil || service.SetStateObserver(observer) != nil || service.SetStateObserver(observer) == nil {
		t.Fatal("observer binding must reject nil and repeated registration")
	}
	if err := service.ReconcileManagedServiceHealth(t.Context()); !errors.Is(err, unavailable) {
		t.Fatalf("projection failure hidden: %v", err)
	}
}

// 运行态已不可用时，通知摘要不能继续沿用 Provider 的 Ready=true。
func TestStateObserverPublishesUnavailableLifecycleStates(t *testing.T) {
	cases := []struct {
		name, want string
		mutate     func(*PersonalEnvironment, time.Time)
		wantError  bool
	}{
		{"stopped", StatusStopped, func(r *PersonalEnvironment, _ time.Time) { r.DesiredState = DesiredStopped }, false},
		{"deleted", StatusDeleted, func(r *PersonalEnvironment, now time.Time) { r.DeletedAt = &now }, false},
		{"broken_handle", StatusRecoveryFailed, func(r *PersonalEnvironment, _ time.Time) { r.Handle = "{" }, true},
		{"upgrading", StatusUpgrading, func(r *PersonalEnvironment, _ time.Time) { r.ObservedState = StatusUpgrading }, false},
		{"recovery_failed", StatusRecoveryFailed, func(r *PersonalEnvironment, _ time.Time) { r.ObservedState = StatusRecoveryFailed }, false},
		{"legacy_unrecoverable", StatusLegacyUnrecoverable, func(r *PersonalEnvironment, _ time.Time) { r.ObservedState = StatusLegacyUnrecoverable }, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			now := time.Now()
			repository := newMemoryPersonalEnvironmentRepository()
			provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
			service := newPersonalServiceWithProber(t, repository, provider, &now, &fakeManagedServiceProber{})
			if _, err := service.Create(t.Context(), iam.Principal{SubjectID: "user-a"}, CreateRequest{Name: "machine", Size: "standard"}); err != nil {
				t.Fatal(err)
			}
			record := repository.values["user-a"]
			test.mutate(&record, now)
			repository.values["user-a"] = record
			var observed []Environment
			if err := service.SetStateObserver(func(_ context.Context, value Environment) error {
				observed = append(observed, value)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := service.ReconcileManagedServiceHealth(t.Context()); (err != nil) != test.wantError {
				t.Fatalf("reconcile error = %v", err)
			}
			if len(observed) != 1 || observed[0].Ready || observed[0].Status != test.want {
				t.Fatalf("unavailable state missing or ready: %+v", observed)
			}
		})
	}
}
