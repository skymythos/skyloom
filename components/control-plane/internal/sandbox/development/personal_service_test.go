package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPersonalEnvironmentCreateIsUserScopedAndPersistsPVCIdentity(t *testing.T) {
	now := time.Date(2026, time.September, 3, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}

	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard", IdleTimeoutMinutes: intPointer(60)})
	if err != nil {
		t.Fatal(err)
	}
	if created.OwnerID != "user-a" || created.WorkspaceReference == "" || created.StorageGiB != 50 || created.IdleTimeoutMinutes == nil || *created.IdleTimeoutMinutes != 60 {
		t.Fatalf("created = %#v", created)
	}
	if provider.created.OwnerID != "user-a" || provider.created.WorkspaceID != "" || provider.created.PersistentWorkspace == nil || provider.created.PersistentWorkspace.Reference != created.WorkspaceReference {
		t.Fatalf("sandbox spec = %#v", provider.created)
	}
	if network := provider.created.Bootstrap.Network; network.EgressPolicy != sandbox.EgressAllowAll || len(network.AllowedHosts) != 0 {
		t.Fatal("personal environment still requires a Control Plane egress proxy")
	}
	if !hasRuntimeEnvironment(provider.created.Bootstrap.Runtime.Env, "FUSION_RUNTIME_GENERATION", "1") {
		t.Fatal("personal Agent session runtime is missing its authoritative generation")
	}
	if !hasRuntimeEnvironment(provider.created.Bootstrap.Runtime.Env, "FUSION_WORKSPACE_API_PORT", "8081") || !hasRuntimeEnvironment(provider.created.Bootstrap.Runtime.Env, "FUSION_TERMINAL_PORT", "17681") {
		t.Fatalf("managed service runtime environment = %#v", provider.created.Bootstrap.Runtime.Env)
	}
	if got := provider.created.Bootstrap.AccessPorts; len(got) != 2 || got[0].Name != "workspace-api" || got[0].Port != 8081 || got[0].Exposure != sandbox.AccessInternal {
		t.Fatalf("development environment access ports = %#v", got)
	}
	if got := created.ManagedServices; len(got) != 2 || got[0].ID != "workspace-api" || got[0].Port != 8081 || got[0].Health.State != ManagedServiceHealthUnknown || got[1].ID != "terminal" {
		t.Fatalf("managed services = %#v", got)
	}
	if provider.ensureCount != 1 || provider.workspace.Reference != created.WorkspaceReference {
		t.Fatalf("persistent workspace = %#v, ensure count = %d", provider.workspace, provider.ensureCount)
	}
	if _, err = service.Create(t.Context(), principal, CreateRequest{Name: "second", IdleTimeoutMinutes: intPointer(60)}); !errors.Is(err, ErrLimit) {
		t.Fatalf("second create error = %v", err)
	}
	foreign, err := service.List(t.Context(), identity.Principal{SubjectID: "user-b"})
	if err != nil || len(foreign) != 0 {
		t.Fatalf("foreign list = %#v, %v", foreign, err)
	}
}

func TestPersonalEnvironmentArtifactConfigurationUsesSecretLeaseAndPersistsOnlySelection(t *testing.T) {
	now := time.Date(2026, time.September, 9, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	broker := sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })
	var gotWorkspace, gotUseID string
	resolveCalls := 0
	service, err := New(Config{
		Provider: provider, EnvironmentRepository: repository, SecretLeases: broker,
		InstallationID: "fusion-local", Image: "registry.example/development-environment@sha256:" + strings.Repeat("a", 64), Now: func() time.Time { return now },
		ResolveArtifactConfiguration: func(_ context.Context, principal identity.Principal, workspaceID, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
			resolveCalls++
			if principal.SubjectID != "user-a" || selection.EnvironmentID != "default" {
				t.Fatalf("resolver authorization input = %#v %#v", principal, selection)
			}
			gotWorkspace, gotUseID = workspaceID, useID
			return artifactruntime.Payload{EnvironmentID: selection.EnvironmentID, Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], SnapshotID: "snapshot-mcp", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{"mcpServers":{"private":{"url":"https://mcp.example/v1","headers":{"Authorization":"Bearer never-persist"}}}}`)}}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	selection := &artifactruntime.Selection{Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "mcp-a", Version: "1.0.0", TemplateVersion: "v1"}}}
	created, err := service.Create(t.Context(), identity.Principal{SubjectID: "user-a"}, CreateRequest{Name: "my-machine", ConfigurationWorkspaceID: "workspace-authorized", ArtifactConfiguration: selection})
	if err != nil {
		t.Fatal(err)
	}
	if selection.EnvironmentID != "" {
		t.Fatal("Create mutated caller environment selection")
	}
	if gotWorkspace != "workspace-authorized" || gotUseID != "personal-env:"+created.ID {
		t.Fatalf("resolver locator/use = %q/%q", gotWorkspace, gotUseID)
	}
	if hasRuntimeEnvironment(provider.created.Bootstrap.Runtime.Env, artifactruntime.SecretEnvironment, "") {
		t.Fatalf("artifact configuration was placed in ordinary runtime env: %#v", provider.created.Bootstrap.Runtime.Env)
	}
	var lease *sandbox.SecretLeaseRef
	for index := range provider.created.Bootstrap.SecretLeases {
		candidate := &provider.created.Bootstrap.SecretLeases[index]
		if len(candidate.Bindings) == 1 && candidate.Bindings[0] == artifactruntime.SecretEnvironment {
			lease = candidate
			break
		}
	}
	if lease == nil {
		t.Fatalf("artifact configuration secret lease = %#v", provider.created.Bootstrap.SecretLeases)
	}
	stored, err := repository.GetPersonalEnvironment(t.Context(), "user-a")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored.ArtifactConfigurationJSON), "never-persist") || !strings.Contains(string(stored.ArtifactConfigurationJSON), `"environmentId":"default"`) {
		t.Fatalf("persisted artifact selection = %s", stored.ArtifactConfigurationJSON)
	}
	material, err := broker.Exchange(t.Context(), *lease, lease.Audience)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := artifactruntime.Decode(material[artifactruntime.SecretEnvironment])
	if err != nil || !strings.Contains(string(payload.Configurations[0].Content), "never-persist") {
		t.Fatalf("leased artifact payload = %#v, %v", payload, err)
	}
	if _, err = service.Delete(t.Context(), identity.Principal{SubjectID: "user-a"}, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Restore(t.Context(), identity.Principal{SubjectID: "user-a"}, created.ID); err != nil {
		t.Fatal(err)
	}
	if gotUseID != "personal-env:"+created.ID || resolveCalls != 1 {
		t.Fatalf("restore re-resolved or changed frozen artifact configuration use: calls=%d use=%q", resolveCalls, gotUseID)
	}
}

func TestPersonalEnvironmentRejectsUnsupportedArtifactConfigurationBeforeSandboxCreate(t *testing.T) {
	now := time.Date(2026, time.September, 9, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service, err := New(Config{
		Provider: provider, EnvironmentRepository: repository, SecretLeases: sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now }),
		InstallationID: "fusion-local", Image: "registry.example/development-environment@sha256:" + strings.Repeat("a", 64), Now: func() time.Time { return now },
		ResolveArtifactConfiguration: func(_ context.Context, _ identity.Principal, _ string, _ string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
			return artifactruntime.Payload{EnvironmentID: selection.EnvironmentID, Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], SnapshotID: "snapshot-mcp", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{"mcpServers":{"broken":{"url":"http://insecure.example"}}`)}}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Create(t.Context(), identity.Principal{SubjectID: "user-a"}, CreateRequest{Name: "my-machine", ArtifactConfiguration: &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "mcp-a", Version: "1.0.0", TemplateVersion: "v1"}}}})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsupported artifact configuration error = %v", err)
	}
	if provider.created.SandboxID != "" {
		t.Fatalf("unsupported artifact configuration reached Sandbox.Create: %#v", provider.created)
	}
	if _, getErr := repository.GetPersonalEnvironment(t.Context(), "user-a"); !errors.Is(getErr, ErrPersonalEnvironmentNotFound) {
		t.Fatalf("unsupported artifact configuration persisted environment: %v", getErr)
	}
}

