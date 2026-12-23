package developmentenvironment

import (
	"context"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var errLegacyWorkspaceSpecMismatch = errors.New("existing runtime has a different spec and requires recovery")

type legacyWorkspaceCreationProvider struct {
	*personalFakeProvider
	legacyDigest sandbox.SpecDigest
}

func (p *legacyWorkspaceCreationProvider) EnsurePersistentWorkspace(context.Context, sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	p.ensureCount++
	status := p.workspaceStatus
	status.Created = false
	return status, nil
}

func (p *legacyWorkspaceCreationProvider) Create(_ context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	p.createCount++
	digest, err := spec.SpecDigest()
	if err != nil {
		return sandbox.Handle{}, err
	}
	if digest != p.legacyDigest {
		return sandbox.Handle{}, errLegacyWorkspaceSpecMismatch
	}
	return p.handle, nil
}

func TestLegacyActionCreationRetryRetainsExistingWorkspaceOnFailure(t *testing.T) {
	for _, stage := range []string{"spec mismatch", "provisioning"} {
		t.Run(stage, func(t *testing.T) {
			now := time.Now().UTC()
			repository := newMemoryPersonalEnvironmentRepository()
			provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
			service := newPersonalService(t, repository, provider, &now)
			owner := identity.Principal{SubjectID: "user-a"}
			request := CreateRequest{Name: "machine", Size: "standard", ActionID: "agent-proposal-123456789012345678901234"}
			if _, err := service.Create(t.Context(), owner, request); err != nil {
				t.Fatal(err)
			}
			legacyWorkspace := *provider.created.PersistentWorkspace
			legacyWorkspace.Identity = ""
			legacySpec := provider.created
			legacySpec.PersistentWorkspace = &legacyWorkspace
			legacyDigest, err := legacySpec.SpecDigest()
			if err != nil {
				t.Fatal(err)
			}
			provider.handle.SpecDigest = legacyDigest
			retained := provider.workspaceStatus
			delete(repository.values, owner.SubjectID)
			legacy := &legacyWorkspaceCreationProvider{personalFakeProvider: provider, legacyDigest: legacyDigest}
			service.provider, service.workspaces = legacy, legacy
			if stage == "provisioning" {
				service.projectMemoryToken = func(string) (string, error) { return "", errors.New("provisioning unavailable") }
			}
			_, err = service.Create(t.Context(), owner, request)
			if err == nil || stage == "spec mismatch" && !errors.Is(err, errLegacyWorkspaceSpecMismatch) {
				t.Fatalf("retry did not report expected recovery failure: %v", err)
			}
			if provider.deleteWorkspaceCount != 0 || provider.deleteCount != 0 || provider.workspaceStatus.Reference != retained.Reference || provider.workspaceStatus.Identity != retained.Identity || provider.handle.SpecDigest != legacyDigest {
				t.Fatalf("failed retry changed legacy runtime or data: deletes=%d runtimeDeletes=%d before=%+v after=%+v", provider.deleteWorkspaceCount, provider.deleteCount, retained, provider.workspaceStatus)
			}
		})
	}
}

type uncertainWorkspaceCreationProvider struct {
	*personalFakeProvider
}

func (p *uncertainWorkspaceCreationProvider) Create(context.Context, sandbox.SandboxSpec) (sandbox.Handle, error) {
	p.createCount++
	return sandbox.Handle{}, errors.New("runtime create result is unknown")
}

type workspaceCreationOwnershipProvider struct {
	*personalFakeProvider
	created bool
}

func (p *workspaceCreationOwnershipProvider) EnsurePersistentWorkspace(ctx context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	status, err := p.personalFakeProvider.EnsurePersistentWorkspace(ctx, workspace)
	status.Created = p.created
	return status, err
}

func TestFailureBeforeRuntimeCleansOnlyConfirmedNewWorkspace(t *testing.T) {
	for _, created := range []bool{false, true} {
		t.Run(map[bool]string{false: "reused", true: "created"}[created], func(t *testing.T) {
			now := time.Now().UTC()
			provider := &personalFakeProvider{}
			service := newPersonalService(t, newMemoryPersonalEnvironmentRepository(), provider, &now)
			service.workspaces = &workspaceCreationOwnershipProvider{personalFakeProvider: provider, created: created}
			service.projectMemoryToken = func(string) (string, error) { return "", errors.New("provisioning failed before runtime") }
			_, err := service.Create(t.Context(), identity.Principal{SubjectID: "user-a"}, CreateRequest{Name: "machine", Size: "standard"})
			wantDeletes := 0
			if created {
				wantDeletes = 1
			}
			if err == nil || provider.createCount != 0 || provider.deleteWorkspaceCount != wantDeletes {
				t.Fatalf("unsafe allocation compensation: created=%t runtimeCreates=%d deletes=%d err=%v", created, provider.createCount, provider.deleteWorkspaceCount, err)
			}
		})
	}
}

func TestFailedRuntimeCreationNeverDeletesAllocatedWorkspace(t *testing.T) {
	for _, created := range []bool{false, true} {
		t.Run(map[bool]string{false: "reused", true: "created"}[created], func(t *testing.T) {
			now := time.Now().UTC()
			provider := &personalFakeProvider{}
			service := newPersonalService(t, newMemoryPersonalEnvironmentRepository(), provider, &now)
			service.workspaces = &workspaceCreationOwnershipProvider{personalFakeProvider: provider, created: created}
			service.provider = &uncertainWorkspaceCreationProvider{personalFakeProvider: provider}
			_, err := service.Create(t.Context(), identity.Principal{SubjectID: "user-a"}, CreateRequest{Name: "machine", Size: "standard", ActionID: "agent-proposal-123456789012345678901234"})
			if err == nil || provider.createCount != 1 {
				t.Fatalf("runtime creation failure was not injected: creates=%d err=%v", provider.createCount, err)
			}
			if provider.deleteWorkspaceCount != 0 {
				t.Fatalf("uncertain runtime creation deleted data: deletes=%d", provider.deleteWorkspaceCount)
			}
		})
	}
}
