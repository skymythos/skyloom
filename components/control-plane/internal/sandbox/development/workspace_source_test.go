package developmentenvironment

import (
	"context"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestBindWorkspaceSourceKeepsLegacyStatusAndChecksTrustedAllocation(t *testing.T) {
	workspace := sandbox.PersistentWorkspace{Reference: "dev-pvc-a", BootstrapOwnerID: "owner-a", BootstrapEnvironmentID: "environment-a", BootstrapNonce: "legacy-nonce"}
	if err := bindWorkspaceSource(&workspace, sandbox.PersistentWorkspaceStatus{Identity: "pvc-uid-a"}); err != nil {
		t.Fatal(err)
	}
	if workspace.BootstrapNonce != "legacy-nonce" {
		t.Fatalf("legacy status changed nonce: %#v", workspace)
	}

	valid := sandbox.WorkspaceBootstrapRef{Nonce: strings.Repeat("a", 64), OwnerID: "owner-a", EnvironmentID: "environment-a", Identity: "pvc-uid-a"}
	status := sandbox.PersistentWorkspaceStatus{Identity: "pvc-uid-a", Bootstrap: &valid}
	if err := bindWorkspaceSource(&workspace, status); err != nil {
		t.Fatal(err)
	}
	if workspace.BootstrapNonce != valid.Nonce {
		t.Fatalf("nonce=%q want provider candidate %q", workspace.BootstrapNonce, valid.Nonce)
	}

	cases := []struct {
		name string
		ref  sandbox.WorkspaceBootstrapRef
		uid  string
	}{
		{"wrong owner", sandbox.WorkspaceBootstrapRef{Nonce: valid.Nonce, OwnerID: "other", EnvironmentID: valid.EnvironmentID, Identity: valid.Identity}, valid.Identity},
		{"wrong environment", sandbox.WorkspaceBootstrapRef{Nonce: valid.Nonce, OwnerID: valid.OwnerID, EnvironmentID: "other", Identity: valid.Identity}, valid.Identity},
		{"wrong pvc uid", sandbox.WorkspaceBootstrapRef{Nonce: valid.Nonce, OwnerID: valid.OwnerID, EnvironmentID: valid.EnvironmentID, Identity: "other"}, valid.Identity},
		{"invalid nonce", sandbox.WorkspaceBootstrapRef{Nonce: "ABC", OwnerID: valid.OwnerID, EnvironmentID: valid.EnvironmentID, Identity: valid.Identity}, valid.Identity},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			candidate := sandbox.PersistentWorkspace{Reference: workspace.Reference, BootstrapOwnerID: workspace.BootstrapOwnerID, BootstrapEnvironmentID: workspace.BootstrapEnvironmentID}
			err := bindWorkspaceSource(&candidate, sandbox.PersistentWorkspaceStatus{Identity: test.uid, Bootstrap: &test.ref})
			if err == nil {
				t.Fatalf("mismatched source reference was accepted: %#v", test.ref)
			}
		})
	}
}

func TestCreatePersonalEnvironmentBindsTheProviderSourceCandidate(t *testing.T) {
	now := time.Date(2026, time.October, 15, 8, 0, 0, 0, time.UTC)
	nonce := strings.Repeat("b", 64)
	provider := &sourcePersonalProvider{personalFakeProvider: &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true}}, nonce: nonce}
	repository := newMemoryPersonalEnvironmentRepository()
	service, err := New(Config{
		Provider: provider, EnvironmentRepository: repository, InstallationID: "fusion-local",
		Image: "registry.example/development-environment@sha256:" + strings.Repeat("a", 64), Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(t.Context(), identity.Principal{SubjectID: "user-a"}, CreateRequest{ActionID: "onboarding-123e4567-e89b-12d3-a456-426614174000", Name: "machine-a", Size: "standard"})
	if err != nil {
		t.Fatal(err)
	}
	if provider.workspace.BootstrapOwnerID != "user-a" || provider.workspace.BootstrapEnvironmentID == "" || provider.workspace.BootstrapNonce != "" {
		t.Fatalf("EnsurePersistentWorkspace did not receive trusted identity before lookup: %#v", provider.workspace)
	}
	if provider.workspaceStatus.Bootstrap == nil || provider.workspaceStatus.Bootstrap.OwnerID != "user-a" || provider.workspaceStatus.Bootstrap.EnvironmentID != provider.workspace.BootstrapEnvironmentID || provider.workspaceStatus.Bootstrap.Identity != provider.workspaceStatus.Identity || provider.workspaceStatus.Bootstrap.Nonce != nonce {
		t.Fatalf("provider returned unexpected source candidate: %#v", provider.workspaceStatus)
	}
	if provider.created.PersistentWorkspace == nil || provider.created.PersistentWorkspace.BootstrapOwnerID != "user-a" || provider.created.PersistentWorkspace.BootstrapEnvironmentID != provider.workspace.BootstrapEnvironmentID || provider.created.PersistentWorkspace.BootstrapNonce != nonce {
		t.Fatalf("Create did not pass provider nonce into immutable SandboxSpec: %#v", provider.created.PersistentWorkspace)
	}
	stored, err := repository.GetPersonalEnvironment(t.Context(), "user-a")
	if err != nil || stored.WorkspaceIdentity != provider.workspaceStatus.Identity || created.WorkspaceReference != provider.workspaceStatus.Reference || provider.ensureCount != 1 || provider.createCount != 1 {
		t.Fatalf("creation record/provider counts: stored=%#v result=%#v ensure=%d create=%d err=%v", stored, created, provider.ensureCount, provider.createCount, err)
	}
}

type sourcePersonalProvider struct {
	*personalFakeProvider
	nonce string
}

func (provider *sourcePersonalProvider) EnsurePersistentWorkspace(_ context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	workspace.Reference = "storage:user:" + workspace.BootstrapEnvironmentID
	provider.workspace = workspace
	provider.ensureCount++
	provider.workspaceStatus = sandbox.PersistentWorkspaceStatus{
		Reference: workspace.Reference, Identity: "pvc-uid-" + workspace.Reference, Ready: true, SizeGiB: 50, StorageProfile: "csi.example.io",
		Bootstrap: &sandbox.WorkspaceBootstrapRef{Nonce: provider.nonce, OwnerID: workspace.BootstrapOwnerID, EnvironmentID: workspace.BootstrapEnvironmentID, Identity: "pvc-uid-" + workspace.Reference},
	}
	return provider.workspaceStatus, nil
}
