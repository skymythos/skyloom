package chatbridge

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func TestThreadPublicationUsesBoundConnectorAndCurrentUser(t *testing.T) {
	t.Parallel()
	const head = "1234567890123456789012345678901234567890"
	status, remoteHead, requests := http.StatusOK, head, 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "Bearer company-secret" {
			t.Error("publication used a different connector credential")
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		if strings.Contains(r.URL.Path, "/branches/") {
			_, _ = fmt.Fprintf(w, `{"commit":{"sha":%q}}`, remoteHead)
			return
		}
		if r.URL.Path != "/repos/team/repo/pulls" {
			t.Errorf("unexpected provider request: %s", r.URL)
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"number":7,"html_url":"https://example.com/team/repo/pull/7","title":"Change","state":"open","created_at":"2026-11-08T00:00:00Z","updated_at":"2026-11-08T00:00:00Z","head":{"ref":"skybot/thread","sha":%q},"base":{"ref":"main","repo":{"full_name":"team/repo"}}}`, head)
	}))
	defer server.Close()
	keys, err := llmgateway.NewAESKeyProvider("test", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys, gitconnector.WithHTTPClient(server.Client()))
	for _, account := range []string{"company", "personal"} {
		if err = registry.Bootstrap(t.Context(), gitconnector.Connector{ID: account, Name: account, Provider: gitconnector.ProviderGitHub, BaseURL: "https://example.com", APIBaseURL: server.URL, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if _, err = registry.SetCurrent(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "owner"}), gitconnector.SetCredentialRequest{ConnectorID: account, Token: account + "-secret"}); err != nil {
			t.Fatal(err)
		}
	}
	publisher := ThreadMergeRequestPublisher{Registry: registry}
	publication := workspaceagent.ThreadPublication{ConnectorID: "company", RepositoryURL: "https://example.com/team/repo.git", Branch: "skybot/thread", BaseBranch: "main", Head: head, Title: "Change", Body: "Verified"}
	result, err := publisher.PublishThreadMergeRequest(t.Context(), "owner", publication)
	if err != nil || result.Number != 7 || result.Branch != publication.Branch || result.Head != head {
		t.Fatalf("bound multi-account publication=%+v err=%v", result, err)
	}
	before := requests
	if _, err = publisher.PublishThreadMergeRequest(t.Context(), "other", publication); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || requests != before {
		t.Fatalf("another user borrowed the bound credential: requests=%d err=%v", requests, err)
	}
	publication.ConnectorID = "missing"
	if _, err = publisher.PublishThreadMergeRequest(t.Context(), "owner", publication); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || requests != before {
		t.Fatalf("missing connector fell back to another account: requests=%d err=%v", requests, err)
	}
	publication.ConnectorID = "company"
	remoteHead = strings.Repeat("a", 40)
	if _, err = publisher.PublishThreadMergeRequest(t.Context(), "owner", publication); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("remote head mismatch=%v", err)
	}
	status = http.StatusInternalServerError
	if _, err = publisher.PublishThreadMergeRequest(t.Context(), "owner", publication); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("provider outage=%v", err)
	}
	if _, err = (ThreadMergeRequestPublisher{}).PublishThreadMergeRequest(t.Context(), "owner", publication); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing registry=%v", err)
	}
}
