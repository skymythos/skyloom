package project

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectRepositoryCloneAndListWithoutConversation(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storeRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := conversations.Open(storeRoot, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	store.SetProjectRootResolver(DevelopmentProjectRootResolver(root))
	project := api.Project{ID: "project-a", UserID: "owner", WorkspaceID: "workspace", Name: "A"}
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "create-a", Value: projectValue(t, project)}); err != nil {
		t.Fatal(err)
	}
	fixture := createHTTPGitFixture(t)
	server := httptest.NewServer(http.FileServer(http.Dir(fixture)))
	defer server.Close()
	handler := NewProjectSessionWorkspaceHandler(root, "user-1", ProjectDirectoryResolverForStore(store, root))
	if _, err = ProjectDirectoryResolverForStore(store, root)(t.Context(), "workspace", "", project.ID); err != nil {
		t.Fatalf("open project repositories: %v", err)
	}
	for _, directory := range []string{"first", "second"} {
		body, _ := json.Marshal(map[string]string{"workspaceId": "workspace", "projectId": project.ID, "url": server.URL + "/fixture.git", "directory": directory})
		response := cloneSessionWorkspace(t, handler, string(body))
		if response.Code != http.StatusOK {
			t.Fatalf("clone %s = %d: %s", directory, response.Code, response.Body.String())
		}
		if _, err = os.Stat(filepath.Join(root, "projects", "workspace", project.ID, "repositories", directory, "README.md")); err != nil {
			t.Fatal(err)
		}
	}
	request := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/repositories?workspaceId=workspace&projectId="+project.ID)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"name":"first"`) || !strings.Contains(response.Body.String(), `"name":"second"`) {
		t.Fatalf("list = %d: %s", response.Code, response.Body.String())
	}
	if _, err = os.Stat(filepath.Join(root, "sessions")); !os.IsNotExist(err) {
		t.Fatalf("project clone created a session directory: %v", err)
	}
}
