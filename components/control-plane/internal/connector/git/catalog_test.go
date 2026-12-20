package gitconnector_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestGitHubRemoteRepositoryAndBranchCatalog(t *testing.T) {
	var requests int
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		if request.Header.Get("Authorization") != "Bearer user-token" {
			t.Fatalf("Authorization = %q", request.Header.Get("Authorization"))
		}
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.EscapedPath() {
		case "/user/repos":
			_, _ = writer.Write([]byte(`[{"full_name":"SkyMythos-ai/fusion-harness","html_url":"https://github.example.com/SkyMythos-ai/fusion-harness","default_branch":"main","private":true}]`))
		case "/repos/SkyMythos-ai/fusion-harness/branches":
			_, _ = writer.Write([]byte(`[{"name":"main","protected":true},{"name":"develop","protected":false}]`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	registry, member := catalogRegistry(t, gitconnector.Connector{ID: "github-company", Name: "Company GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.example.com", APIBaseURL: server.URL, Enabled: true}, server.Client())
	repositories, err := registry.ListRemoteRepositories(member, "github-company")
	if err != nil || len(repositories) != 1 {
		t.Fatalf("ListRemoteRepositories() = %#v, %v", repositories, err)
	}
	if repositories[0].CloneURL != "https://github.example.com/SkyMythos-ai/fusion-harness.git" || repositories[0].DefaultBranch != "main" || !repositories[0].Private {
		t.Fatalf("repository = %#v", repositories[0])
	}
	branches, err := registry.ListRemoteBranches(member, "github-company", "SkyMythos-ai/fusion-harness")
	if err != nil || len(branches) != 2 || branches[0].Name != "main" || !branches[0].Protected {
		t.Fatalf("ListRemoteBranches() = %#v, %v", branches, err)
	}
	if requests != 2 {
		t.Fatalf("requests = %d", requests)
	}
}

func TestGitHubAndGitLabIssueMetadataUsesCurrentCredentialAndConfiguredAuthority(t *testing.T) {
	for _, test := range []struct {
		name, issueWebPath, issuePath, response, wantRepository, wantKey string
		provider                                                         gitconnector.Provider
	}{
		{name: "github", provider: gitconnector.ProviderGitHub, issueWebPath: "/SkyMythos-ai/fusion-harness/issues/42", issuePath: "/repos/SkyMythos-ai/fusion-harness/issues/42", response: `{"title":"Fix session restore","state":"open"}`, wantRepository: "SkyMythos-ai/fusion-harness", wantKey: "42"},
		{name: "gitlab", provider: gitconnector.ProviderGitLab, issueWebPath: "/platform/services/api/-/issues/17", issuePath: "/api/v4/projects/platform%2Fservices%2Fapi/issues/17", response: `{"title":"Fix release gate","state":"opened"}`, wantRepository: "platform/services/api", wantKey: "17"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.EscapedPath() != test.issuePath {
					t.Fatalf("path = %q", request.URL.EscapedPath())
				}
				if test.provider == gitconnector.ProviderGitHub && request.Header.Get("Authorization") != "Bearer user-token" {
					t.Fatalf("Authorization = %q", request.Header.Get("Authorization"))
				}
				if test.provider == gitconnector.ProviderGitLab && request.Header.Get("Authorization") != "Bearer user-token" {
					t.Fatalf("PRIVATE-TOKEN = %q", request.Header.Get("Authorization"))
				}
				_, _ = writer.Write([]byte(test.response))
			}))
			defer server.Close()
			baseURL := server.URL
			apiBaseURL := server.URL
			if test.provider == gitconnector.ProviderGitLab {
				apiBaseURL += "/api/v4"
			}
			registry, member := catalogRegistry(t, gitconnector.Connector{ID: test.name + "-company", Name: test.name, Provider: test.provider, BaseURL: baseURL, APIBaseURL: apiBaseURL, Enabled: true}, server.Client())
			issue, err := registry.GetRemoteIssue(member, test.name+"-company", server.URL+test.issueWebPath)
			if err != nil || issue.Title == "" || issue.Repository != test.wantRepository || issue.Key != test.wantKey {
				t.Fatalf("GetRemoteIssue() = %#v, %v", issue, err)
			}
		})
	}
}

