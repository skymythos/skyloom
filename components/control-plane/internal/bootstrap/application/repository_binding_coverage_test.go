package application

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRepositoryBindingResolverFreezesAuthenticatedProviderIdentity(t *testing.T) {
	t.Parallel()
	status, calls := http.StatusOK, 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer owner-only-secret" || r.URL.Path != "/repos/team/input" {
			t.Errorf("request escaped principal/repository: %s", r.URL)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"full_name":"team/canonical","default_branch":"main","private":true}`))
	}))
	defer server.Close()
	keys, err := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys, gitconnector.WithHTTPClient(server.Client()))
	if err = registry.Bootstrap(t.Context(), gitconnector.Connector{ID: "company", Name: "Company", Provider: gitconnector.ProviderGitHub, BaseURL: server.URL, APIBaseURL: server.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	owner := iam.Principal{SubjectID: "owner"}
	if _, err = registry.SetCurrent(iam.WithPrincipal(t.Context(), owner), gitconnector.SetCredentialRequest{ConnectorID: "company", Token: "owner-only-secret"}); err != nil {
		t.Fatal(err)
	}
	resolver := repositoryCloneCredentialResolver{registry: registry}
	input := api.RepositoryBinding{ConnectorID: "company", RepositoryURL: server.URL + "/team/input.git", Provider: "forged", FullName: "forged", Directory: "forged", DirectoryName: ".github"}
	// 显式已认证主体覆盖调用链中遗留的其它用户上下文，不能借用该用户凭据。
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "other"})
	got, err := resolver.ResolveRepositoryBinding(ctx, owner, input)
	if err != nil || got.RepositoryURL != server.URL+"/team/canonical.git" || got.Provider != "github" || got.FullName != "team/canonical" || got.Directory != "" || got.DirectoryName != ".github" {
		t.Fatalf("canonical result=%+v err=%v", got, err)
	}
	if _, err = resolver.ResolveRepositoryBinding(t.Context(), iam.Principal{SubjectID: "other"}, input); !errors.Is(err, workspaceagent.ErrForbidden) || calls != 1 {
		t.Fatalf("other user borrowed credential: calls=%d err=%v", calls, err)
	}
	input.RepositoryURL = "https://foreign.test/team/input"
	if _, err = resolver.ResolveRepositoryBinding(t.Context(), owner, input); !errors.Is(err, workspaceagent.ErrInvalid) || calls != 1 {
		t.Fatalf("foreign URL reached provider: calls=%d err=%v", calls, err)
	}
	input.RepositoryURL = server.URL + "/team/input"
	status = http.StatusInternalServerError
	if _, err = resolver.ResolveRepositoryBinding(t.Context(), owner, input); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("provider outage=%v", err)
	}
	status = http.StatusUnauthorized
	if _, err = resolver.ResolveRepositoryBinding(t.Context(), owner, input); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("provider rejected credential=%v", err)
	}
}
