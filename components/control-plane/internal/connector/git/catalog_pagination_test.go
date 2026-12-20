package gitconnector_test

import (
	"encoding/json"
	"fmt"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestRemoteCatalogLoadsBeyondFirstProviderPage(t *testing.T) {
	for _, provider := range []gitconnector.Provider{gitconnector.ProviderGitHub, gitconnector.ProviderGitLab} {
		for _, catalog := range []string{"repositories", "branches"} {
			t.Run(string(provider)+"/"+catalog, func(t *testing.T) {
				requests := 0
				server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests++
					page := r.URL.Query().Get("page")
					if page == "" {
						page = "1"
					}
					if r.URL.Query().Get("per_page") != "100" {
						t.Errorf("per_page = %s", r.URL.Query().Get("per_page"))
					}
					start, count := 0, 100
					if page == "2" {
						start, count = 100, 1
					} else if page != "1" {
						t.Errorf("unexpected page %s", page)
					}
					rows := make([]map[string]any, 0, count)
					for i := start; i < start+count; i++ {
						name := "org/repo-" + strconv.Itoa(i)
						if catalog == "branches" {
							rows = append(rows, map[string]any{"name": fmt.Sprintf("branch-%d", i)})
							continue
						}
						if provider == gitconnector.ProviderGitHub {
							rows = append(rows, map[string]any{"full_name": name, "html_url": "https://git.example/" + name, "default_branch": "main"})
						} else {
							rows = append(rows, map[string]any{"path_with_namespace": name, "web_url": "https://git.example/" + name, "default_branch": "main", "visibility": "private"})
						}
					}
					_ = json.NewEncoder(w).Encode(rows)
				}))
				defer server.Close()
				apiBase := server.URL
				if provider == gitconnector.ProviderGitLab {
					apiBase += "/api/v4"
				}
				registry, member := catalogRegistry(t, gitconnector.Connector{ID: "company", Name: "Company", Provider: provider, BaseURL: server.URL, APIBaseURL: apiBase, Enabled: true}, server.Client())
				var count int
				var err error
				if catalog == "repositories" {
					values, e := registry.ListRemoteRepositories(member, "company")
					count, err = len(values), e
				} else {
					values, e := registry.ListRemoteBranches(member, "company", "org/repo")
					count, err = len(values), e
				}
				if err != nil || count != 101 || requests != 2 {
					t.Fatalf("count=%d requests=%d err=%v; want all 101 records", count, requests, err)
				}
			})
		}
	}
}

func TestRemoteCatalogPaginationHeadersAndFailures(t *testing.T) {
	for _, test := range []struct {
		name         string
		headers      http.Header
		secondStatus int
		wantRequests int
		wantError    bool
	}{
		{name: "github-short-page", headers: http.Header{"Link": {`<https://untrusted.example/other?page=2>; rel="next", <https://untrusted.example/other?page=2>; rel="last"`}}, wantRequests: 2},
		{name: "gitlab-short-page", headers: http.Header{"X-Next-Page": {"2"}}, wantRequests: 2},
		{name: "last-page", headers: http.Header{"Link": {`<https://git.example/repos?page=1>; rel="first"`}}, wantRequests: 1},
		{name: "gitlab-last-page", headers: http.Header{"X-Next-Page": {""}}, wantRequests: 1},
		{name: "later-unauthorized", headers: http.Header{"X-Next-Page": {"2"}}, secondStatus: http.StatusForbidden, wantRequests: 2, wantError: true},
		{name: "later-unavailable", headers: http.Header{"X-Next-Page": {"2"}}, secondStatus: http.StatusBadGateway, wantRequests: 2, wantError: true},
		{name: "repeated-page", headers: http.Header{"X-Next-Page": {"1"}}, wantRequests: 1, wantError: true},
		{name: "invalid-next-link", headers: http.Header{"Link": {`<https://git.example/repos?page=wrong>; rel="next"`}}, wantRequests: 1, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.URL.Path != "/user/repos" || r.URL.Query().Get("affiliation") != "owner,collaborator" {
					t.Errorf("request lost configured endpoint or filters: %s", r.URL)
				}
				if r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("missing current credential")
				}
				if requests == 1 {
					for k, v := range test.headers {
						w.Header()[k] = v
					}
				} else if test.secondStatus != 0 {
					w.WriteHeader(test.secondStatus)
					return
				}
				fmt.Fprintf(w, `["record-%d"]`, requests)
			}))
			defer server.Close()
			registry := gitconnector.NewHTTPClientRegistry(server.Client())
			var records []string
			err := gitconnector.ReadRemoteCatalog(t.Context(), registry, gitconnector.ProviderGitHub, server.URL+"/user/repos?affiliation=owner%2Ccollaborator", "test-token", &records)
			if (err != nil) != test.wantError || requests != test.wantRequests {
				t.Fatalf("requests=%d err=%v", requests, err)
			}
			if test.wantError && len(records) != 0 {
				t.Fatal("failure returned partial catalog")
			}
			if !test.wantError && len(records) != test.wantRequests {
				t.Fatalf("records=%v", records)
			}
		})
	}
}
