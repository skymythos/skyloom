package gitconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const publicationHead = "1234567890123456789012345678901234567890"

func publicationResponse(provider gitconnector.Provider, head, branch, base, repository string) string {
	if provider == gitconnector.ProviderGitHub {
		return fmt.Sprintf(`{"number":7,"html_url":"https://example.com/%s/pull/7","title":"Change","state":"open","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","head":{"ref":%q,"sha":%q},"base":{"ref":%q,"repo":{"full_name":%q}}}`, repository, branch, head, base, repository)
	}
	return fmt.Sprintf(`{"iid":7,"web_url":"https://example.com/%s/-/merge_requests/7","title":"Change","state":"opened","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","source_branch":%q,"target_branch":%q,"sha":%q,"source_project_id":42,"target_project_id":42}`, repository, branch, base, head)
}

func TestGitLabPublicationRequiresRegisteredSourceAndTargetProject(t *testing.T) {
	for _, test := range []struct {
		name                         string
		list                         string
		createdSource, createdTarget int
		wantPosts                    int
		wantError                    bool
	}{
		{"fork only", "fork", 42, 42, 1, false},
		{"fork and registered", "fork,registered", 42, 42, 0, false},
		{"wrong target and registered", "wrong-target,registered", 42, 42, 0, false},
		{"created fork", "", 99, 42, 1, true},
		{"created wrong target", "", 42, 99, 1, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			posts := 0
			registered := gitLabPublicationPayload(42, 42, "a/b")
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.EscapedPath() == "/projects/a%2Fb":
					_, _ = fmt.Fprint(w, `{"id":42,"path_with_namespace":"a/b"}`)
				case strings.Contains(r.URL.Path, "/branches/"):
					_, _ = fmt.Fprintf(w, `{"commit":{"id":%q}}`, publicationHead)
				case r.Method == http.MethodGet:
					var entries []string
					for candidate := range strings.SplitSeq(test.list, ",") {
						switch candidate {
						case "fork":
							entries = append(entries, gitLabPublicationPayload(99, 42, "a/b"))
						case "wrong-target":
							entries = append(entries, gitLabPublicationPayload(42, 99, "a/b"))
						case "registered":
							entries = append(entries, registered)
						}
					}
					_, _ = fmt.Fprint(w, "["+strings.Join(entries, ",")+"]")
				case r.Method == http.MethodPost:
					posts++
					w.WriteHeader(http.StatusCreated)
					_, _ = fmt.Fprint(w, gitLabPublicationPayload(test.createdSource, test.createdTarget, "a/b"))
				}
			}))
			defer server.Close()
			registry, credential := publicationRegistry(server, gitconnector.ProviderGitLab)
			got, err := registry.CreateMergeRequest(t.Context(), credential, gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/a/b.git", Branch: "skybot/thread", BaseBranch: "main", Head: publicationHead, Title: "Change"})
			if (err != nil) != test.wantError || posts != test.wantPosts {
				t.Fatalf("state=%+v err=%v posts=%d wantPosts=%d", got, err, posts, test.wantPosts)
			}
			if !test.wantError && got.Number != 7 {
				t.Fatalf("missing real MR: %+v", got)
			}
		})
	}
}

func gitLabPublicationPayload(source, target int, repository string) string {
	payload := publicationResponse(gitconnector.ProviderGitLab, publicationHead, "skybot/thread", "main", repository)
	payload = strings.Replace(payload, `"source_project_id":42`, fmt.Sprintf(`"source_project_id":%d`, source), 1)
	return strings.Replace(payload, `"target_project_id":42`, fmt.Sprintf(`"target_project_id":%d`, target), 1)
}

