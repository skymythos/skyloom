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

func TestGlobalConnectorAndPerUserCredentialResolution(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(repository, keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	connector, err := registry.Save(admin, gitconnector.SaveRequest{Connector: gitconnector.Connector{ID: "gitlab-company", Name: "Company GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: "https://gitlab.example.com", APIBaseURL: "https://gitlab.example.com/api/v4", Enabled: true}})
	if err != nil || connector.Revision != 1 {
		t.Fatalf("Save() = %#v, %v", connector, err)
	}
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	status, err := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: connector.ID, Token: "user-token", ExpectedRevision: 0})
	if err != nil || !status.Configured || status.Revision != 1 {
		t.Fatalf("SetCurrent() = %#v, %v", status, err)
	}
	resolved, err := registry.ResolveForTask(context.Background(), "user-a", "https://gitlab.example.com/platform/service.git", nil)
	if err != nil || resolved.Secret != "user-token" || resolved.Provider != gitconnector.ProviderGitLab || resolved.RepositoryAuthority != "gitlab.example.com:443" {
		t.Fatalf("ResolveForTask() = %#v, %v", resolved, err)
	}
	hinted, err := registry.ResolveForTask(context.Background(), "user-a", "https://gitlab.example.com/platform/service.git", &gitconnector.Selection{ConnectorID: connector.ID})
	if err != nil || hinted.ConnectorID != connector.ID || hinted.ConnectorRevision != connector.Revision || hinted.Secret != "user-token" {
		t.Fatalf("ResolveForTask(connector hint) = %#v, %v", hinted, err)
	}
	frozen := resolved.Selection
	rotated, err := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: connector.ID, Token: "rotated-token", ExpectedRevision: 1})
	if err != nil || rotated.Revision != 2 {
		t.Fatalf("rotate = %#v, %v", rotated, err)
	}
	old, err := registry.ResolveForTask(context.Background(), "user-a", "https://gitlab.example.com/platform/service.git", &frozen)
	if err != nil || old.Secret != "user-token" {
		t.Fatalf("resolve frozen = %#v, %v", old, err)
	}
	if _, err = registry.ResolveForTask(context.Background(), "user-b", "https://gitlab.example.com/platform/service.git", nil); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("other user error = %v", err)
	}
}

func TestCloneCredentialRequiresExactConnectorAndScheme(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	registry := gitconnector.NewService(repository, keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	connector := gitconnector.Connector{ID: "gitlab-company", Name: "Company GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: "https://gitlab.example.com", APIBaseURL: "https://gitlab.example.com/api/v4", Enabled: true}
	if err := registry.Bootstrap(admin, connector); err != nil {
		t.Fatal(err)
	}
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	if _, err := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: connector.ID, Token: "user-token"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolveForClone(context.Background(), "user-a", "https://gitlab.example.com/acme/repo.git", connector.ID)
	if err != nil || resolved.Secret != "user-token" {
		t.Fatalf("resolved=%#v err=%v", resolved, err)
	}
	if _, err = registry.ResolveForClone(context.Background(), "user-a", "http://gitlab.example.com/acme/repo.git", connector.ID); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("HTTP URL must not receive HTTPS connector credential: %v", err)
	}
	if _, err = registry.ResolveForClone(context.Background(), "user-a", "https://gitlab.example.com/acme/repo.git", "other"); !errors.Is(err, gitconnector.ErrNotFound) {
		t.Fatalf("wrong connector error=%v", err)
	}
}

func TestCloneDirectURLUsesAnonymousWhenPersonalCredentialIsNotConfigured(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	registry := gitconnector.NewService(repository, keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if err := registry.Bootstrap(admin, gitconnector.Connector{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	credential, err := registry.ResolveForClone(context.Background(), "user-without-credential", "https://github.com/SkyMythos-ai/fusion-harness.git", "")
	if err != nil || !credential.Anonymous || credential.Secret != "" || credential.ConnectorID != "github-com" {
		t.Fatalf("anonymous clone credential=%#v err=%v", credential, err)
	}
	if _, err = registry.ResolveForClone(context.Background(), "user-without-credential", "https://github.com/SkyMythos-ai/fusion-harness.git", "github-com"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("explicit connector without a personal credential error=%v", err)
	}
}

func TestCloneDoesNotHideCorruptPersonalCredential(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	registry := gitconnector.NewService(repository, keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if err := registry.Bootstrap(admin, gitconnector.Connector{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_, err := repository.SaveCredential(context.Background(), gitconnector.EncryptedCredential{UserID: "user-a", ConnectorID: "github-com", Ciphertext: "broken", WrappedDEK: "broken", KeyVersion: keys.Version(), Configured: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ResolveForClone(context.Background(), "user-a", "https://github.com/SkyMythos-ai/fusion-harness.git", ""); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("corrupt credential must not become anonymous: %v", err)
	}
}

func TestCredentialCASAndRevoke(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	registry := gitconnector.NewService(repository, keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	_ = registry.Bootstrap(admin, gitconnector.Connector{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	first, _ := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: "github-com", Token: "one"})
	if _, err := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: "github-com", Token: "stale"}); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("stale save error = %v", err)
	}
	deleted, err := registry.DeleteCurrent(member, gitconnector.DeleteCredentialRequest{ConnectorID: "github-com", ExpectedRevision: first.Revision})
	if err != nil || deleted.Configured || deleted.Revision != 2 {
		t.Fatalf("DeleteCurrent() = %#v, %v", deleted, err)
	}
	if _, err = registry.ResolveForTask(context.Background(), "user-a", "https://github.com/SkyMythos-ai/fusion-harness.git", nil); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("resolve revoked error = %v", err)
	}
	frozen := gitconnector.Selection{ConnectorID: "github-com", ConnectorRevision: 1, CredentialRevision: 1, Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}
	if _, err = registry.ResolveForTask(context.Background(), "user-a", "https://github.com/SkyMythos-ai/fusion-harness.git", &frozen); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("resolve frozen revoked error = %v", err)
	}
}

func TestRegistryCanResolveAnonymousPublicRepositoryWhenExplicitlyEnabled(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	registry := gitconnector.NewService(repository, keys, gitconnector.WithAnonymousPublicRepositories())
	if err := registry.Bootstrap(context.Background(), gitconnector.Connector{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	credential, err := registry.ResolveForTask(context.Background(), "user-a", "https://github.com/SkyMythos-ai/fusion-harness.git", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !credential.Anonymous || credential.CredentialRevision != 0 || credential.Secret != "" {
		t.Fatalf("anonymous credential = %#v", credential)
	}
}
