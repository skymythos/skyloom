package project

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionCloneGitHubBasenameAndDirectoryAliases(t *testing.T) {
	t.Parallel()
	repository := createHTTPGitFixture(t)
	files := http.FileServer(http.Dir(repository))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.Replace(r.URL.Path, "/.github.git", "/fixture.git", 1)
		r.URL.Path = strings.Replace(r.URL.Path, "/Remote Repo.git", "/fixture.git", 1)
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	for _, tc := range []struct{ directory, want, remote string }{
		{"", ".github", "/.github.git"},
		{"repo-1111111111111111/.github", "repo-1111111111111111/.github", "/.github.git"},
		{"repo-2222222222222222/-Repo", "repo-2222222222222222/-Repo", "/.github.git"},
		{"repo-3333333333333333/_Repo", "repo-3333333333333333/_Repo", "/.github.git"},
		{"repo-4444444444444444/Alias", "repo-4444444444444444/Alias", "/Remote%20Repo.git"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			body, err := json.Marshal(sessionCloneRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", URL: server.URL + tc.remote, Directory: tc.directory})
			if err != nil {
				t.Fatal(err)
			}
			response := cloneSessionWorkspace(t, handler, string(body))
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "repositories/"+tc.want) {
				t.Fatalf("clone status=%d body=%s", response.Code, response.Body.String())
			}
			checkout := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "repositories", tc.want)
			content, err := os.ReadFile(filepath.Join(checkout, "README.md"))
			if err != nil || string(content) != "fixture\n" {
				t.Fatalf("checkout=%q content=%q err=%v", checkout, content, err)
			}
			if duplicate := cloneSessionWorkspace(t, handler, string(body)); duplicate.Code != http.StatusConflict {
				t.Fatalf("replay changed existing checkout: status=%d body=%s", duplicate.Code, duplicate.Body.String())
			}
		})
	}
}

func TestSessionCloneRejectsUnsafeDirectoryNamesBeforeNetwork(t *testing.T) {
	t.Parallel()
	handler := newSessionWorkspaceHandler(t.TempDir(), "user-1")
	prepareSessionWorkspace(t, handler)
	for _, leaf := range []string{".", "..", ".git", ".fusion", "My Repo", " Repo", "Repo ", "Repo\tName", "Repo\x00Name", `Repo\Name`, strings.Repeat("N", 129)} {
		for _, directory := range []string{leaf, "repo-1111111111111111/" + leaf} {
			body, err := json.Marshal(sessionCloneRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", URL: "https://git.example/MyRepo.git", Directory: directory})
			if err != nil {
				t.Fatal(err)
			}
			response := cloneSessionWorkspace(t, handler, string(body))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("directory=%q status=%d body=%s", directory, response.Code, response.Body.String())
			}
		}
	}
}