func TestIssueMetadataRejectsURLOutsideConfiguredConnectorAuthority(t *testing.T) {
	registry, member := catalogRegistry(t, gitconnector.Connector{ID: "github-company", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.example.com", APIBaseURL: "https://api.github.example.com", Enabled: true}, http.DefaultClient)
	if _, err := registry.GetRemoteIssue(member, "github-company", "https://evil.example/SkyMythos-ai/fusion-harness/issues/42"); !errors.Is(err, gitconnector.ErrInvalid) {
		t.Fatalf("GetRemoteIssue() error = %v", err)
	}
}

func TestReadFilesAtFrozenRevisionForGitHubAndGitLab(t *testing.T) {
	revision := strings.Repeat("a", 40)
	for _, test := range []struct {
		name                  string
		provider              gitconnector.Provider
		repository, apiPrefix string
	}{
		{"github", gitconnector.ProviderGitHub, "https://github.example/SkyMythos-ai/fusion-harness.git", ""},
		{"gitlab", gitconnector.ProviderGitLab, "https://gitlab.example/platform/services/api.git", "/api/v4"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("ref") != revision {
					t.Fatalf("ref=%q", r.URL.Query().Get("ref"))
				}
				if strings.Contains(r.URL.Path, ".java-version") {
					if test.provider == gitconnector.ProviderGitHub {
						encoded := base64.StdEncoding.EncodeToString([]byte("21\n"))
						fmt.Fprintf(w, `{"type":"file","encoding":"base64","content":%q}`, encoded)
					} else {
						_, _ = w.Write([]byte("21\n"))
					}
					return
				}
				http.NotFound(w, r)
			}))
			defer server.Close()
			files, err := gitconnector.ReadFilesAtRevision(t.Context(), gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: test.provider}, APIBaseURL: server.URL + test.apiPrefix, Secret: "token"}, test.repository, revision, []string{".java-version", ".python-version"}, server.Client())
			if err != nil || string(files[".java-version"]) != "21\n" {
				t.Fatalf("files=%q err=%v", files, err)
			}
			if _, ok := files[".python-version"]; ok {
				t.Fatal("missing file must be omitted")
			}
		})
	}
}

func TestReadFilesAtFrozenRevisionOmitsAuthorizationForAnonymousPublicGit(t *testing.T) {
	revision := strings.Repeat("a", 40)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if authorization := request.Header.Get("Authorization"); authorization != "" {
			t.Fatalf("Authorization = %q", authorization)
		}
		_, _ = writer.Write([]byte("21\n"))
	}))
	defer server.Close()
	credential := gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: gitconnector.ProviderGitHub}, RawBaseURL: server.URL, Anonymous: true}
	files, err := gitconnector.ReadFilesAtRevision(t.Context(), credential, "https://github.example/SkyMythos-ai/fusion-harness.git", revision, []string{".java-version"}, server.Client())
	if err != nil || string(files[".java-version"]) != "21\n" {
		t.Fatalf("files=%q err=%v", files, err)
	}
}

func TestReadFilesAtFrozenRevisionRejectsUnsafeOrOversizedInput(t *testing.T) {
	credential := gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: gitconnector.ProviderGitHub}, APIBaseURL: "https://api.github.example"}
	if _, err := gitconnector.ReadFilesAtRevision(t.Context(), credential, "https://github.example/SkyMythos-ai/fusion-harness.git", strings.Repeat("a", 40), []string{"../secret"}, nil); !errors.Is(err, gitconnector.ErrInvalid) {
		t.Fatalf("unsafe=%v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		encoded := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", gitconnector.RepositoryFileLimit+1)))
		fmt.Fprintf(w, `{"type":"file","encoding":"base64","content":%q}`, encoded)
	}))
	defer server.Close()
	credential.APIBaseURL = server.URL
	if _, err := gitconnector.ReadFilesAtRevision(t.Context(), credential, "https://github.example/SkyMythos-ai/fusion-harness.git", strings.Repeat("a", 40), []string{".java-version"}, server.Client()); err == nil {
		t.Fatal("oversize must fail")
	}
}

