package conversationworkspace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestServicePreparesAuthorizedConversationWorkspace(t *testing.T) {
	var gotUser, gotGeneration string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		gotUser, gotGeneration = request.Header.Get("X-Forwarded-User"), request.Header.Get("X-Fusion-Runtime-Generation")
		if request.URL.Path != "/internal/v1/session-workspaces/prepare" {
			t.Fatalf("path = %q", request.URL.Path)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"schemaVersion": 1, "workspaceId": "workspace-1", "conversationId": "conversation-1"})
	}))
	defer server.Close()
	service := newTestService(t, server.URL)

	binding, err := service.Prepare(t.Context(), memberPrincipal(), "workspace-1", "conversation-1")
	if err != nil {
		t.Fatal(err)
	}
	if binding.Path != "/workspace/sessions/workspace-1/conversation-1" || binding.EnvironmentGeneration != 7 || gotUser != "user-1" || gotGeneration != "7" {
		t.Fatalf("binding=%#v user=%q generation=%q", binding, gotUser, gotGeneration)
	}
}

func TestServiceRejectsWorkspaceOutsidePrincipalBeforeRuntime(t *testing.T) {
	called := false
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		called = true
		return RuntimeAccess{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Prepare(t.Context(), memberPrincipal(), "workspace-2", "conversation-1")
	if err != ErrForbidden || called {
		t.Fatalf("err=%v called=%v", err, called)
	}
}

func TestServiceListsAndReadsRuntimeFiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/internal/v1/session-workspaces/files":
			_ = json.NewEncoder(writer).Encode(FileList{Files: []File{{Path: "brief/prd.md", Name: "prd.md", Kind: FileKindFile, Size: 5, Text: true}}})
		case "/internal/v1/session-workspaces/file":
			if request.URL.Query().Get("path") != "brief/prd.md" || request.URL.Query().Get("offset") != "1" || request.URL.Query().Get("limit") != "3" {
				t.Fatalf("query = %s", request.URL.RawQuery)
			}
			_ = json.NewEncoder(writer).Encode(FileChunk{File: File{Path: "brief/prd.md", Name: "prd.md", Kind: FileKindFile, Size: 5, Text: true}, ContentBase64: "YmNk", NextOffset: 4, EOF: false})
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	files, err := service.ListFiles(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", ScopeInputs)
	if err != nil || len(files.Files) != 1 || files.Files[0].Path != "brief/prd.md" {
		t.Fatalf("files=%#v err=%v", files, err)
	}
	chunk, err := service.ReadFile(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", ScopeInputs, "brief/prd.md", 1, 3)
	if err != nil || chunk.ContentBase64 != "YmNk" || chunk.NextOffset != 4 {
		t.Fatalf("chunk=%#v err=%v", chunk, err)
	}
}

func TestServiceMapsUnavailableRuntime(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "not ready", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	_, err := service.ListFiles(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", ScopeInputs)
	if err != ErrUnavailable {
		t.Fatalf("err = %v", err)
	}
}

func TestServiceReadsRepositoryReviewFromAuthorizedRuntime(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Forwarded-User") != "user-1" || request.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Fatalf("missing runtime authority: headers=%v", request.Header)
		}
		switch request.URL.Path {
		case "/internal/v1/session-workspaces/repositories":
			_ = json.NewEncoder(writer).Encode(RepositoryList{Repositories: []Repository{{Path: "repo", Name: "repo", Branch: "main", Head: "abc"}}})
		case "/internal/v1/session-workspaces/repository-changes":
			if request.URL.Query().Get("repository") != "group/my repo" {
				t.Fatalf("query=%s", request.URL.RawQuery)
			}
			_ = json.NewEncoder(writer).Encode(RepositoryChanges{Repository: Repository{Path: "group/my repo", Name: "repo", Branch: "main", Head: "abc"}, Files: []RepositoryFileChange{{Path: "main.go", Status: "modified"}}})
		case "/internal/v1/session-workspaces/repository-diff":
			if request.URL.Query().Get("repository") != "group/my repo" || request.URL.Query().Get("path") != "main.go" {
				t.Fatalf("query=%s", request.URL.RawQuery)
			}
			_ = json.NewEncoder(writer).Encode(RepositoryDiff{Path: "main.go", Status: "modified", Original: "old", Modified: "new"})
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	if repositories, err := service.ListRepositories(t.Context(), memberPrincipal(), "workspace-1", "conversation-1"); err != nil || len(repositories.Repositories) != 1 {
		t.Fatalf("repositories=%#v err=%v", repositories, err)
	}
	if changes, err := service.RepositoryChanges(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", "group/my repo"); err != nil || len(changes.Files) != 1 {
		t.Fatalf("changes=%#v err=%v", changes, err)
	}
	if diff, err := service.RepositoryDiff(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", "group/my repo", "main.go"); err != nil || diff.Modified != "new" {
		t.Fatalf("diff=%#v err=%v", diff, err)
	}
	if _, err := service.RepositoryChanges(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", "../escape"); err != ErrInvalid {
		t.Fatalf("unsafe repository err=%v", err)
	}
	if _, err := service.RepositoryChanges(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", "repo\nname"); err != ErrInvalid {
		t.Fatalf("newline repository err=%v", err)
	}
}

func TestServiceReadsEscapedBoundedRepositoryDiff(t *testing.T) {
	// NUL bytes force JSON's six-byte escaping. Two 1 MiB sides therefore
	// exceed the regular 2 MiB transport response limit while remaining inside
	// the runtime diff contract.
	side := strings.Repeat("\x00", 1<<20)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/internal/v1/session-workspaces/repository-diff" {
			http.NotFound(writer, request)
			return
		}
		_ = json.NewEncoder(writer).Encode(RepositoryDiff{Path: "main.go", Status: "modified", Original: side, Modified: side, Truncated: true})
	}))
	defer server.Close()
	diff, err := newTestService(t, server.URL).RepositoryDiff(t.Context(), memberPrincipal(), "workspace-1", "conversation-1", "repo", "main.go")
	if err != nil || len(diff.Original) != len(side) || len(diff.Modified) != len(side) || !diff.Truncated {
		t.Fatalf("diff lengths=%d/%d truncated=%v err=%v", len(diff.Original), len(diff.Modified), diff.Truncated, err)
	}
}

