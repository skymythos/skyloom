package integrations

import (
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestAgentGitCredentialCompositionUsesAuthenticatedUser(t *testing.T) {
	t.Parallel()
	keys, err := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys)
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	if err := registry.Bootstrap(admin, gitconnector.Connector{ID: "github", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "owner"}
	if _, err := registry.SetCurrent(iam.WithPrincipal(t.Context(), owner), gitconnector.SetCredentialRequest{ConnectorID: "github", Token: "test-personal-secret"}); err != nil {
		t.Fatal(err)
	}
	resolve := AgentGitCredentials(registry)
	got, err := resolve(t.Context(), owner)
	if err != nil || len(got) != 1 || got[0].Token != "test-personal-secret" || got[0].ScopeURL != "https://github.com" || got[0].Username != "x-access-token" || got[0].Identity != "github:1:1" {
		t.Fatal("composition lost current personal credential or scope")
	}
	if other, err := resolve(t.Context(), iam.Principal{SubjectID: "other"}); err != nil || len(other) != 0 {
		t.Fatal("composition crossed user boundary")
	}
	// An unusable credential for one connector must not block other healthy credentials or chat sends.
	if err := registry.Bootstrap(admin, gitconnector.Connector{ID: "gitlab", Name: "GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: "https://gitlab.example.com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	repo2 := gitconnectortest.NewMemoryRepository()
	r2 := gitconnector.NewService(repo2, keys)
	_ = r2.Bootstrap(admin, gitconnector.Connector{ID: "github", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true})
	_ = r2.Bootstrap(admin, gitconnector.Connector{ID: "gitlab", Name: "GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: "https://gitlab.example.com", Enabled: true})
	if _, err := r2.SetCurrent(iam.WithPrincipal(t.Context(), owner), gitconnector.SetCredentialRequest{ConnectorID: "gitlab", Token: "healthy-lab-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo2.SaveCredential(t.Context(), gitconnector.EncryptedCredential{UserID: "owner", ConnectorID: "github", Ciphertext: "corrupt", WrappedDEK: "corrupt", KeyVersion: keys.Version(), Configured: true}, 0); err != nil {
		t.Fatal(err)
	}
	got2, err := AgentGitCredentials(r2)(t.Context(), owner)
	if err != nil || len(got2) != 1 || got2[0].Token != "healthy-lab-secret" {
		t.Fatalf("expected healthy credential despite corrupt sibling: got=%+v err=%v", got2, err)
	}
}
