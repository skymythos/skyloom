package gitconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestAgentCredentialsAreCurrentUserOwnedAndEnabled(t *testing.T) {
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys)
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	for _, c := range []gitconnector.Connector{
		{ID: "github", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true},
		{ID: "gitlab", Name: "GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: "https://git.example.com/team", APIBaseURL: "https://git.example.com/team/api/v4", Enabled: true},
	} {
		if err := r.Bootstrap(admin, c); err != nil {
			t.Fatal(err)
		}
	}
	user := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	other := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-b"})
	for _, pair := range []struct {
		ctx       context.Context
		id, token string
	}{{user, "github", "personal-one"}, {user, "gitlab", "personal-lab"}, {other, "github", "other-secret"}} {
		if _, err := r.SetCurrent(pair.ctx, gitconnector.SetCredentialRequest{ConnectorID: pair.id, Token: pair.token}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.SetWorkspace(admin, gitconnector.SetWorkspaceCredentialRequest{WorkspaceID: "workspace-a", SetCredentialRequest: gitconnector.SetCredentialRequest{ConnectorID: "github", Token: "workspace-secret"}}); err != nil {
		t.Fatal(err)
	}
	first, err := r.ResolveForAgent(t.Context(), "user-a")
	if err != nil || len(first) != 2 {
		t.Fatalf("resolved count=%d err=%v", len(first), err)
	}
	if first[0].ScopeURL != "https://github.com" || first[0].Username != "x-access-token" || first[0].Token != "personal-one" || first[0].Identity == "" || first[0].Provider != gitconnector.ProviderGitHub || first[0].APIBaseURL != "https://api.github.com" ||
		first[1].ScopeURL != "https://git.example.com/team" || first[1].Username != "oauth2" || first[1].Provider != gitconnector.ProviderGitLab || first[1].APIBaseURL != "https://git.example.com/team/api/v4" {
		t.Fatal("wrong per-user credential scope, provider, apiBaseUrl, or username")
	}
	encoded, _ := json.Marshal(first)
	if strings.Contains(string(encoded), "personal") {
		t.Fatal("registry credential serialized")
	}
	if _, err := r.SetCurrent(user, gitconnector.SetCredentialRequest{ConnectorID: "github", Token: "personal-two", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	second, err := r.ResolveForAgent(t.Context(), "user-a")
	if err != nil || second[0].Token != "personal-two" || second[0].Identity == first[0].Identity {
		t.Fatal("rotation did not change current credential identity")
	}
	if _, err := r.DeleteCurrent(user, gitconnector.DeleteCredentialRequest{ConnectorID: "github", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	c, _ := repo.GetConnector(t.Context(), "gitlab")
	c.Enabled = false
	if _, err := r.Save(admin, gitconnector.SaveRequest{Connector: c, ExpectedRevision: c.Revision}); err != nil {
		t.Fatal(err)
	}
	last, err := r.ResolveForAgent(t.Context(), "user-a")
	if err != nil || len(last) != 0 {
		t.Fatal("revoked or disabled credential retained")
	}
	if got, err := r.ResolveForAgent(t.Context(), "unconfigured-user"); err != nil || len(got) != 0 {
		t.Fatal("unconfigured user received another identity")
	}
	if _, err := r.ResolveForAgent(t.Context(), ""); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatal("empty user accepted")
	}
}

func TestAgentCredentialsDoNotHideCorruptConfiguredSecret(t *testing.T) {
	repo := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	r := gitconnector.NewService(repo, keys)
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if err := r.Bootstrap(admin, gitconnector.Connector{ID: "github", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SaveCredential(t.Context(), gitconnector.EncryptedCredential{UserID: "user", ConnectorID: "github", Ciphertext: "broken", WrappedDEK: "broken", KeyVersion: keys.Version(), Configured: true}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveForAgent(t.Context(), "user"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatal("corrupt configured credential silently ignored")
	}
	// ResolveUsableForAgent skips unusable configured secrets without hiding healthy connectors.
	if err := r.Bootstrap(admin, gitconnector.Connector{ID: "gitlab", Name: "GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: "https://git.example.com/team", APIBaseURL: "https://git.example.com/team/api/v4", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	user := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user"})
	if _, err := r.SetCurrent(user, gitconnector.SetCredentialRequest{ConnectorID: "gitlab", Token: "healthy-pat"}); err != nil {
		t.Fatal(err)
	}
	usable, err := r.ResolveUsableForAgent(t.Context(), "user")
	if err != nil || len(usable) != 1 || usable[0].ScopeURL != "https://git.example.com/team" || usable[0].Token != "healthy-pat" {
		t.Fatalf("usable=%+v err=%v", usable, err)
	}
}
