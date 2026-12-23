package gitconnector_test

import (
	"context"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestGitServicePresetsFillAPIAndPreserveOverrides(t *testing.T) {
	for _, test := range []struct {
		name, base, override, want string
		provider                   gitconnector.Provider
	}{
		{"github", "https://github.com", "", "https://api.github.com", gitconnector.ProviderGitHub},
		{"github canonical port", "https://GitHub.com:443/", "", "https://api.github.com", gitconnector.ProviderGitHub},
		{"github enterprise", "https://git.company.example", "", "https://git.company.example/api/v3", gitconnector.ProviderGitHub},
		{"gitlab", "https://gitlab.com", "", "https://gitlab.com/api/v4", gitconnector.ProviderGitLab},
		{"gitlab subpath", "https://git.company.example/gitlab/", "", "https://git.company.example/gitlab/api/v4", gitconnector.ProviderGitLab},
		{"explicit override", "https://git.company.example", "https://git.company.example/custom", "https://git.company.example/custom", gitconnector.ProviderGitLab},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := gitconnector.CanonicalConnector(gitconnector.Connector{ID: "git-test", Name: "Git", Provider: test.provider, BaseURL: test.base, APIBaseURL: test.override, Enabled: true})
			if err != nil || got.APIBaseURL != test.want {
				t.Fatalf("API = %q, error = %v; want %q", got.APIBaseURL, err, test.want)
			}
		})
	}
}

func TestBootstrapDefaultsCreatesDisabledServices(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	registry := gitconnector.NewService(repository, nil)
	if err := registry.BootstrapDefaults(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"github-com", "gitlab-com"} {
		connector, err := repository.GetConnector(t.Context(), id)
		if err != nil || connector.Enabled || connector.Revision != 1 {
			t.Errorf("preset %s = %#v, %v", id, connector, err)
		}
	}
}

func TestBootstrapDefaultsPreservesAdministratorChanges(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(repository, keys)
	if err := registry.BootstrapDefaults(t.Context()); err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	for _, id := range []string{"github-com", "gitlab-com"} {
		connector, err := repository.GetConnector(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		connector.Enabled = true
		connector.BaseURL = "https://" + id + ".example.com"
		connector.APIBaseURL = "https://" + id + ".example.com/custom-api"
		connector, err = registry.Save(admin, gitconnector.SaveRequest{Connector: connector, ExpectedRevision: connector.Revision})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: id, Token: "user-token"}); err != nil {
			t.Fatal(err)
		}
		if id == "gitlab-com" {
			connector.Enabled = false
			if _, err := registry.Save(admin, gitconnector.SaveRequest{Connector: connector, ExpectedRevision: connector.Revision}); err != nil {
				t.Fatal(err)
			}
		}
	}
	before, err := repository.ListConnectors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := repository.ListCredentials(t.Context(), "user-a")
	if err != nil {
		t.Fatal(err)
	}
	restarted := gitconnector.NewService(repository, keys)
	if err := restarted.BootstrapDefaults(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, want := range before {
		got, err := repository.GetConnector(t.Context(), want.ID)
		if err != nil || got != want {
			t.Errorf("connector after restart = %#v, %v; want %#v", got, err, want)
		}
	}
	for _, want := range credentials {
		got, err := repository.GetCredential(t.Context(), want.UserID, want.ConnectorID, 0)
		if err != nil || got != want {
			t.Errorf("credential for %s changed after restart: %v", want.ConnectorID, err)
		}
	}
}

func TestBootstrapDefaultsPreservesExistingServices(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	registry := gitconnector.NewService(repository, nil)
	existing := gitconnector.Connector{ID: "github-com", Name: "Company GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://git.company.example", Enabled: false}
	if err := registry.Bootstrap(t.Context(), existing); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := registry.BootstrapDefaults(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	github, err := repository.GetConnector(t.Context(), "github-com")
	if err != nil || github.Name != existing.Name || github.Enabled || github.Revision != 1 {
		t.Fatalf("existing GitHub changed: %#v, %v", github, err)
	}
	gitlab, err := repository.GetConnector(t.Context(), "gitlab-com")
	if err != nil || gitlab.APIBaseURL != "https://gitlab.com/api/v4" || gitlab.Revision != 1 {
		t.Fatalf("GitLab preset = %#v, %v", gitlab, err)
	}
}