func TestGitLabPublicationUsesInstallationRelativeProjectForHead(t *testing.T) {
	var paths []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		switch r.URL.EscapedPath() {
		case "/git/api/v4/projects/team%2Frepo":
			_, _ = fmt.Fprint(w, `{"id":42,"path_with_namespace":"team/repo"}`)
		case "/git/api/v4/projects/team%2Frepo/repository/branches/skybot%2Fthread":
			_, _ = fmt.Fprintf(w, `{"commit":{"id":%q}}`, publicationHead)
		case "/git/api/v4/projects/team%2Frepo/merge_requests":
			_, _ = fmt.Fprint(w, "["+gitLabPublicationPayload(42, 42, "git/team/repo")+"]")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	registry, credential := publicationRegistry(server, gitconnector.ProviderGitLab)
	credential.BaseURL, credential.APIBaseURL = "https://example.com/git", server.URL+"/git/api/v4"
	got, err := registry.CreateMergeRequest(t.Context(), credential, gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/git/team/repo.git", Branch: "skybot/thread", BaseBranch: "main", Head: publicationHead, Title: "Change"})
	if err != nil || got.Repository != "team/repo" || got.URL != "https://example.com/git/team/repo/-/merge_requests/7" || len(paths) != 3 {
		t.Fatalf("state=%+v err=%v paths=%v", got, err, paths)
	}
}

func TestCreateMergeRequestPinsBranchesAndReusesPublishedRequest(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		t.Run(string(provider), func(t *testing.T) {
			created, posts := false, 0
			payload := publicationResponse(provider, publicationHead, "skybot/thread", "release/next", "a/b")
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if provider == gitconnector.ProviderGitHub && r.Header.Get("Authorization") != "Bearer publication-secret" || provider == gitconnector.ProviderGitLab && r.Header.Get("Authorization") != "Bearer publication-secret" {
					t.Error("missing current user credential")
				}
				if provider == gitconnector.ProviderGitLab && r.URL.EscapedPath() == "/projects/a%2Fb" {
					_, _ = fmt.Fprint(w, `{"id":42,"path_with_namespace":"a/b"}`)
					return
				}
				if strings.Contains(r.URL.Path, "/branches/") {
					_, _ = fmt.Fprintf(w, `{"commit":{"sha":%q,"id":%q}}`, publicationHead, publicationHead)
					return
				}
				if r.Method == http.MethodGet {
					if provider == gitconnector.ProviderGitHub && (r.URL.Query().Get("head") != "a:skybot/thread" || r.URL.Query().Get("base") != "release/next") {
						t.Error("GitHub lookup changed publication scope")
					}
					if provider == gitconnector.ProviderGitLab && (r.URL.Query().Get("source_branch") != "skybot/thread" || r.URL.Query().Get("target_branch") != "release/next") {
						t.Error("GitLab lookup changed publication scope")
					}
					if created {
						_, _ = fmt.Fprint(w, "["+payload+"]")
					} else {
						_, _ = fmt.Fprint(w, "[]")
					}
					return
				}
				posts++
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["title"] != "Change" {
					t.Error("invalid publication body")
				}
				if provider == gitconnector.ProviderGitHub && (body["head"] != "skybot/thread" || body["base"] != "release/next" || body["draft"] != false) {
					t.Error("GitHub create changed publication scope")
				}
				if provider == gitconnector.ProviderGitLab && (body["source_branch"] != "skybot/thread" || body["target_branch"] != "release/next") {
					t.Error("GitLab create changed publication scope")
				}
				created = true
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(w, payload)
			}))
			defer server.Close()
			registry, credential := publicationRegistry(server, provider)
			publication := gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/a/b.git", Branch: "skybot/thread", BaseBranch: "release/next", Head: publicationHead, Title: "Change", Body: "Verified"}
			for range 2 {
				state, err := registry.CreateMergeRequest(t.Context(), credential, publication)
				if err != nil || state.Number != 7 || state.Provider != provider || !strings.Contains(state.URL, "/7") {
					t.Fatalf("publication=%+v err=%v", state, err)
				}
			}
			if posts != 1 {
				t.Fatalf("created %d requests", posts)
			}
		})
	}
}

func publicationRegistry(server *httptest.Server, provider gitconnector.Provider) (*gitconnector.Registry, gitconnector.ResolvedCredential) {
	return gitconnector.NewHTTPClientRegistry(server.Client()), gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: provider, RepositoryAuthority: "example.com:443"}, BaseURL: "https://example.com", APIBaseURL: server.URL, Secret: "publication-secret"}
}

func TestCreateMergeRequestRejectsWrongRevisionScopeAndFailures(t *testing.T) {
	for _, test := range []struct {
		name, head, branch, base, repository string
		status                               int
		want                                 error
	}{
		{"moved head", strings.Repeat("f", 40), "skybot/thread", "main", "a/b", 200, gitconnector.ErrRevisionConflict},
		{"foreign branch", publicationHead, "skybot/other", "main", "a/b", 200, gitconnector.ErrRevisionConflict},
		{"foreign base", publicationHead, "skybot/thread", "other", "a/b", 200, gitconnector.ErrRevisionConflict},
		{"foreign repo", publicationHead, "skybot/thread", "main", "evil/repo", 200, gitconnector.ErrRemoteUnavailable},
		{"denied", publicationHead, "skybot/thread", "main", "a/b", 403, gitconnector.ErrRemoteUnauthorized},
		{"throttled", publicationHead, "skybot/thread", "main", "a/b", 429, gitconnector.ErrMergeRequestRateLimited},
		{"redirect", publicationHead, "skybot/thread", "main", "a/b", 302, gitconnector.ErrRemoteUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Error("must not create on failed validation")
				}
				if strings.Contains(r.URL.Path, "/branches/") {
					_, _ = fmt.Fprintf(w, `{"commit":{"sha":%q}}`, publicationHead)
					return
				}
				w.WriteHeader(test.status)
				_, _ = fmt.Fprint(w, "["+publicationResponse(gitconnector.ProviderGitHub, test.head, test.branch, test.base, test.repository)+"]")
			}))
			defer server.Close()
			registry, credential := publicationRegistry(server, gitconnector.ProviderGitHub)
			_, err := registry.CreateMergeRequest(context.Background(), credential, gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/a/b", Branch: "skybot/thread", BaseBranch: "main", Head: publicationHead, Title: "Change"})
			if !errors.Is(err, test.want) || strings.Contains(err.Error(), credential.Secret) {
				t.Fatalf("err=%v want=%v", err, test.want)
			}
		})
	}
}

func TestCreateMergeRequestDoesNotSendCredentialsOnRedirect(t *testing.T) {
	received := false
	destination := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received = true }))
	defer destination.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	registry, credential := publicationRegistry(source, gitconnector.ProviderGitHub)
	publication := gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/a/b", Branch: "skybot/thread", BaseBranch: "main", Head: publicationHead, Title: "Change"}
	if _, err := registry.CreateMergeRequest(t.Context(), credential, publication); err == nil || received || strings.Contains(err.Error(), credential.Secret) {
		t.Fatalf("redirect followed=%v err=%v", received, err)
	}
	credential.Secret = ""
	if _, err := registry.CreateMergeRequest(t.Context(), credential, publication); !errors.Is(err, gitconnector.ErrInvalid) {
		t.Fatalf("missing credential accepted: %v", err)
	}
	credential.Secret = "publication-secret"
	publication.BaseBranch = publication.Branch
	if _, err := registry.CreateMergeRequest(t.Context(), credential, publication); !errors.Is(err, gitconnector.ErrInvalid) {
		t.Fatalf("same branch accepted: %v", err)
	}
}
