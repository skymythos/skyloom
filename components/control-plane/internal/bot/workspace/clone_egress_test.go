package conversationworkspace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestCloneSendsOriginAndPersonalCredentialWithoutEgressLease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/session-workspaces/clone" {
			t.Error("clone still requires a proxy capability probe")
		}
		for _, header := range []string{"X-Fusion-Clone-Proxy-Address", "X-Fusion-Clone-Proxy-Username", "X-Fusion-Clone-Proxy-Token"} {
			if r.Header.Get(header) != "" {
				t.Error("clone still receives a Control Plane proxy")
			}
		}
		var payload map[string]string
		if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["url"] != "https://git.example.test/team/repo.git" || payload["token"] != "personal-key" || payload["username"] != "user" {
			t.Error("origin or personal credential missing")
		}
		_, _ = w.Write([]byte(`{"path":"repositories/repo"}`))
	}))
	defer server.Close()
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 3}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.CloneRepository(t.Context(), memberPrincipal(), RepositoryCloneRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", URL: "https://git.example.test/team/repo.git"}, RepositoryCloneCredential{Username: "user", Token: "personal-key"})
	if err != nil {
		t.Fatalf("clone failed: %v", err)
	}
}

func TestCloneDoesNotRedirectInternalCredentials(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Store(true) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	_, _ = service.CloneRepository(t.Context(), memberPrincipal(), RepositoryCloneRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", URL: "https://github.com/owner/repo.git"}, RepositoryCloneCredential{Username: "alice", Token: "private-secret"})
	if leaked.Load() {
		t.Fatal("internal credential request followed redirect")
	}
}

func TestParseCloneRemotePreservesSSHAuthority(t *testing.T) {
	for _, input := range []string{"git@github.com:owner/repo.git", "ssh://git@github.com/owner/repo.git", "https://github.com/owner/repo.git"} {
		parsed, err := parseCloneRemote(input)
		if err != nil || parsed.Host != "github.com" || parsed.Path != "/owner/repo.git" {
			t.Fatalf("invalid normalized authority: %v", err)
		}
	}
}
