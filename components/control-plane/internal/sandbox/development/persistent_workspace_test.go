package developmentenvironment

import (
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestMissingPersistentWorkspaceFailsRecoveryWithoutAllocation(t *testing.T) {
	now := time.Now().UTC()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}
	service := newPersonalService(t, repository, provider, &now)
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "machine", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Stop(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	original, err := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	service.workspaces = &transientWorkspaceProvider{personalFakeProvider: provider, err: sandbox.ErrNotFound}
	if _, err := service.Start(t.Context(), owner, created.ID); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("missing workspace recovery error = %v", err)
	}
	failed, err := repository.GetPersonalEnvironment(t.Context(), owner.SubjectID)
	if err != nil || failed.ObservedState != StatusRecoveryFailed || failed.WorkspaceReference != original.WorkspaceReference || failed.WorkspaceIdentity != original.WorkspaceIdentity {
		t.Fatalf("recovery lost original identity: original=%+v failed=%+v err=%v", original, failed, err)
	}
	if provider.ensureCount != 1 || provider.startCount != 0 || provider.deleteWorkspaceCount != 0 {
		t.Fatalf("recovery allocated, started or deleted storage: ensure=%d start=%d delete=%d", provider.ensureCount, provider.startCount, provider.deleteWorkspaceCount)
	}
}
