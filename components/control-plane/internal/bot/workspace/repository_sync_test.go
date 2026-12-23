package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

const syncTestHead = "0123456789abcdef0123456789abcdef01234567"

type repositorySyncGuard struct {
	deniedResource
	endpoint string
	err      error
}

func (g *repositorySyncGuard) ValidateWorkspace(_ context.Context, _ iam.Principal, endpoint string, _ url.Values, _ []byte) error {
	g.endpoint = endpoint
	return g.err
}

func syncTestRequest() RepositoryCloneRequest {
	return RepositoryCloneRequest{WorkspaceID: "workspace-1", ProjectID: "project-1", URL: "https://git.example.test/team/repo.git", Directory: "repo", ConnectorID: "gitlab", BudgetTotal: "45m"}
}

func TestSyncProjectRepositoryUsesCloneTransportAtActualEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/session-workspaces/repository-sync" || r.URL.RawQuery != "" {
			t.Errorf("sync endpoint: %s %s", r.Method, r.URL)
		}
		if r.Header.Get(clonebudget.TimeoutHeader) != "45m0s" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" || r.Header.Get("X-Forwarded-User") != memberPrincipal().SubjectID {
			t.Errorf("missing identity or budget headers")
		}
		for _, name := range []string{"X-Fusion-Clone-Proxy-Address", "X-Fusion-Clone-Proxy-Username", "X-Fusion-Clone-Proxy-Token", "X-Fusion-Git-Clone-Idle-Timeout"} {
			if r.Header.Get(name) != "" {
				t.Errorf("unexpected legacy header %s", name)
			}
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["projectId"] != "project-1" || body["workspaceId"] != "workspace-1" || body["url"] != syncTestRequest().URL || body["directory"] != "repo" || body["username"] != "oauth2" || body["token"] != "personal-secret" || body["branch"] != "" {
			t.Error("sync body lost scope, remote, branch or personal credential")
		}
		if _, exists := body["connectorId"]; exists {
			t.Error("connector reference crossed credential transport boundary")
		}
		_, _ = w.Write([]byte(`{"path":"repositories/repo","branch":"master","head":"` + syncTestHead + `"}`))
	}))
	defer server.Close()
	var released atomic.Bool
	service, err := New(Config{ResolveRuntime: func(ctx context.Context, _ iam.Principal) (RuntimeAccess, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 46*time.Minute {
			t.Error("sync runtime lookup has no bounded clone budget")
		}
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 7}, Close: func() { released.Store(true) }}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	guard := &repositorySyncGuard{}
	_ = service.SetResourceGuard(guard)
	result, err := service.SyncProjectRepository(t.Context(), memberPrincipal(), syncTestRequest(), RepositoryCloneCredential{Username: "oauth2", Token: "personal-secret"})
	if err != nil || result.Branch != "master" || result.Head != syncTestHead || !released.Load() || guard.endpoint != "/internal/v1/session-workspaces/repository-sync" {
		t.Fatalf("sync result=%+v released=%v guard=%s err=%v", result, released.Load(), guard.endpoint, err)
	}
}

func TestSyncProjectRepositoryRejectsGuardAndInvalidScopeBeforeRuntime(t *testing.T) {
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		t.Error("rejected sync resolved a runtime")
		return RuntimeAccess{}, ErrUnavailable
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*RepositoryCloneRequest){
		func(r *RepositoryCloneRequest) { r.ProjectID = "" },
		func(r *RepositoryCloneRequest) { r.ConversationID = "conversation" },
		func(r *RepositoryCloneRequest) { r.ProgressID = "clone" },
		func(r *RepositoryCloneRequest) { r.Directory = "../other" },
		func(r *RepositoryCloneRequest) { r.URL = "https://user:secret@git.example.test/repo.git" },
		func(r *RepositoryCloneRequest) { r.Branch = "../main" },
		func(r *RepositoryCloneRequest) { r.BudgetTotal = "invalid" },
	} {
		request := syncTestRequest()
		mutate(&request)
		if _, err := service.SyncProjectRepository(t.Context(), memberPrincipal(), request, RepositoryCloneCredential{}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid sync accepted: %v", err)
		}
	}
	request := syncTestRequest()
	request.WorkspaceID = "other"
	if _, err := service.SyncProjectRepository(t.Context(), memberPrincipal(), request, RepositoryCloneCredential{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign workspace: %v", err)
	}
	_ = service.SetResourceGuard(&repositorySyncGuard{err: ErrForbidden})
	if _, err := service.SyncProjectRepository(t.Context(), memberPrincipal(), syncTestRequest(), RepositoryCloneCredential{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("guard failure hidden: %v", err)
	}
}

func TestSyncProjectRepositoryPreservesRunnerFailures(t *testing.T) {
	for code, want := range map[string]error{"authentication": ErrCloneAuthentication, "network": ErrCloneNetwork, "timeout": ErrCloneTimeout, "failed": ErrCloneFailed, "invalid": ErrInvalid, "unknown": ErrUnavailable} {
		t.Run(code, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"code":"` + code + `","message":"personal-secret"}`))
			}))
			defer server.Close()
			_, err := newTestService(t, server.URL).SyncProjectRepository(t.Context(), memberPrincipal(), syncTestRequest(), RepositoryCloneCredential{})
			if !errors.Is(err, want) || strings.Contains(err.Error(), "personal-secret") {
				t.Fatalf("sync failure=%v want=%v", err, want)
			}
		})
	}
}

func TestSyncProjectRepositoryRejectsMalformedSuccess(t *testing.T) {
	for _, body := range []string{
		`{`, `{"path":"repositories/other","branch":"main","head":"` + syncTestHead + `"}`,
		`{"path":"repositories/repo","branch":"","head":"` + syncTestHead + `"}`,
		`{"path":"repositories/repo","branch":"../main","head":"` + syncTestHead + `"}`,
		`{"path":"repositories/repo","branch":"master","head":"` + syncTestHead + `"}`,
		`{"path":"repositories/repo","branch":"main","head":"old"}`,
		`{"path":"repositories/repo","branch":"main","head":"` + strings.Repeat("z", 40) + `"}`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer server.Close()
			request := syncTestRequest()
			request.Branch = "main"
			if _, err := newTestService(t, server.URL).SyncProjectRepository(t.Context(), memberPrincipal(), request, RepositoryCloneCredential{}); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("malformed success accepted: %v", err)
			}
		})
	}
}

func TestSyncProjectRepositoryDoesNotRedirectCredentials(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Store(true) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, err := newTestService(t, server.URL).SyncProjectRepository(t.Context(), memberPrincipal(), syncTestRequest(), RepositoryCloneCredential{Token: "secret"})
	if err == nil || leaked.Load() {
		t.Fatalf("sync redirected credential request: leaked=%v err=%v", leaked.Load(), err)
	}
}
