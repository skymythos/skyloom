package gitconnector_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"testing"
	"time"
)

func TestReadMergeRequest(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		t.Run(string(provider), func(t *testing.T) {
			status := 200
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("unexpected method: %s", r.Method)
				}
				if provider == gitconnector.ProviderGitHub {
					if r.URL.EscapedPath() != "/repos/a/b/pulls/1" || r.Header.Get("Authorization") != "Bearer token" {
						t.Errorf("unexpected GitHub request: %s", r.URL.EscapedPath())
					}
				} else {
					if r.URL.EscapedPath() != "/projects/a%2Fb/merge_requests/1" || r.Header.Get("Authorization") != "Bearer token" {
						t.Errorf("unexpected GitLab request: %s", r.URL.EscapedPath())
					}
				}
				if status != 200 {
					w.WriteHeader(status)
					return
				}
				if provider == gitconnector.ProviderGitHub {
					_, _ = fmt.Fprint(w, `{"number":1,"html_url":"https://example.com/a/b/pull/1","title":"test","state":"open","created_at":"2024-01-01T00:00:00Z","updated_at":"2024-01-01T00:00:00Z","base":{"repo":{"full_name":"a/b"}}}`)
				} else {
					_, _ = fmt.Fprint(w, `{"iid":1,"web_url":"https://example.com/a/b/-/merge_requests/1","title":"test","state":"opened","created_at":"2024-01-01T00:00:00Z","updated_at":"2024-01-01T00:00:00Z"}`)
				}
			}))
			defer server.Close()
			credential := gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: provider, RepositoryAuthority: "example.com:443"}, BaseURL: "https://example.com", APIBaseURL: server.URL, Secret: "token"}
			registry := gitconnector.NewHTTPClientRegistry(server.Client())
			got, err := registry.ReadMergeRequest(context.Background(), credential, "https://example.com/a/b", 1)
			if err != nil || got.State != "open" {
				t.Fatalf("got %+v %v", got, err)
			}
			for code, want := range map[int]error{401: gitconnector.ErrRemoteUnauthorized, 403: gitconnector.ErrRemoteUnauthorized, 404: gitconnector.ErrMergeRequestNotFound, 429: gitconnector.ErrMergeRequestRateLimited, 302: gitconnector.ErrRemoteUnavailable} {
				status = code
				_, err = registry.ReadMergeRequest(context.Background(), credential, "https://example.com/a/b", 1)
				if !errors.Is(err, want) {
					t.Fatalf("%d: %v", code, err)
				}
			}
			_, err = registry.ReadMergeRequest(context.Background(), credential, "https://other.com/a/b", 1)
			if !errors.Is(err, gitconnector.ErrInvalid) {
				t.Fatal(err)
			}
			credential.Secret = ""
			_, err = registry.ReadMergeRequest(context.Background(), credential, "https://example.com/a/b", 1)
			if !errors.Is(err, gitconnector.ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
}

func TestReadMergeRequestRejectsRedirectAndForgedIdentity(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		t.Run(string(provider), func(t *testing.T) {
			received := false
			destination := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received = true }))
			defer destination.Close()
			body := ""
			redirect := true
			source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if redirect {
					http.Redirect(w, r, destination.URL, http.StatusFound)
					return
				}
				_, _ = fmt.Fprint(w, body)
			}))
			defer source.Close()
			credential := gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: provider, RepositoryAuthority: "example.com:443"}, BaseURL: "https://example.com", APIBaseURL: source.URL, Secret: "secret-token"}
			registry := gitconnector.NewHTTPClientRegistry(source.Client())
			_, err := registry.ReadMergeRequest(context.Background(), credential, "https://example.com/a/b", 1)
			if !errors.Is(err, gitconnector.ErrRemoteUnavailable) || received || strings.Contains(err.Error(), credential.Secret) {
				t.Fatalf("redirect: received=%v err=%v", received, err)
			}
			redirect = false
			if provider == gitconnector.ProviderGitHub {
				body = `{"number":1,"html_url":"https://example.com/a/b/pull/1","title":"test","state":"open","created_at":"2024-01-01T00:00:00Z","updated_at":"2024-01-01T00:00:00Z","base":{"repo":{"full_name":"evil/repo"}}}`
			} else {
				body = `{"iid":1,"web_url":"https://example.com/evil/repo/-/merge_requests/1","title":"test","state":"opened","created_at":"2024-01-01T00:00:00Z","updated_at":"2024-01-01T00:00:00Z"}`
			}
			_, err = registry.ReadMergeRequest(context.Background(), credential, "https://example.com/a/b", 1)
			if !errors.Is(err, gitconnector.ErrRemoteUnavailable) || strings.Contains(err.Error(), credential.Secret) {
				t.Fatalf("identity: %v", err)
			}
			body = strings.ReplaceAll(body, "evil/repo", "a/b")
			body = strings.ReplaceAll(body, `"number":1`, `"number":2`)
			body = strings.ReplaceAll(body, `"iid":1`, `"iid":2`)
			_, err = registry.ReadMergeRequest(context.Background(), credential, "https://example.com/a/b", 1)
			if !errors.Is(err, gitconnector.ErrRemoteUnavailable) {
				t.Fatalf("number: %v", err)
			}
		})
	}
}

func TestMergeRequestRejectsInconsistentTimes(t *testing.T) {
	created := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	updated := created.Add(time.Hour)
	credential := gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: gitconnector.ProviderGitLab}, BaseURL: "https://example.com"}
	payload := gitconnector.MergeRequestPayload{IID: 1, WebURL: "https://example.com/a/b/-/merge_requests/1", Title: "test", State: "merged", CreatedAt: created, UpdatedAt: updated}
	if _, err := gitconnector.NormalizeMergeRequest(credential, "a/b", 1, payload); !errors.Is(err, gitconnector.ErrRemoteUnavailable) {
		t.Fatalf("missing merged time: %v", err)
	}
	merged := updated.Add(time.Second)
	payload.MergedAt = &merged
	if _, err := gitconnector.NormalizeMergeRequest(credential, "a/b", 1, payload); !errors.Is(err, gitconnector.ErrRemoteUnavailable) {
		t.Fatalf("merged after update: %v", err)
	}
	merged = created.Add(time.Minute)
	payload.UpdatedAt = created.Add(-time.Second)
	if _, err := gitconnector.NormalizeMergeRequest(credential, "a/b", 1, payload); !errors.Is(err, gitconnector.ErrRemoteUnavailable) {
		t.Fatalf("update before creation: %v", err)
	}
}