func TestConversationWorkspaceEndpointUsesReadyOwnedRuntime(t *testing.T) {
	now := time.Date(2026, time.September, 3, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 4}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	if _, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine"}); err != nil {
		t.Fatal(err)
	}

	before, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		baseURL, generation, err := service.ConversationWorkspaceEndpoint(t.Context(), principal)
		if err != nil || baseURL != "http://10.0.0.8:8081" || generation != 4 {
			t.Fatalf("endpoint=%q generation=%d err=%v", baseURL, generation, err)
		}
	}
	after, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || after.Revision != before.Revision || !after.LastActivityAt.Equal(before.LastActivityAt) {
		t.Fatal("reading runtime renewed idle time or mutated lifecycle")
	}
	if _, _, err = service.ConversationWorkspaceEndpoint(t.Context(), identity.Principal{SubjectID: "user-b"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign endpoint err=%v", err)
	}
	provider.status.Ready = false
	if _, _, err = service.ConversationWorkspaceEndpoint(t.Context(), principal); !errors.Is(err, ErrLifecycle) {
		t.Fatalf("stopped endpoint err=%v", err)
	}
	after, err = repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || after.Revision != before.Revision {
		t.Fatal("failed read mutated lifecycle")
	}

}

func TestManagedServiceHealthIsIndependentFromEnvironmentLifecycle(t *testing.T) {
	now := time.Date(2026, time.September, 5, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 4}}
	prober := &fakeManagedServiceProber{
		failures:      map[string]error{"terminal": errors.New("websocket unavailable")},
		expectedHosts: map[string]string{"workspace-api": "10.0.0.8", "terminal": "10.0.0.8"},
		expectedPorts: map[string]int32{"workspace-api": 8081, "terminal": 17681},
	}
	service := newPersonalServiceWithProber(t, repository, provider, &now, prober)
	principal := identity.Principal{SubjectID: "user-a"}
	if _, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := service.ReconcileManagedServiceHealth(t.Context()); err != nil {
			t.Fatal(err)
		}
		now = now.Add(15 * time.Second)
	}
	observed, err := service.Get(t.Context(), principal)
	if err != nil || !observed.Ready || observed.Status != string(sandbox.PhaseRunning) {
		t.Fatalf("environment lifecycle = %#v, %v", observed, err)
	}
	if got := observed.ManagedServices; len(got) != 2 || got[0].Health.State != ManagedServiceHealthHealthy || got[1].Health.State != ManagedServiceHealthUnhealthy || got[1].Health.Code != "probe_failed" {
		t.Fatalf("managed service health = %#v", got)
	}
	delete(prober.failures, "terminal")
	if _, err := service.RecheckManagedServices(t.Context(), principal, observed.ID); err != nil {
		t.Fatal(err)
	}
	recovered, err := service.Get(t.Context(), principal)
	if err != nil || recovered.ManagedServices[1].Health.State != ManagedServiceHealthHealthy {
		t.Fatalf("recovered health = %#v, %v", recovered.ManagedServices, err)
	}
	if _, err = service.RecheckManagedServices(t.Context(), identity.Principal{SubjectID: "user-b"}, observed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign health recheck error = %v", err)
	}
}

