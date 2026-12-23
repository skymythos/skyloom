package gitconnector_test

import (
	"context"
	"errors"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

type syncAuthority struct{ workspaceDenied, userDenied bool }

func (a *syncAuthority) AuthorizeWorkspaceCredentials(context.Context, string) error {
	if a.workspaceDenied {
		return gitconnector.ErrForbidden
	}
	return nil
}
func (a *syncAuthority) AuthorizePersonalCredentials(context.Context, string, string) error {
	if a.userDenied {
		return gitconnector.ErrForbidden
	}
	return nil
}

func workspaceGitFixture(t *testing.T) (*gitconnector.Registry, context.Context, *syncAuthority) {
	t.Helper()
	keys, _ := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys)
	authority := &syncAuthority{}
	if err := registry.SetCredentialAuthority(authority); err != nil {
		t.Fatal(err)
	}
	if err := registry.Bootstrap(t.Context(), gitconnector.Connector{ID: "git", Name: "Git", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user", Memberships: []identity.Membership{{WorkspaceID: "a", Role: identity.WorkspaceAdmin}, {WorkspaceID: "b", Role: identity.WorkspaceMember}}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	return registry, identity.WithPrincipal(t.Context(), principal), authority
}

func TestWorkspaceGitCredentialIsNotPersonalFallback(t *testing.T) {
	r, admin, _ := workspaceGitFixture(t)
	request := gitconnector.SetWorkspaceCredentialRequest{WorkspaceID: "a", SetCredentialRequest: gitconnector.SetCredentialRequest{ConnectorID: "git", Token: "shared-one"}}
	status, err := r.SetWorkspace(admin, request)
	if err != nil || !status.Configured || status.Revision != 1 {
		t.Fatalf("set %#v %v", status, err)
	}
	request.WorkspaceID = "b"
	if _, err := r.SetWorkspace(admin, request); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.StatusWorkspace(admin, "b", ""); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.DeleteWorkspace(admin, gitconnector.DeleteWorkspaceCredentialRequest{WorkspaceID: "b", DeleteCredentialRequest: gitconnector.DeleteCredentialRequest{ConnectorID: "git", ExpectedRevision: 1}}); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := r.ResolveForTask(t.Context(), "user", "https://github.com/org/repo.git", nil); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.ResolveReadOnlySync(t.Context(), gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialUser, UserID: "user", WorkspaceID: "a", ConnectorID: "git"}); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatal(err)
	}
	credential, err := r.ResolveReadOnlySync(t.Context(), gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialWorkspace, WorkspaceID: "a", ConnectorID: "git"})
	if err != nil || credential.Secret != "shared-one" {
		t.Fatalf("sync %v", err)
	}
}

func TestWorkspaceGitRotationFreezesVersionsAndRevocationIsPermanent(t *testing.T) {
	r, admin, authority := workspaceGitFixture(t)
	request := gitconnector.SetWorkspaceCredentialRequest{WorkspaceID: "a", SetCredentialRequest: gitconnector.SetCredentialRequest{ConnectorID: "git", Token: "one"}}
	if _, err := r.SetWorkspace(admin, request); err != nil {
		t.Fatal(err)
	}
	request.Token, request.ExpectedRevision = "two", 1
	if _, err := r.SetWorkspace(admin, request); err != nil {
		t.Fatal(err)
	}
	grant := gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialWorkspace, WorkspaceID: "a", ConnectorID: "git", CredentialRevision: 1}
	old, err := r.ResolveReadOnlySync(t.Context(), grant)
	if err != nil || old.Secret != "one" {
		t.Fatal(err)
	}
	authority.workspaceDenied = true
	if _, err := r.ResolveReadOnlySync(t.Context(), grant); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatal(err)
	}
	authority.workspaceDenied = false
	if _, err := r.DeleteWorkspace(admin, gitconnector.DeleteWorkspaceCredentialRequest{WorkspaceID: "a", DeleteCredentialRequest: gitconnector.DeleteCredentialRequest{ConnectorID: "git", ExpectedRevision: 2}}); err != nil {
		t.Fatal(err)
	}
	request.Token, request.ExpectedRevision = "three", 3
	if _, err := r.SetWorkspace(admin, request); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveReadOnlySync(t.Context(), grant); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatal(err)
	}
}

func TestGitAddressChangeRequiresReauthorization(t *testing.T) {
	r, admin, _ := workspaceGitFixture(t)
	if _, err := r.SetCurrent(admin, gitconnector.SetCredentialRequest{ConnectorID: "git", Token: "personal"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetWorkspace(admin, gitconnector.SetWorkspaceCredentialRequest{WorkspaceID: "a", SetCredentialRequest: gitconnector.SetCredentialRequest{ConnectorID: "git", Token: "shared"}}); err != nil {
		t.Fatal(err)
	}
	connector, _ := gitconnector.GetRepository(r).GetConnector(t.Context(), "git")
	connector.APIBaseURL = "https://other.example/api"
	if _, err := gitconnector.GetRepository(r).SaveConnector(t.Context(), connector, connector.Revision); err != nil {
		t.Fatal(err)
	}
	statuses, err := r.StatusWorkspace(admin, "a", "git")
	if err != nil || len(statuses) != 1 || statuses[0].Configured || !statuses[0].NeedsReauthorization {
		t.Fatalf("status %#v %v", statuses, err)
	}
	personal, err := r.StatusCurrent(admin, "git")
	if err != nil || personal[0].Configured || !personal[0].NeedsReauthorization {
		t.Fatal(err)
	}
	if _, _, err := gitconnector.ResolveCurrentCredential(admin, r, "git"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.ResolveReadOnlySync(t.Context(), gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialWorkspace, WorkspaceID: "a", ConnectorID: "git"}); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatal(err)
	}
}

func TestSyncCredentialsRequireExplicitOwnershipAndLiveAuthority(t *testing.T) {
	r, admin, authority := workspaceGitFixture(t)
	if err := r.SetCredentialAuthority(nil); !errors.Is(err, gitconnector.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := r.SetCurrent(admin, gitconnector.SetCredentialRequest{ConnectorID: "git", Token: "personal"}); err != nil {
		t.Fatal(err)
	}
	for _, request := range []gitconnector.ReadOnlySyncRequest{{ConnectorID: "git"}, {Source: gitconnector.CredentialUser, ConnectorID: "git"}, {Source: gitconnector.CredentialWorkspace, ConnectorID: "git"}, {Source: gitconnector.CredentialAnonymous, ConnectorID: "git", UserID: "user"}} {
		if _, err := r.ResolveReadOnlySync(t.Context(), request); err == nil {
			t.Fatal("implicit authority accepted")
		}
	}
	grant := gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialUser, UserID: "user", WorkspaceID: "a", ConnectorID: "git"}
	resolved, err := r.ResolveReadOnlySync(t.Context(), grant)
	if err != nil || resolved.Secret != "personal" {
		t.Fatal(err)
	}
	authority.userDenied = true
	if _, err := r.ResolveReadOnlySync(t.Context(), grant); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatal(err)
	}
	anonymous, err := r.ResolveReadOnlySync(t.Context(), gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialAnonymous, ConnectorID: "git"})
	if err != nil || anonymous.Secret != "" {
		t.Fatal(err)
	}
}
