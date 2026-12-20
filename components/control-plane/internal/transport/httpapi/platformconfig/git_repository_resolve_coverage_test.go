package platformconfighttp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

type gitCatalogWithoutResolver struct{ GitConnector }

func TestResolveRepositoryRouteUsesRealOwnerCredentialAndClassifiesFailures(t *testing.T) {
	status, calls := http.StatusOK, 0
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer private-key" || r.URL.Path != "/repos/team/input" {
			t.Errorf("unexpected provider request %s", r.URL)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"full_name":"team/canonical","default_branch":"main","private":true}`))
	}))
	defer provider.Close()
	keys, err := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys, gitconnector.WithHTTPClient(provider.Client()))
	if err = registry.Bootstrap(t.Context(), gitconnector.Connector{ID: "git", Name: "Git", Provider: gitconnector.ProviderGitHub, BaseURL: provider.URL, APIBaseURL: provider.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}}
	if _, err = registry.SetCurrent(iam.WithPrincipal(t.Context(), owner), gitconnector.SetCredentialRequest{ConnectorID: "git", Token: "private-key"}); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{GitConnectors: registry})
	path := "/api/v1/git-connector/resolve-repository?connectorId=git&repositoryUrl=" + url.QueryEscape(provider.URL+"/team/input.git")
	success := serve(handler, http.MethodGet, path, "", owner, "")
	assertEnvelope(t, success, 200, "ok")
	if !strings.Contains(success.Body.String(), `"fullName":"team/canonical"`) || strings.Contains(success.Body.String(), "private-key") {
		t.Fatalf("unsafe/canonical result: %s", success.Body)
	}
	for _, suffix := range []string{"?connectorId=git", "?repositoryUrl=x", "?connectorId=git&repositoryUrl=x&owner=other"} {
		assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/git-connector/resolve-repository"+suffix, "", owner, ""), 400, "http.invalid_request")
	}
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", iam.Principal{SubjectID: "other"}, ""), 422, "git_connector.credential_unavailable")
	if calls != 1 {
		t.Fatalf("invalid/other-user input contacted provider: %d", calls)
	}
	status = http.StatusInternalServerError
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", owner, ""), 502, "git_connector.remote_unavailable")
	status = http.StatusUnauthorized
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", owner, ""), 401, "git_connector.remote_unauthorized")
	assertEnvelope(t, serve(New(Config{GitConnectors: gitCatalogWithoutResolver{GitConnector: registry}}), http.MethodGet, path, "", owner, ""), 503, "git_connector.unavailable")
}
