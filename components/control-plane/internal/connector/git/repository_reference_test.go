package gitconnector_test

import (
	"errors"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRepositoryReferencesMatchConfiguredAuthorityAndInstallation(t *testing.T) {
	tests := []struct{ base, reference, want string }{
		{"https://git.example", "https://git.example/team/repo.git", "team/repo"},
		{"https://git.example", "git@git.example:team/repo.git", "team/repo"},
		{"https://git.example", "ssh://git@git.example:22/team/repo.git", "team/repo"},
		{"https://git.example/git", "https://git.example/git/team/repo", "team/repo"},
		{"http://git.example:8080/git", "http://git.example:8080/git/team/repo.git", "team/repo"},
		{"https://git.example/git", "https://git.example/team/repo", ""},
		{"https://git.example", "http://git.example/team/repo", ""},
		{"https://git.example", "https://user:token@git.example/team/repo", ""},
		{"https://git.example", "https://git.example/team/repo?token=x", ""},
		{"https://git.example", "https://git.example/team/repo#x", ""},
		{"https://git.example", "ssh://git:token@git.example/team/repo", ""},
		{"https://git.example", "ssh://other@git.example/team/repo", ""},
		{"https://git.example", "https://other.example/team/repo", ""},
		{"https://git.example:8443", "https://git.example/team/repo", ""},
		{"https://git.example", "https://git.example/team/../repo", ""},
	}
	for _, tt := range tests {
		t.Run(tt.reference, func(t *testing.T) {
			got, err := gitconnector.RepositoryReferencePath(gitconnector.Connector{BaseURL: tt.base}, tt.reference)
			if tt.want == "" {
				if !errors.Is(err, gitconnector.ErrInvalid) {
					t.Fatalf("got %q, %v", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestResolveRemoteRepositoryUsesCurrentCredentialAndCanonicalProviderIdentity(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		t.Run(string(provider), func(t *testing.T) {
			status := http.StatusOK
			calls := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if provider == gitconnector.ProviderGitHub && (r.Header.Get("Authorization") != "Bearer user-token" || r.URL.Path != "/repos/team/repo") {
					t.Errorf("unexpected GitHub request: %s", r.URL)
				}
				if provider == gitconnector.ProviderGitLab && (r.Header.Get("Authorization") != "Bearer user-token" || r.URL.EscapedPath() != "/api/v4/projects/team%2Frepo") {
					t.Errorf("unexpected GitLab request: %s", r.URL)
				}
				w.WriteHeader(status)
				if provider == gitconnector.ProviderGitHub {
					_, _ = w.Write([]byte(`{"full_name":"team/canonical","default_branch":"main","private":true}`))
				} else {
					_, _ = w.Write([]byte(`{"path_with_namespace":"team/canonical","default_branch":"main","visibility":"private"}`))
				}
			}))
			defer server.Close()
			apiBase := server.URL
			if provider == gitconnector.ProviderGitLab {
				apiBase += "/api/v4"
			}
			registry, member := catalogRegistry(t, gitconnector.Connector{ID: "company", Name: "Company", Provider: provider, BaseURL: server.URL, APIBaseURL: apiBase, Enabled: true}, server.Client())
			got, err := registry.ResolveRemoteRepository(member, "company", server.URL+"/team/repo.git")
			if err != nil || got.FullName != "team/canonical" || got.CloneURL != server.URL+"/team/canonical.git" || !got.Private {
				t.Fatalf("got %#v, %v", got, err)
			}
			status = http.StatusForbidden
			if _, err = registry.ResolveRemoteRepository(member, "company", server.URL+"/team/repo"); !errors.Is(err, gitconnector.ErrRemoteUnauthorized) {
				t.Fatalf("denied: %v", err)
			}
			status = http.StatusNotFound
			if _, err = registry.ResolveRemoteRepository(member, "company", server.URL+"/team/repo"); err == nil {
				t.Fatal("nonexistent repository accepted")
			}
			if _, err = registry.ResolveRemoteRepository(member, "company", "https://other.example/team/repo"); !errors.Is(err, gitconnector.ErrInvalid) || calls != 3 {
				t.Fatalf("foreign reference made remote request: calls=%d err=%v", calls, err)
			}
		})
	}
}