func TestGitLabRemoteRepositoryAndBranchCatalog(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer user-token" {
			t.Fatalf("PRIVATE-TOKEN = %q", request.Header.Get("Authorization"))
		}
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.EscapedPath() {
		case "/api/v4/projects":
			_, _ = writer.Write([]byte(`[{"path_with_namespace":"platform/services/api","web_url":"https://gitlab.example.com/platform/services/api","default_branch":"develop","visibility":"internal"}]`))
		case "/api/v4/projects/platform%2Fservices%2Fapi/repository/branches":
			_, _ = writer.Write([]byte(`[{"name":"develop","protected":true}]`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	registry, member := catalogRegistry(t, gitconnector.Connector{ID: "gitlab-company", Name: "Company GitLab", Provider: gitconnector.ProviderGitLab, BaseURL: server.URL, APIBaseURL: server.URL + "/api/v4", Enabled: true}, server.Client())
	repositories, err := registry.ListRemoteRepositories(member, "gitlab-company")
	if err != nil || len(repositories) != 1 || repositories[0].FullName != "platform/services/api" || repositories[0].DefaultBranch != "develop" {
		t.Fatalf("ListRemoteRepositories() = %#v, %v", repositories, err)
	}
	branches, err := registry.ListRemoteBranches(member, "gitlab-company", "platform/services/api")
	if err != nil || len(branches) != 1 || branches[0].Name != "develop" {
		t.Fatalf("ListRemoteBranches() = %#v, %v", branches, err)
	}
}

func TestRemoteCatalogRejectsMissingAndRemoteRejectedCredentials(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusUnauthorized) }))
	defer server.Close()
	repository := gitconnectortest.NewMemoryRepository()
	keys, _ := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	registry := gitconnector.NewService(repository, keys, gitconnector.WithHTTPClient(server.Client()))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if err := registry.Bootstrap(admin, gitconnector.Connector{ID: "github-company", Name: "Company GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.example.com", APIBaseURL: server.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	if _, err := registry.ListRemoteRepositories(member, "github-company"); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
		t.Fatalf("missing credential error = %v", err)
	}
	if _, err := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: "github-company", Token: "rejected-token"}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.ListRemoteRepositories(member, "github-company"); !errors.Is(err, gitconnector.ErrRemoteUnauthorized) {
		t.Fatalf("rejected credential error = %v", err)
	}
}

func TestResolveRevisionFreezesGitHubAndGitLabBranches(t *testing.T) {
	tests := []struct {
		name       string
		provider   gitconnector.Provider
		path       string
		response   string
		wantHeader string
		wantValue  string
	}{
		{name: "github", provider: gitconnector.ProviderGitHub, path: "/repos/SkyMythos-ai/fusion-harness/branches/main", response: `{"commit":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}`, wantHeader: "Bearer member-token", wantValue: strings.Repeat("a", 40)},
		{name: "gitlab", provider: gitconnector.ProviderGitLab, path: "/api/v4/projects/platform%2Fservices%2Fapi/repository/branches/develop", response: `{"commit":{"id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}`, wantHeader: "member-token", wantValue: strings.Repeat("b", 40)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.EscapedPath() != test.path {
					t.Fatalf("path = %q, want %q", request.URL.EscapedPath(), test.path)
				}
				header := request.Header.Get("Authorization")
				if test.provider == gitconnector.ProviderGitLab {
					header = strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
				}
				if header != test.wantHeader {
					t.Fatalf("credential header = %q", header)
				}
				_, _ = writer.Write([]byte(test.response))
			}))
			t.Cleanup(server.Close)
			repository := "https://github.example/SkyMythos-ai/fusion-harness.git"
			branch := "main"
			apiBase := server.URL
			if test.provider == gitconnector.ProviderGitLab {
				repository = "https://gitlab.example/platform/services/api.git"
				branch = "develop"
				apiBase += "/api/v4"
			}
			revision, err := gitconnector.ResolveRevision(t.Context(), gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: test.provider}, APIBaseURL: apiBase, Secret: "member-token"}, repository, branch, server.Client())
			if err != nil || revision != test.wantValue {
				t.Fatalf("ResolveRevision() = %q, %v", revision, err)
			}
		})
	}
}

func catalogRegistry(t *testing.T, connector gitconnector.Connector, client gitconnector.HTTPClient) (*gitconnector.Registry, context.Context) {
	t.Helper()
	repository := gitconnectortest.NewMemoryRepository()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(repository, keys, gitconnector.WithHTTPClient(client))
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if err := registry.Bootstrap(admin, connector); err != nil {
		t.Fatal(err)
	}
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "user-a"})
	if _, err := registry.SetCurrent(member, gitconnector.SetCredentialRequest{ConnectorID: connector.ID, Token: "user-token"}); err != nil {
		t.Fatal(err)
	}
	return registry, member
}
