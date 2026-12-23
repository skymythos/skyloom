package application

import (
	"context"
	"errors"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
	httpplatformconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/platformconfig"
)

func TestGitOAuthUsesCurrentPersistedConsoleAddress(t *testing.T) {
	t.Parallel()
	base := "https://fusion.example/console/"
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), testKeyProvider(t), gitOAuthServiceOption(func(context.Context) (string, error) { return base, nil }))
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	for _, value := range []string{base, "https://new-fusion.example"} {
		base = value
		status, err := registry.OAuthConfigStatus(admin, "new-connector")
		want := value
		if want[len(want)-1] == '/' {
			want = want[:len(want)-1]
		}
		if err != nil || status.RedirectURI != want+httpplatformconfig.GitOAuthCallbackPath {
			t.Fatalf("OAuth callback did not follow the persisted platform address: %v", err)
		}
	}
}

func TestGitOAuthDoesNotInventMissingConsoleAddress(t *testing.T) {
	t.Parallel()
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	for _, resolver := range []func(context.Context) (string, error){nil, func(context.Context) (string, error) { return "", nil }, func(context.Context) (string, error) { return "", errors.New("address unavailable") }} {
		registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), testKeyProvider(t), gitOAuthServiceOption(resolver))
		status, err := registry.OAuthConfigStatus(admin, "new-connector")
		if err != nil || status.RedirectURI != "" {
			t.Fatalf("missing platform address must have no OAuth callback: %v", err)
		}
	}
}
