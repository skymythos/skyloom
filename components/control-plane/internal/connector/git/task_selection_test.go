package gitconnector_test

import (
	"context"
	"errors"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func gitAliasRegistry(t *testing.T) (*gitconnector.Registry, context.Context) {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys)
	for _, id := range []string{"first", "second"} {
		if err := registry.Bootstrap(t.Context(), gitconnector.Connector{ID: id, Name: id, Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	return registry, iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "user-a"})
}

func TestAutomaticGitSelectionUsesCurrentUserAuthorization(t *testing.T) {
	registry, user := gitAliasRegistry(t)
	if _, err := registry.SetCurrent(user, gitconnector.SetCredentialRequest{ConnectorID: "second", Token: "user-token"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolveForTask(t.Context(), "user-a", "https://github.com/org/repo.git", nil)
	if err != nil || resolved.ConnectorID != "second" || resolved.Secret != "user-token" {
		t.Fatalf("authorized connection was not selected: %s, %v", resolved.ConnectorID, err)
	}
	if _, err := registry.ResolveForTask(t.Context(), "user-b", "https://github.com/org/repo.git", nil); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("another user's credential was selected: %v", err)
	}
}

func TestAutomaticGitSelectionRejectsAmbiguousAccountsAndHonorsExplicitSelection(t *testing.T) {
	registry, user := gitAliasRegistry(t)
	for _, id := range []string{"first", "second"} {
		if _, err := registry.SetCurrent(user, gitconnector.SetCredentialRequest{ConnectorID: id, Token: "token-" + id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := registry.ResolveForTask(t.Context(), "user-a", "https://github.com/org/repo.git", nil); !errors.Is(err, gitconnector.ErrConnectionAmbiguous) {
		t.Fatalf("ambiguous credentials silently selected: %v", err)
	}
	resolved, err := registry.ResolveForTask(t.Context(), "user-a", "https://github.com/org/repo.git", &gitconnector.Selection{ConnectorID: "second"})
	if err != nil || resolved.ConnectorID != "second" {
		t.Fatalf("explicit selection = %s, %v", resolved.ConnectorID, err)
	}
}
