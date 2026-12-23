package gitconnector_test

import (
	"encoding/json"
	"errors"
	"fmt"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func publicationInput() gitconnector.MergeRequestPublication {
	return gitconnector.MergeRequestPublication{RepositoryURL: "https://example.com/a/b.git", Branch: "skybot/thread", BaseBranch: "main", Head: publicationHead, Title: "Change"}
}

func servePublicationPreflight(w http.ResponseWriter, r *http.Request, provider gitconnector.Provider, head string) bool {
	if provider == gitconnector.ProviderGitLab && r.URL.EscapedPath() == "/projects/a%2Fb" {
		_, _ = fmt.Fprint(w, `{"id":42,"path_with_namespace":"a/b"}`)
		return true
	}
	if strings.Contains(r.URL.Path, "/branches/") {
		_, _ = fmt.Fprintf(w, `{"commit":{"sha":%q,"id":%q}}`, head, head)
		return true
	}
	return false
}

func TestPublicationRejectsMovedRemoteBranchBeforeLookup(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		t.Run(string(provider), func(t *testing.T) {
			branches, lookups, posts := 0, 0, 0
			payload := publicationResponse(provider, publicationHead, "skybot/thread", "main", "a/b")
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/branches/") {
					branches++
				}
				if servePublicationPreflight(w, r, provider, strings.Repeat("f", 40)) {
					return
				}
				if r.Method == http.MethodPost {
					posts++
					w.WriteHeader(http.StatusCreated)
					_, _ = fmt.Fprint(w, payload)
					return
				}
				lookups++
				_, _ = fmt.Fprint(w, "["+payload+"]")
			}))
			defer server.Close()
			registry, credential := publicationRegistry(server, provider)
			got, err := registry.CreateMergeRequest(t.Context(), credential, publicationInput())
			if !errors.Is(err, gitconnector.ErrRevisionConflict) || got.Number != 0 || branches != 1 || lookups != 0 || posts != 0 {
				t.Fatalf("state=%+v err=%v branches=%d lookups=%d posts=%d", got, err, branches, lookups, posts)
			}
		})
	}
}

func TestPublicationConflictRechecksWithoutRepeatingCreate(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		for _, status := range []int{http.StatusConflict, http.StatusUnprocessableEntity} {
			for _, test := range []struct {
				name   string
				status int
				body   string
				want   error
			}{
				{"published concurrently", 200, "[" + publicationResponse(provider, publicationHead, "skybot/thread", "main", "a/b") + "]", nil},
				{"still absent", 200, "[]", gitconnector.ErrRevisionConflict},
				{"lookup denied", 403, "denied", gitconnector.ErrRemoteUnauthorized},
				{"lookup unavailable", 503, "unavailable", gitconnector.ErrRemoteUnavailable},
			} {
				t.Run(fmt.Sprintf("%s/%d/%s", provider, status, test.name), func(t *testing.T) {
					var methods []string
					server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if servePublicationPreflight(w, r, provider, publicationHead) {
							return
						}
						methods = append(methods, r.Method)
						switch len(methods) {
						case 1:
							_, _ = fmt.Fprint(w, "[]")
						case 2:
							w.WriteHeader(status)
						case 3:
							w.WriteHeader(test.status)
							_, _ = fmt.Fprint(w, test.body)
						default:
							t.Error("publication repeated after conflict lookup")
							w.WriteHeader(http.StatusInternalServerError)
						}
					}))
					defer server.Close()
					registry, credential := publicationRegistry(server, provider)
					got, err := registry.CreateMergeRequest(t.Context(), credential, publicationInput())
					if !errors.Is(err, test.want) || strings.Join(methods, ",") != "GET,POST,GET" {
						t.Fatalf("state=%+v err=%v want=%v methods=%v", got, err, test.want, methods)
					}
					assertPublicationResult(t, provider, got, test.want)
				})
			}
		}
	}
}

func assertPublicationResult(t *testing.T, provider gitconnector.Provider, got gitconnector.MergeRequestState, want error) {
	t.Helper()
	if want != nil {
		if got.Number != 0 || got.URL != "" {
			t.Fatalf("failed publication returned a receipt: %+v", got)
		}
		return
	}
	path := "/pull/7"
	if provider == gitconnector.ProviderGitLab {
		path = "/-/merge_requests/7"
	}
	if got.Number != 7 || got.Provider != provider || got.Repository != "a/b" || got.URL != "https://example.com/a/b"+path {
		t.Fatalf("missing provider receipt: %+v", got)
	}
}