func TestStopStartAndIdleSuspendReusePersistentWorkspace(t *testing.T) {
	now := time.Date(2026, time.September, 3, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", IdleTimeoutMinutes: intPointer(15)})
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(16 * time.Minute)
	if err = service.ReconcileIdle(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopped, err := service.Get(t.Context(), principal)
	if err != nil || stopped.DesiredState != DesiredStopped || provider.stopCount != 1 || provider.deleteWorkspaceCount != 0 {
		t.Fatalf("idle stopped = %#v, provider = %#v, error = %v", stopped, provider, err)
	}
	started, err := service.Start(t.Context(), principal, created.ID)
	if err != nil || started.DesiredState != DesiredRunning || provider.startCount != 1 || provider.workspace.Reference != created.WorkspaceReference {
		t.Fatalf("started = %#v, provider = %#v, error = %v", started, provider, err)
	}

	service.runtimeActivity = runtimeActivityFunc(func(context.Context, Environment) (RuntimeActivity, error) {
		return RuntimeActivity{Active: true, LastActivityAt: now}, nil
	})
	now = now.Add(time.Hour)
	if err = service.ReconcileIdle(t.Context()); err != nil || provider.stopCount != 1 {
		t.Fatalf("active runtime was suspended: count=%d err=%v", provider.stopCount, err)
	}
	completedAt := now
	service.runtimeActivity = runtimeActivityFunc(func(context.Context, Environment) (RuntimeActivity, error) {
		return RuntimeActivity{LastActivityAt: completedAt}, nil
	})
	now = now.Add(16 * time.Minute)
	if err = service.ReconcileIdle(t.Context()); err != nil || provider.stopCount != 2 {
		t.Fatalf("completed runtime did not idle: count=%d err=%v", provider.stopCount, err)
	}

}

func TestReconcileObservedStatePersistsReadyRuntime(t *testing.T) {
	now := time.Date(2026, time.September, 8, 2, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Stop(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != StatusStarting {
		t.Fatalf("before reconciliation = %#v, %v", stored, err)
	}

	provider.status.Ready = false
	provider.startPending = true
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err = repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != StatusStarting {
		t.Fatalf("not-ready reconciliation = %#v, %v", stored, err)
	}

	provider.status.Ready = true
	provider.startPending = false
	repository.saveConflictsRemaining = 1
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err = repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != StatusStarting {
		t.Fatalf("conflicted reconciliation = %#v, %v", stored, err)
	}
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err = repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil || stored.ObservedState != string(sandbox.PhaseRunning) {
		t.Fatalf("after reconciliation = %#v, %v", stored, err)
	}
}

func TestCreateIdlePolicySurvivesServiceRestart(t *testing.T) {
	for _, never := range []bool{false, true} {
		t.Run(map[bool]string{false: "default", true: "never"}[never], func(t *testing.T) {
			now := time.Date(2026, time.September, 12, 0, 0, 0, 0, time.UTC)
			repository := newMemoryPersonalEnvironmentRepository()
			provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8"}}
			service := newPersonalService(t, repository, provider, &now)
			principal := identity.Principal{SubjectID: "user-a"}
			created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", NeverStop: never})
			if err != nil {
				t.Fatal(err)
			}
			service = newPersonalService(t, repository, provider, &now)
			now = now.Add(48 * time.Hour)
			if err := service.ReconcileIdle(t.Context()); err != nil {
				t.Fatal(err)
			}
			got, err := service.Get(t.Context(), principal)
			if err != nil || got.WorkspaceReference != created.WorkspaceReference {
				t.Fatalf("reloaded environment = %#v, %v", got, err)
			}
			if never {
				if got.IdleTimeoutMinutes != nil || got.DesiredState != DesiredRunning || provider.stopCount != 0 {
					t.Fatalf("never policy changed after restart: %#v, stops=%d", got, provider.stopCount)
				}
			} else if got.IdleTimeoutMinutes == nil || *got.IdleTimeoutMinutes != 60 || got.DesiredState != DesiredStopped || provider.stopCount != 1 {
				t.Fatalf("default policy did not stop after idle: %#v, stops=%d", got, provider.stopCount)
			}
		})
	}
}

func TestNeverStopAndRecoveryFailureAreFailClosed(t *testing.T) {
	now := time.Date(2026, time.September, 3, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", IdleTimeoutMinutes: intPointer(60)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SetIdlePolicy(t.Context(), principal, created.ID, nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	if err = service.ReconcileIdle(t.Context()); err != nil || provider.stopCount != 0 {
		t.Fatalf("never stop reconciler = %v, count=%d", err, provider.stopCount)
	}
	if _, err = service.Stop(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	provider.workspaceStatus.Identity = "replacement-pvc-uid"
	if _, err = service.Start(t.Context(), principal, created.ID); err == nil {
		t.Fatal("start succeeded with a same-name replacement PVC")
	}
	failed, _ := service.Get(t.Context(), principal)
	if failed.Status != StatusRecoveryFailed || provider.ensureCount != 1 {
		t.Fatalf("recovery state = %#v, ensure count = %d", failed, provider.ensureCount)
	}
}

func TestIdlePolicyHonorsAdministratorBounds(t *testing.T) {
	now := time.Date(2026, time.September, 3, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service, err := New(Config{Provider: provider, EnvironmentRepository: repository, InstallationID: "fusion-local", Image: "registry.example/development-environment@sha256:" + strings.Repeat("a", 64), DefaultIdleTimeoutMinutes: 120, MinimumIdleTimeoutMinutes: 30, MaximumIdleTimeoutMinutes: 480, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(t.Context(), identity.Principal{SubjectID: "user-a"}, CreateRequest{Name: "my-machine"})
	if err != nil || created.IdleTimeoutMinutes == nil || *created.IdleTimeoutMinutes != 120 {
		t.Fatalf("configured default = %#v, %v", created.IdleTimeoutMinutes, err)
	}
	if _, err = service.SetIdlePolicy(t.Context(), identity.Principal{SubjectID: "user-a"}, created.ID, intPointer(15)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("below administrator minimum error = %v", err)
	}
	if _, err = service.SetIdlePolicy(t.Context(), identity.Principal{SubjectID: "user-a"}, created.ID, nil); err != nil {
		t.Fatalf("never-stop policy error = %v", err)
	}
}

func TestDeleteRestoreAndPurgeKeepRecoveryWindow(t *testing.T) {
	now := time.Date(2026, time.September, 3, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", IdleTimeoutMinutes: intPointer(60)})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := service.Delete(t.Context(), principal, created.ID)
	if err != nil || deleted.DeletedAt == nil || deleted.PurgeAfter == nil || deleted.PurgeAfter.Sub(*deleted.DeletedAt) != 7*24*time.Hour || provider.deleteWorkspaceCount != 0 {
		t.Fatalf("deleted = %#v, provider = %#v, error = %v", deleted, provider, err)
	}
	if _, err = service.Create(t.Context(), principal, CreateRequest{Name: "replacement", IdleTimeoutMinutes: intPointer(60)}); !errors.Is(err, ErrLimit) {
		t.Fatalf("create during recovery error = %v", err)
	}
	restored, err := service.Restore(t.Context(), principal, created.ID)
	if err != nil || restored.DeletedAt != nil || restored.WorkspaceReference != created.WorkspaceReference {
		t.Fatalf("restored = %#v, error = %v", restored, err)
	}
	if _, err = service.Delete(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	if err = service.Purge(t.Context(), principal, PurgeRequest{ID: created.ID, Confirmation: "wrong"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("weak confirmation error = %v", err)
	}
	originalUID := provider.workspaceStatus.Identity
	provider.workspaceStatus.Identity = "replacement-pvc-uid"
	if err = service.Purge(t.Context(), principal, PurgeRequest{ID: created.ID, Confirmation: "my-machine"}); err == nil || provider.deleteWorkspaceCount != 0 {
		t.Fatalf("same-name replacement PVC purge = %v, deletes = %d", err, provider.deleteWorkspaceCount)
	}
	provider.workspaceStatus.Identity = originalUID
	if err = service.Purge(t.Context(), principal, PurgeRequest{ID: created.ID, Confirmation: "my-machine"}); err != nil {
		t.Fatal(err)
	}
	if provider.deleteWorkspaceCount != 1 || provider.deleteCount != 1 {
		t.Fatalf("purge provider = %#v", provider)
	}
	if _, err = service.Get(t.Context(), principal); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after purge error = %v", err)
	}
}

func newPersonalService(t *testing.T, repository PersonalEnvironmentRepository, provider *personalFakeProvider, now *time.Time) *Service {
	return newPersonalServiceWithProber(t, repository, provider, now, nil)
}

func newPersonalServiceWithProber(t *testing.T, repository PersonalEnvironmentRepository, provider *personalFakeProvider, now *time.Time, prober ManagedServiceProber) *Service {
	t.Helper()
	service, err := New(Config{Provider: provider, EnvironmentRepository: repository, InstallationID: "fusion-local", Image: "registry.example/development-environment@sha256:" + strings.Repeat("a", 64), ManagedServiceProber: prober, RuntimeActivity: fixedIdleActivity{lastActivity: *now}, Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

type fakeManagedServiceProber struct {
	failures      map[string]error
	expectedHosts map[string]string
	expectedPorts map[string]int32
}

func (prober *fakeManagedServiceProber) Probe(_ context.Context, target ManagedServiceProbeTarget) error {
	if expected, ok := prober.expectedHosts[target.Service.ID]; ok && target.Host != expected {
		return errors.New("unexpected probe host")
	}
	if expected, ok := prober.expectedPorts[target.Service.ID]; ok && target.Port != expected {
		return errors.New("unexpected probe port")
	}
	return prober.failures[target.Service.ID]
}

func intPointer(value int) *int { return &value }

func hasRuntimeEnvironment(values []sandbox.EnvVar, name, want string) bool {
	for _, value := range values {
		if value.Name == name && value.Value == want {
			return true
		}
	}
	return false
}

type memoryPersonalEnvironmentRepository struct {
	lifecycleMu            sync.Mutex
	lifecycleVersion       uint64
	values                 map[string]PersonalEnvironment
	saveConflictsRemaining int
}

func newMemoryPersonalEnvironmentRepository() *memoryPersonalEnvironmentRepository {
	return &memoryPersonalEnvironmentRepository{values: map[string]PersonalEnvironment{}}
}
func (repository *memoryPersonalEnvironmentRepository) CreatePersonalEnvironment(_ context.Context, value PersonalEnvironment) (PersonalEnvironment, error) {
	if _, exists := repository.values[value.UserID]; exists {
		return PersonalEnvironment{}, ErrPersonalEnvironmentExists
	}
	value.Revision = 1
	repository.values[value.UserID] = value
	return value, nil
}
func (repository *memoryPersonalEnvironmentRepository) GetPersonalEnvironment(_ context.Context, userID string) (PersonalEnvironment, error) {
	value, exists := repository.values[userID]
	if !exists {
		return PersonalEnvironment{}, ErrPersonalEnvironmentNotFound
	}
	return value, nil
}
func (repository *memoryPersonalEnvironmentRepository) ListPersonalEnvironments(context.Context) ([]PersonalEnvironment, error) {
	values := make([]PersonalEnvironment, 0, len(repository.values))
	for _, value := range repository.values {
		values = append(values, value)
	}
	return values, nil
}
func (repository *memoryPersonalEnvironmentRepository) SavePersonalEnvironment(_ context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	current, exists := repository.values[value.UserID]
	if !exists {
		return PersonalEnvironment{}, ErrPersonalEnvironmentNotFound
	}
	if repository.saveConflictsRemaining > 0 {
		repository.saveConflictsRemaining--
		return PersonalEnvironment{}, ErrPersonalEnvironmentRevisionConflict
	}
	if current.Revision != expected {
		return PersonalEnvironment{}, ErrPersonalEnvironmentRevisionConflict
	}
	value.Revision = expected + 1
	repository.values[value.UserID] = value
	return value, nil
}
func (repository *memoryPersonalEnvironmentRepository) SavePersonalEnvironmentResourceUpgrade(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	return repository.SavePersonalEnvironment(ctx, value, expected)
}

func (repository *memoryPersonalEnvironmentRepository) SavePersonalEnvironmentRuntimeUpgrade(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	return repository.SavePersonalEnvironment(ctx, value, expected)
}
func (repository *memoryPersonalEnvironmentRepository) PurgePersonalEnvironment(_ context.Context, userID, id string, expected uint64) error {
	current, exists := repository.values[userID]
	if !exists {
		return ErrPersonalEnvironmentNotFound
	}
	if current.ID != id || current.Revision != expected || current.DeletedAt == nil {
		return ErrPersonalEnvironmentRevisionConflict
	}
	delete(repository.values, userID)
	return nil
}

type personalFakeProvider struct {
	created              sandbox.SandboxSpec
	handle               sandbox.Handle
	status               sandbox.Status
	workspace            sandbox.PersistentWorkspace
	workspaceStatus      sandbox.PersistentWorkspaceStatus
	ensureCount          int
	createCount          int
	startCount           int
	stopCount            int
	deleteCount          int
	deleteWorkspaceCount int
	getErr               error
	stopErr              error
	startErr             error
	startPending         bool
	upgradeImages        [][3]string
	upgradeErr           error
}

func (provider *personalFakeProvider) EnsurePersistentWorkspace(_ context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	workspace.Reference = "storage:user:" + workspace.BootstrapEnvironmentID
	provider.workspace = workspace
	provider.ensureCount++
	provider.workspaceStatus = sandbox.PersistentWorkspaceStatus{Reference: workspace.Reference, Identity: "pvc-uid-" + workspace.Reference, Ready: true, Created: true, SizeGiB: workspace.SizeGiB, StorageProfile: ""}
	return provider.workspaceStatus, nil
}
func (provider *personalFakeProvider) GetPersistentWorkspace(context.Context, string) (sandbox.PersistentWorkspaceStatus, error) {
	return provider.workspaceStatus, nil
}
func (provider *personalFakeProvider) DeletePersistentWorkspace(_ context.Context, _ string, expectedUID string) error {
	if expectedUID != provider.workspaceStatus.Identity {
		return errors.New("PVC UID mismatch")
	}
	provider.deleteWorkspaceCount++
	return nil
}
func (provider *personalFakeProvider) Create(_ context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	provider.createCount++
	provider.created = spec
	provider.handle = sandbox.Handle{ID: "fake:" + spec.SandboxID, TaskID: spec.TaskID, WorkspaceID: spec.WorkspaceID, InstallationID: spec.InstallationID, Properties: map[string]string{"sandbox": spec.SandboxID}}
	return provider.handle, nil
}
func (provider *personalFakeProvider) Get(context.Context, sandbox.Handle) (sandbox.Status, error) {
	if provider.getErr != nil {
		return sandbox.Status{}, provider.getErr
	}
	return provider.status, nil
}
func (provider *personalFakeProvider) List(context.Context) ([]sandbox.Handle, error) {
	return nil, nil
}
func (provider *personalFakeProvider) Bind(context.Context, sandbox.Handle, string, string) error {
	return nil
}
func (provider *personalFakeProvider) Delete(context.Context, sandbox.Handle) error {
	provider.deleteCount++
	return nil
}
func (provider *personalFakeProvider) Stop(context.Context, sandbox.Handle) error {
	provider.stopCount++
	if provider.stopErr != nil {
		return provider.stopErr
	}
	provider.status.Ready = false
	provider.status.ReasonCode = "suspended"
	return nil
}
func (provider *personalFakeProvider) Start(context.Context, sandbox.Handle) error {
	provider.startCount++
	if provider.startErr != nil {
		err := provider.startErr
		provider.startErr = nil
		return err
	}
	provider.status.Ready = !provider.startPending
	provider.status.ReasonCode = ""
	return nil
}
func (provider *personalFakeProvider) InspectDevelopmentRuntime(_ context.Context, _ sandbox.Handle) (sandbox.DevelopmentRuntimeImages, error) {
	return sandbox.DevelopmentRuntimeImages{RunnerImage: provider.created.Bootstrap.Runtime.Image, HomeInitImage: "registry.example/home-init@sha256:" + strings.Repeat("d", 64), ResourceUID: "sandbox-uid", ResourceVersion: "17"}, nil
}
func (provider *personalFakeProvider) UpgradeDevelopmentRuntime(_ context.Context, _ sandbox.Handle, from sandbox.DevelopmentRuntimeImages, toImage string) error {
	provider.upgradeImages = append(provider.upgradeImages, [3]string{from.RunnerImage, from.HomeInitImage, toImage})
	return provider.upgradeErr
}

func TestRuntimeUpgradeIsJournaledAndPreservesPVC(t *testing.T) {
	now := time.Date(2026, time.September, 11, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Stop(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	old, _ := repository.GetPersonalEnvironment(t.Context(), "user-a")
	newImage := "registry.example/development-environment@sha256:" + strings.Repeat("b", 64)
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 2, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: newImage}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	upgraded, err := service.UpgradeRuntime(t.Context(), principal, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), "user-a")
	if upgraded.WorkspaceReference != old.WorkspaceReference || stored.WorkspaceIdentity != old.WorkspaceIdentity || provider.deleteWorkspaceCount != 0 || stored.Image != newImage || stored.RuntimeRevision != "2" || string(stored.RuntimeUpgradeJSON) != "null" {
		t.Fatalf("upgrade result=%#v record=%#v provider=%#v", upgraded, stored, provider)
	}
}

func TestRuntimeUpgradeFailureKeepsJournalForIdempotentResume(t *testing.T) {
	now := time.Date(2026, time.September, 11, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}, upgradeErr: errors.New("ambiguous")}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, _ := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
	_, _ = service.Stop(t.Context(), principal, created.ID)
	old, _ := repository.GetPersonalEnvironment(t.Context(), "user-a")
	newImage := "registry.example/development-environment@sha256:" + strings.Repeat("c", 64)
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 3, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: newImage}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	if _, err := service.UpgradeRuntime(t.Context(), principal, created.ID); err == nil {
		t.Fatal("upgrade succeeded unexpectedly")
	}
	journaled, _ := repository.GetPersonalEnvironment(t.Context(), "user-a")
	if journaled.ObservedState != StatusUpgrading || string(journaled.RuntimeUpgradeJSON) == "null" || journaled.Image != old.Image {
		t.Fatalf("journaled=%#v", journaled)
	}
	if _, err := service.Start(t.Context(), principal, created.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("start during upgrade=%v", err)
	}
	provider.upgradeErr = nil
	if _, err := service.UpgradeRuntime(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	if len(provider.upgradeImages) != 2 || provider.upgradeImages[0] != provider.upgradeImages[1] {
		t.Fatalf("retry calls=%#v", provider.upgradeImages)
	}
}

func TestRuntimeUpgradeToOrchestratesStopUpgradeAndRestartWithConfirmedCatalogTarget(t *testing.T) {
	now := time.Date(2026, time.September, 12, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	reserved, released := 0, 0
	service := newPersonalService(t, repository, provider, &now)
	service.mountedInstanceID = "cluster-a"
	service.reserveResources = func(context.Context, string, string, int64, int64) error { reserved++; return nil }
	service.releaseResources = func(context.Context, string, string) error { released++; return nil }
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	old, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	targetImage := "registry.example/development-environment@sha256:" + strings.Repeat("e", 64)
	resolveCalls := 0
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		resolveCalls++
		return sandboxsettings.DevelopmentSelection{Revision: 4, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: targetImage}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	if _, err = service.UpgradeRuntimeTo(t.Context(), identity.Principal{SubjectID: "user-b"}, created.ID, targetImage, "4"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign upgrade = %v", err)
	}
	otherImage := "registry.example/development-environment@sha256:" + strings.Repeat("f", 64)
	if _, err = service.UpgradeRuntimeTo(t.Context(), owner, created.ID, otherImage, "4"); !errors.Is(err, ErrRuntimeUpgradePlanChanged) {
		t.Fatalf("drift upgrade = %v", err)
	}
	if provider.stopCount != 0 || len(provider.upgradeImages) != 0 {
		t.Fatalf("catalog drift must not stop or mutate runtime: stop=%d upgrade=%#v", provider.stopCount, provider.upgradeImages)
	}
	upgraded, err := service.UpgradeRuntimeTo(t.Context(), owner, created.ID, targetImage, "4")
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if provider.stopCount != 1 || provider.startCount != 1 || released != 1 || reserved != 2 || len(provider.upgradeImages) != 1 || stored.Image != targetImage || stored.RuntimeRevision != "4" || stored.DesiredState != DesiredRunning || string(stored.RuntimeUpgradeJSON) != "null" || upgraded.WorkspaceReference != old.WorkspaceReference || stored.WorkspaceIdentity != old.WorkspaceIdentity || resolveCalls != 2 {
		t.Fatalf("orchestrated upgrade mismatch: stop=%d start=%d released=%d reserved=%d upgrade=%#v stored=%#v upgraded=%#v resolve=%d", provider.stopCount, provider.startCount, released, reserved, provider.upgradeImages, stored, upgraded, resolveCalls)
	}
}

func TestRuntimeUpgradePlanAvailabilityAndJournalRetry(t *testing.T) {
	now := time.Date(2026, time.September, 12, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	old, _ := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 99, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: old.Image}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	plan, err := service.PlanRuntimeUpgrade(t.Context(), principal, created.ID)
	if err != nil || plan.UpgradeAvailable || plan.UpgradeInProgress {
		t.Fatalf("same-image plan=%#v err=%v", plan, err)
	}
	if _, err = service.Stop(t.Context(), principal, created.ID); err != nil {
		t.Fatal(err)
	}
	targetImage := "registry.example/development-environment@sha256:" + strings.Repeat("b", 64)
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 5, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: targetImage}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	provider.upgradeErr = errors.New("ambiguous")
	if _, err = service.UpgradeRuntimeTo(t.Context(), principal, created.ID, targetImage, "5"); err == nil {
		t.Fatal("first upgrade succeeded")
	}
	plan, err = service.PlanRuntimeUpgrade(t.Context(), principal, created.ID)
	if err != nil || !plan.UpgradeAvailable || !plan.UpgradeInProgress || plan.TargetImage != targetImage || plan.TargetRevision != "5" {
		t.Fatalf("journal plan=%#v err=%v", plan, err)
	}
	provider.upgradeErr = nil
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		t.Fatal("journal retry must not resolve a new catalog target")
		return sandboxsettings.DevelopmentSelection{}, nil
	}
	if _, err = service.UpgradeRuntimeTo(t.Context(), principal, created.ID, targetImage, "5"); err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if provider.startCount != 1 || stored.DesiredState != DesiredRunning || stored.Image != targetImage || string(stored.RuntimeUpgradeJSON) != "null" {
		t.Fatalf("post-retry state mismatch: start=%d stored=%#v", provider.startCount, stored)
	}
}

func TestRuntimeUpgradeToStopFailureResumesViaReconciler(t *testing.T) {
	now := time.Date(2026, time.September, 12, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}, stopErr: errors.New("pod draining")}
	service := newPersonalService(t, repository, provider, &now)
	service.mountedInstanceID = "cluster-a"
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	old, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	targetImage := "registry.example/development-environment@sha256:" + strings.Repeat("b", 64)
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 6, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: targetImage}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	if _, err = service.UpgradeRuntimeTo(t.Context(), owner, created.ID, targetImage, "6"); err == nil {
		t.Fatal("expected stop failure")
	}
	plan, err := service.PlanRuntimeUpgrade(t.Context(), owner, created.ID)
	if err != nil || !plan.UpgradeInProgress || plan.CurrentImage != old.Image || plan.TargetImage != targetImage {
		t.Fatalf("plan during stop failure = %#v, err = %v", plan, err)
	}
	allocations, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || len(allocations) != 1 {
		t.Fatalf("expected active allocation while stopping for upgrade, got %#v, %v", allocations, err)
	}
	provider.stopErr = nil
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		t.Fatal("reconcile must use frozen journal target")
		return sandboxsettings.DevelopmentSelection{}, nil
	}
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatalf("reconcile upgrade: %v", err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if provider.stopCount != 2 || provider.startCount != 1 || stored.Image != targetImage || stored.RuntimeRevision != "6" || stored.DesiredState != DesiredRunning || string(stored.RuntimeUpgradeJSON) != "null" {
		t.Fatalf("reconciled state = %#v, stop=%d, start=%d", stored, provider.stopCount, provider.startCount)
	}
}

func TestRuntimeUpgradeToImageFailureIgnoresCatalogDriftOnReconcile(t *testing.T) {
	now := time.Date(2026, time.September, 12, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}, upgradeErr: errors.New("patch timeout")}
	service := newPersonalService(t, repository, provider, &now)
	service.mountedInstanceID = "cluster-a"
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatal(err)
	}
	old, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	targetImage := "registry.example/development-environment@sha256:" + strings.Repeat("b", 64)
	newerImage := "registry.example/development-environment@sha256:" + strings.Repeat("c", 64)
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 7, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: targetImage}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	if _, err = service.UpgradeRuntimeTo(t.Context(), owner, created.ID, targetImage, "7"); err == nil {
		t.Fatal("expected upgrade failure")
	}
	allocations, err := service.ActiveResourceAllocations(t.Context())
	if err != nil || len(allocations) != 0 {
		t.Fatalf("stopped runtime during image patch should not hold allocation: %#v, %v", allocations, err)
	}
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 8, Image: sandboxsettings.ImageTemplate{ID: old.ImageTemplateID, Image: newerImage}, Resources: sandboxsettings.ResourceTemplate{ID: old.Size}}, nil
	}
	provider.upgradeErr = nil
	if err = service.ReconcileObservedState(t.Context()); err != nil {
		t.Fatalf("reconcile image failure: %v", err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if stored.Image != targetImage || stored.RuntimeRevision != "7" || stored.DesiredState != DesiredRunning || provider.startCount != 1 {
		t.Fatalf("reconciled image=%s rev=%s desired=%s start=%d", stored.Image, stored.RuntimeRevision, stored.DesiredState, provider.startCount)
	}
}

func TestRuntimeUpgradeToFromHibernatedColdStartsWithoutWake(t *testing.T) {
	now := time.Date(2026, time.September, 12, 8, 0, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "my-machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	stored.DesiredState, stored.ObservedState = DesiredStopped, StatusHibernated
	repository.values[owner.SubjectID] = stored
	targetImage := "registry.example/development-environment@sha256:" + strings.Repeat("b", 64)
	service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{Revision: 9, Image: sandboxsettings.ImageTemplate{ID: stored.ImageTemplateID, Image: targetImage}, Resources: sandboxsettings.ResourceTemplate{ID: stored.Size}}, nil
	}
	if _, err = service.UpgradeRuntimeTo(t.Context(), owner, created.ID, targetImage, "9"); err != nil {
		t.Fatal(err)
	}
	after, _ := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if provider.stopCount != 0 || provider.startCount != 1 || after.Image != targetImage || after.DesiredState != DesiredRunning {
		t.Fatalf("hibernated upgrade mismatch: stop=%d start=%d after=%#v", provider.stopCount, provider.startCount, after)
	}
}

func TestRuntimeUpgradePlanRejectsDeletedAndUnrecoverableRecords(t *testing.T) {
	now := time.Date(2026, time.September, 12, 8, 0, 0, 0, time.UTC)
	for _, status := range []string{StatusRecoveryFailed, StatusLegacyUnrecoverable} {
		t.Run(status, func(t *testing.T) {
			repository := newMemoryPersonalEnvironmentRepository()
			provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
			service := newPersonalService(t, repository, provider, &now)
			principal := identity.Principal{SubjectID: "user-a"}
			created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
			if err != nil {
				t.Fatal(err)
			}
			record, _ := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
			record.ObservedState = status
			repository.values[principal.SubjectID] = record
			service.resolveDevelopment = func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
				t.Fatal("unrecoverable plan must not resolve the catalog")
				return sandboxsettings.DevelopmentSelection{}, nil
			}
			if _, err = service.PlanRuntimeUpgrade(t.Context(), principal, created.ID); !errors.Is(err, ErrLifecycle) {
				t.Fatalf("plan error = %v", err)
			}
		})
	}
	t.Run("deleted", func(t *testing.T) {
		repository := newMemoryPersonalEnvironmentRepository()
		provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
		service := newPersonalService(t, repository, provider, &now)
		principal := identity.Principal{SubjectID: "user-a"}
		created, err := service.Create(t.Context(), principal, CreateRequest{Name: "my-machine", Size: "standard"})
		if err != nil {
			t.Fatal(err)
		}
		record, _ := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
		deletedAt, purgeAfter := now, now.Add(time.Hour)
		record.DeletedAt, record.PurgeAfter = &deletedAt, &purgeAfter
		repository.values[principal.SubjectID] = record
		if _, err = service.PlanRuntimeUpgrade(t.Context(), principal, created.ID); !errors.Is(err, ErrLifecycle) {
			t.Fatalf("deleted plan error = %v", err)
		}
	})
}

func TestPersonalEnvironmentRejectsExplicitNonDefaultEnvironment(t *testing.T) {
	service := &Service{resolveArtifactConfiguration: func(context.Context, identity.Principal, string, string, *artifactruntime.Selection) (artifactruntime.Payload, error) {
		t.Fatal("non-default reached resolver")
		return artifactruntime.Payload{}, nil
	}}
	_, _, err := service.resolveArtifactConfigurationForUse(t.Context(), identity.Principal{SubjectID: "user-a"}, "workspace-a", "use-a", &artifactruntime.Selection{EnvironmentID: "production"})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-default selection error = %v", err)
	}
}

// Fixtures provide an explicit successful observation rather than reaching a real Pod.
type fixedIdleActivity struct{ lastActivity time.Time }

func (f fixedIdleActivity) Observe(context.Context, Environment) (RuntimeActivity, error) {
	return RuntimeActivity{LastActivityAt: f.lastActivity}, nil
}

type runtimeActivityFunc func(context.Context, Environment) (RuntimeActivity, error)

func (f runtimeActivityFunc) Observe(ctx context.Context, e Environment) (RuntimeActivity, error) {
	return f(ctx, e)
}

func TestProjectMemoryCredentialIsUserBoundAndOnlyPassedThroughLease(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	broker := sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })
	service, err := New(Config{Provider: provider, EnvironmentRepository: repository, SecretLeases: broker, InstallationID: "fusion-local", Image: "registry.example/development-environment@sha256:" + strings.Repeat("a", 64), Now: func() time.Time { return now }, ProjectMemoryEndpoint: "http://memory:8085", ProjectMemoryToken: func(user string) (string, error) {
		if user != "user-a" {
			t.Fatal("foreign credential requested")
		}
		return "private-user-a-token", nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(t.Context(), identity.Principal{SubjectID: "user-a"}, CreateRequest{Name: "memory-machine"})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(provider.created)
	if strings.Contains(string(encoded), "private-user-a-token") {
		t.Fatal("plaintext token leaked into runtime spec")
	}
	if !hasRuntimeEnvironment(provider.created.Bootstrap.Runtime.Env, "FUSION_PROJECT_MEMORY_URL", "http://memory:8085") {
		t.Fatal("endpoint missing")
	}
	found := false
	for _, lease := range provider.created.Bootstrap.SecretLeases {
		if len(lease.Bindings) != 1 || lease.Bindings[0] != "FUSION_PROJECT_MEMORY_TOKEN" {
			continue
		}
		found = true
		material, err := broker.Exchange(t.Context(), lease, "runner:dev-"+created.ID+":project-memory")
		if err != nil || string(material["FUSION_PROJECT_MEMORY_TOKEN"]) != "private-user-a-token" {
			t.Fatal("credential lease unavailable", err)
		}
	}
	if !found {
		t.Fatal("credential lease missing")
	}
}

func TestPersonalEnvironmentKeepsBotEndpointAndWebTerminal(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 1}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), principal, CreateRequest{Name: "Bot Sandbox", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.ManagedServices) != 2 || created.Terminal == nil {
		t.Fatalf("Web services missing: %#v", created)
	}
	record, err := repository.GetPersonalEnvironment(t.Context(), principal.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.validateForCreate(); err != nil {
		t.Fatalf("personal environment cannot be persisted: %v", err)
	}
	if !hasRuntimeEnvironment(provider.created.Bootstrap.Runtime.Env, "FUSION_WORKSPACE_API_PORT", "8081") {
		t.Fatal("Bot workspace API missing")
	}
	endpoint, generation, err := service.ConversationWorkspaceEndpoint(t.Context(), principal)
	if err != nil || endpoint != "http://10.0.0.8:8081" || generation != 1 {
		t.Fatalf("Bot endpoint=%s generation=%d err=%v", endpoint, generation, err)
	}
}

func TestPersonalEnvironmentConcurrentCreatePreservesFirstConfiguration(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	principal := identity.Principal{SubjectID: "user-a"}
	start := make(chan struct{})
	results := make(chan error, 12)
	for range 12 {
		go func() {
			<-start
			_, err := service.Create(context.Background(), principal, CreateRequest{Name: "Bot Sandbox", Size: "standard", ActionID: "agent-proposal-123456789012345678901234"})
			results <- err
		}()
	}
	close(start)
	successes := 0
	for range 12 {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, ErrLimit) {
			t.Fatal(err)
		}
	}
	if successes != 1 || provider.ensureCount != 1 {
		t.Fatalf("successes=%d workspace allocations=%d", successes, provider.ensureCount)
	}
	before := repository.values[principal.SubjectID]
	if _, err := service.Create(t.Context(), principal, CreateRequest{Name: "replacement", Size: "large"}); !errors.Is(err, ErrLimit) {
		t.Fatalf("retry = %v", err)
	}
	after := repository.values[principal.SubjectID]
	if before.Name != after.Name || before.Size != after.Size || before.Handle != after.Handle || before.WorkspaceIdentity != after.WorkspaceIdentity {
		t.Fatal("retry overwrote the existing configuration")
	}
}

func TestDevelopmentEnvironmentActionIdentityIsUserScoped(t *testing.T) {
	action := "onboarding-11111111-1111-4111-8111-111111111111"
	first, err := developmentEnvironmentID("user-a", action)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := developmentEnvironmentID("user-a", action)
	if err != nil || first != repeated {
		t.Fatalf("retry identity changed: %s %s %v", first, repeated, err)
	}
	other, err := developmentEnvironmentID("user-b", action)
	if err != nil || first == other {
		t.Fatalf("different users shared identity: %s %s %v", first, other, err)
	}
	if _, err := developmentEnvironmentID("user-a", "onboarding-invalid"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid action: %v", err)
	}
}

func TestReconcileStoppedUpgradesUpgradesStoppedSilentlyWithoutWakingAndSkipsHibernated(t *testing.T) {
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, time.UTC)
	stoppedRepo := newMemoryPersonalEnvironmentRepository()
	stoppedProvider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	stoppedService := newPersonalService(t, stoppedRepo, stoppedProvider, &now)
	stoppedOwner := identity.Principal{SubjectID: "user-stopped"}
	if _, err := stoppedService.Create(t.Context(), stoppedOwner, CreateRequest{Name: "stopped-box", Size: "standard"}); err != nil {
		t.Fatal(err)
	}
	if _, err := stoppedService.Stop(t.Context(), stoppedOwner, stoppedRepo.values[stoppedOwner.SubjectID].ID); err != nil {
		t.Fatal(err)
	}

	hibRepo := newMemoryPersonalEnvironmentRepository()
	hibProvider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	hibService := newPersonalService(t, hibRepo, hibProvider, &now)
	hibernatedOwner := identity.Principal{SubjectID: "user-hibernated"}
	if _, err := hibService.Create(t.Context(), hibernatedOwner, CreateRequest{Name: "hibernated-box", Size: "standard"}); err != nil {
		t.Fatal(err)
	}
	hibRecord := hibRepo.values[hibernatedOwner.SubjectID]
	hibRecord.DesiredState, hibRecord.ObservedState = DesiredStopped, StatusHibernated
	hibRepo.values[hibernatedOwner.SubjectID] = hibRecord

	oldImage := stoppedRepo.values[stoppedOwner.SubjectID].Image
	targetImage := "registry.example/development-environment@sha256:" + strings.Repeat("d", 64)
	resolve := func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return sandboxsettings.DevelopmentSelection{
			Revision:  12,
			Image:     sandboxsettings.ImageTemplate{ID: hibRecord.ImageTemplateID, Image: targetImage},
			Resources: sandboxsettings.ResourceTemplate{ID: hibRecord.Size},
		}, nil
	}
	stoppedService.resolveDevelopment = resolve
	hibService.resolveDevelopment = resolve

	// Simulate an interrupted silent upgrade first and verify idempotent resume.
	stoppedProvider.upgradeErr = errors.New("temporary timeout")
	if err := stoppedService.ReconcileStoppedUpgrades(t.Context()); err == nil {
		t.Fatal("expected ReconcileStoppedUpgrades error when upgrade fails")
	}
	mid := stoppedRepo.values[stoppedOwner.SubjectID]
	if mid.ObservedState != StatusUpgrading || mid.DesiredState != DesiredStopped {
		t.Fatalf("unexpected intermediate state: %#v", mid)
	}

	stoppedProvider.upgradeErr = nil
	if err := stoppedService.ReconcileStoppedUpgrades(t.Context()); err != nil {
		t.Fatalf("ReconcileStoppedUpgrades resume failed: %v", err)
	}
	if err := hibService.ReconcileStoppedUpgrades(t.Context()); err != nil {
		t.Fatalf("hibernated ReconcileStoppedUpgrades error: %v", err)
	}
	afterStopped := stoppedRepo.values[stoppedOwner.SubjectID]
	afterHibernated := hibRepo.values[hibernatedOwner.SubjectID]
	if afterStopped.Image != targetImage || afterStopped.RuntimeRevision != "12" || afterStopped.DesiredState != DesiredStopped || afterStopped.ObservedState != StatusStopped || stoppedProvider.startCount != 0 {
		t.Fatalf("stopped silent upgrade mismatch: start=%d stored=%#v", stoppedProvider.startCount, afterStopped)
	}
	if afterHibernated.Image != oldImage || afterHibernated.ObservedState != StatusHibernated {
		t.Fatalf("hibernated environment must remain untouched: %#v", afterHibernated)
	}
}

func (repository *memoryPersonalEnvironmentRepository) WithLifecycleLock(ctx context.Context, userID string, action func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !repository.lifecycleMu.TryLock() {
		return ErrBusy
	}
	defer repository.lifecycleMu.Unlock()
	return action()
}

func (provider *personalFakeProvider) FenceLifecycleOperation(ctx context.Context, _ sandbox.Handle, _, _ string) error {
	return sandbox.CheckLifecycleOperation(ctx)
}

func (repository *memoryPersonalEnvironmentRepository) WithLifecycleOperation(ctx context.Context, userID string, action func(context.Context) error) error {
	return repository.WithLifecycleLock(ctx, userID, func() error {
		repository.lifecycleVersion++
		var active atomic.Bool
		active.Store(true)
		defer active.Store(false)
		operation := sandbox.WithLifecycleOperation(ctx, repository.lifecycleVersion, func(context.Context) error {
			if !active.Load() {
				return sandbox.ErrLifecycleSuperseded
			}
			return nil
		})
		return action(operation)
	})
}
