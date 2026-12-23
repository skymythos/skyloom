package agentsservice

import (
	"context"
	"errors"
	"fmt"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type githubTestTransport struct {
	base   http.RoundTripper
	target *url.URL
}

func (t githubTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	copy := r.Clone(r.Context())
	u := *copy.URL
	u.Scheme, u.Host = t.target.Scheme, t.target.Host
	copy.URL = &u
	return t.base.RoundTrip(copy)
}

func TestWorkTargetResolvesImmutableRepositoryAndUsesConservativeIssueLock(t *testing.T) {
	state := "open"
	fork := false
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing scoped token")
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		switch r.URL.Path {
		case "/repos/owner/repo":
			_, _ = w.Write([]byte(`{"id":101,"default_branch":"main"}`))
		case "/repos/owner/repo/branches/main":
			_, _ = w.Write([]byte(`{"commit":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}`))
		case "/repos/owner/repo/pulls/7":
			id := 101
			if fork {
				id = 202
			}
			_, _ = fmt.Fprintf(w, `{"state":%q,"head":{"ref":"feature","sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","repo":{"id":%d}}}`, state, id)
		case "/repos/owner/repo/issues/8":
			_, _ = w.Write([]byte(`{"state":"open"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	svc := Service{Principals: fixturePrincipals, gitHubHTTP: &http.Client{Transport: githubTestTransport{http.DefaultTransport, target}}, GitCredentials: func(context.Context, iam.Principal) ([]agentbot.GitCredential, error) {
		return []agentbot.GitCredential{{ScopeURL: "https://github.com/", Token: "test-token"}}, nil
	}}
	repository := automation.Repository{URL: "https://github.com/owner/repo", Write: true}
	run := automation.Run{WorkspaceID: "w", RunAs: "member", Inputs: map[string]any{"request": "https://github.com/owner/repo/pull/7 修复测试"}}
	resolved, err := svc.resolveWorkTarget(t.Context(), run, repository)
	if err != nil || resolved.RepositoryID != "101" || resolved.Branch != "feature" || len(resolved.Resources) != 2 {
		t.Fatal(resolved, err)
	}
	run.Inputs = map[string]any{"target": "https://github.com/owner/repo/issues/8"}
	resolved, err = svc.resolveWorkTarget(t.Context(), run, repository)
	if err != nil || len(resolved.Resources) != 1 || resolved.Resources[0] != "github:101/*" {
		t.Fatal("Issue must exclude concurrent PR writes", resolved, err)
	}
	repository.Write = false
	resolved, err = svc.resolveWorkTarget(t.Context(), run, repository)
	if err != nil || len(resolved.Resources) != 0 {
		t.Fatal("read-only target locked", err)
	}
	run.Inputs = map[string]any{"target": "https://github.com/owner/repo/pull/7"}
	state = "closed"
	if _, err = svc.resolveWorkTarget(t.Context(), run, repository); !errors.Is(err, ErrInvalid) {
		t.Fatal("closed PR accepted", err)
	}
	state = "open"
	fork = true
	if _, err = svc.resolveWorkTarget(t.Context(), run, repository); !errors.Is(err, ErrInvalid) {
		t.Fatal("foreign fork accepted", err)
	}
	status = http.StatusServiceUnavailable
	if _, err = svc.resolveWorkTarget(t.Context(), run, repository); err == nil || strings.Contains(err.Error(), "test-token") {
		t.Fatal("unsafe failure", err)
	}
}

func TestRepositoryTargetRejectsForeignURLsAndCredentials(t *testing.T) {
	for _, raw := range []string{"http://github.com/o/r", "https://evil.example/o/r", "https://user:pass@github.com/o/r", "https://github.com/o/r/extra", "https://github.com/o/r?q=1"} {
		if _, err := automation.RepositoryName(raw); err == nil {
			t.Fatal(raw, err)
		}
	}
	svc := Service{Principals: fixturePrincipals, GitCredentials: func(context.Context, iam.Principal) ([]agentbot.GitCredential, error) {
		return []agentbot.GitCredential{{ScopeURL: "https://github.com/another/repo", Token: "secret"}}, nil
	}}
	if _, err := svc.repositoryToken(t.Context(), automation.Run{WorkspaceID: "w", RunAs: "member"}, "owner/repo", ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("foreign repo token used", err)
	}
}