func changedPublicationPayload(t *testing.T, provider gitconnector.Provider, changes map[string]any) string {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(publicationResponse(provider, publicationHead, "skybot/thread", "main", "a/b")), &payload); err != nil {
		t.Fatal(err)
	}
	for key, value := range changes {
		if value == nil {
			delete(payload, key)
		} else {
			payload[key] = value
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestPublicationValidatesNumberAndOpenState(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		for _, created := range []bool{false, true} {
			for _, test := range []struct {
				name    string
				changes map[string]any
				want    error
				state   string
			}{
				{"open", nil, nil, "open"},
				{"draft", map[string]any{"draft": true}, nil, "draft"},
				{"zero number", map[string]any{"number": 0, "iid": 0, "html_url": "https://example.com/a/b/pull/0", "web_url": "https://example.com/a/b/-/merge_requests/0"}, gitconnector.ErrRemoteUnavailable, ""},
				{"closed", map[string]any{"state": "closed"}, gitconnector.ErrRevisionConflict, ""},
				{"merged", map[string]any{"state": "merged", "merged_at": "2026-01-01T00:00:00Z"}, gitconnector.ErrRevisionConflict, ""},
				{"closed with merge timestamp", map[string]any{"state": "closed", "merged_at": "2026-01-01T00:00:00Z"}, gitconnector.ErrRevisionConflict, ""},
			} {
				t.Run(fmt.Sprintf("%s/created=%t/%s", provider, created, test.name), func(t *testing.T) {
					payload := changedPublicationPayload(t, provider, test.changes)
					got, err := runPublicationResponse(t, provider, payload, created)
					if !errors.Is(err, test.want) {
						t.Fatalf("state=%+v err=%v want=%v", got, err, test.want)
					}
					assertPublicationResult(t, provider, got, test.want)
					if err == nil && got.State != test.state {
						t.Fatalf("state=%q want=%q", got.State, test.state)
					}
				})
			}
		}
	}
}

func runPublicationResponse(t *testing.T, provider gitconnector.Provider, payload string, created bool) (gitconnector.MergeRequestState, error) {
	t.Helper()
	var methods []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if servePublicationPreflight(w, r, provider, publicationHead) {
			return
		}
		methods = append(methods, r.Method)
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, payload)
			return
		}
		if created {
			_, _ = fmt.Fprint(w, "[]")
			return
		}
		_, _ = fmt.Fprint(w, "["+payload+"]")
	}))
	defer server.Close()
	registry, credential := publicationRegistry(server, provider)
	got, err := registry.CreateMergeRequest(t.Context(), credential, publicationInput())
	wantMethods := "GET"
	if created {
		wantMethods = "GET,POST"
	}
	if strings.Join(methods, ",") != wantMethods {
		t.Fatalf("methods=%v want=%s", methods, wantMethods)
	}
	return got, err
}

func TestGitLabPublicationRejectsMissingProjectsAndAmbiguousMatches(t *testing.T) {
	for _, created := range []bool{false, true} {
		for _, field := range []string{"source_project_id", "target_project_id"} {
			t.Run(fmt.Sprintf("created=%t/missing %s", created, field), func(t *testing.T) {
				payload := changedPublicationPayload(t, gitconnector.ProviderGitLab, map[string]any{field: nil})
				got, err := runPublicationResponse(t, gitconnector.ProviderGitLab, payload, created)
				want := gitconnector.ErrRemoteUnavailable
				if created {
					want = gitconnector.ErrRevisionConflict
				}
				if !errors.Is(err, want) {
					t.Fatalf("state=%+v err=%v want=%v", got, err, want)
				}
				assertPublicationResult(t, gitconnector.ProviderGitLab, got, want)
			})
		}
	}
	t.Run("multiple matching requests", func(t *testing.T) {
		first := publicationResponse(gitconnector.ProviderGitLab, publicationHead, "skybot/thread", "main", "a/b")
		second := changedPublicationPayload(t, gitconnector.ProviderGitLab, map[string]any{"iid": 8, "web_url": "https://example.com/a/b/-/merge_requests/8"})
		got, err := runPublicationResponse(t, gitconnector.ProviderGitLab, first+","+second, false)
		if !errors.Is(err, gitconnector.ErrRemoteUnavailable) {
			t.Fatalf("ambiguous requests accepted: state=%+v err=%v", got, err)
		}
		assertPublicationResult(t, gitconnector.ProviderGitLab, got, gitconnector.ErrRemoteUnavailable)
	})
}