func TestServiceClonesRepositoryWithInternalCredential(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/internal/v1/session-workspaces/clone" || request.URL.Query().Get("cloneId") != "job-1" || request.Header.Get("X-Forwarded-User") != "user-1" {
			t.Fatalf("request = %s headers=%v", request.URL.Path, request.Header)
		}
		var payload map[string]string
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload["progressId"] != "" || payload["token"] != "personal-secret" || payload["username"] != "oauth2" {
			t.Fatalf("payload=%v err=%v", payload, err)
		}
		_ = json.NewEncoder(writer).Encode(RepositoryCloneResult{Path: "repositories/repo"})
	}))
	defer server.Close()
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.CloneRepository(t.Context(), memberPrincipal(), RepositoryCloneRequest{ProgressID: "job-1", WorkspaceID: "workspace-1", ConversationID: "conversation-1", URL: "https://git.example.test/acme/repo.git"}, RepositoryCloneCredential{Username: "oauth2", Token: "personal-secret"})
	if err != nil || result.Path != "repositories/repo" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestServiceRejectsUnsafeCloneURLsBeforeRuntime(t *testing.T) {
	service, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		t.Fatal("runtime must not be resolved")
		return RuntimeAccess{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, repositoryURL := range []string{"file:///tmp/repo", "/tmp/repo", "https://token@git.example.test/repo.git", "ssh://git:secret@git.example.test/repo.git"} {
		_, err = service.CloneRepository(t.Context(), memberPrincipal(), RepositoryCloneRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", URL: repositoryURL}, RepositoryCloneCredential{})
		if err != ErrInvalid {
			t.Fatalf("url=%q err=%v", repositoryURL, err)
		}
	}
}

func TestServiceMapsCloneErrorCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(writer).Encode(map[string]string{"code": "existing"})
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	_, err := service.CloneRepository(t.Context(), memberPrincipal(), RepositoryCloneRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", URL: "git@git.example.test:acme/repo.git"}, RepositoryCloneCredential{})
	if err != ErrCloneExisting {
		t.Fatalf("err=%v", err)
	}
}

func newTestService(t *testing.T, baseURL string) *Service {
	t.Helper()
	service, err := New(Config{AgentSessionModels: passthroughAgentModels{}, ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: baseURL, Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

type passthroughAgentModels struct{}

func (passthroughAgentModels) Open(_ context.Context, _, _, _ string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
	return model, func() {}, nil
}

func memberPrincipal() iam.Principal {
	return iam.Principal{SubjectID: "user-1", Roles: []iam.Role{iam.RoleWorkspaceMember}, WorkspaceIDs: []string{"workspace-1"}}
}

func TestProjectRepositoryProgressValidatesRuntimeSnapshotAndOldRuntime(t *testing.T) {
	for _, raw := range []string{
		`{"repositories":[],"truncated":false,"cloneProgress":[{"id":"job-1","path":"repositories/repo","stage":"receiving","percent":62},{"id":"job-2","path":"repositories/other","stage":"connecting"},{"id":"bad","path":"repositories/repo","stage":"receiving","percent":101},{"id":"bad","path":"repositories/repo","stage":"secret-token"},{"id":"bad","path":"/private/repo","stage":"checkout","percent":50}]}`,
		`{"repositories":[],"truncated":false}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("projectId") != "project-1" {
				t.Error("missing project scope")
			}
			_, _ = w.Write([]byte(raw))
		}))
		service := newTestService(t, server.URL)
		result, err := service.ListProjectRepositories(t.Context(), memberPrincipal(), "workspace-1", "project-1")
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, "cloneProgress") {
			if len(result.CloneProgress) != 2 || *result.CloneProgress[0].Percent != 62 || result.CloneProgress[1].Percent != nil {
				t.Fatalf("progress=%+v", result.CloneProgress)
			}
		} else if len(result.CloneProgress) != 0 {
			t.Fatal("old runtime must not invent progress")
		}
	}
}

func TestCloneClientAllowsLongTransfersAndKeepsOrdinaryReadsBounded(t *testing.T) {
	service := newTestService(t, "http://runtime.invalid")
	if service.cloneClient.Timeout < 15*time.Minute || service.client.Timeout > 15*time.Second {
		t.Fatalf("clone=%v read=%v", service.cloneClient.Timeout, service.client.Timeout)
	}
}
