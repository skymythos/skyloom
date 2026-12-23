package project

import (
	"encoding/base64"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadHTTPFilesAndGitRemainReadableAfterCleanup(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	writeRepoFile(t, thread.Repositories[0].WorktreePath, "hello.txt", "changed")
	writeRepoFile(t, filepath.Join(thread.RootPath, "artifacts"), "plot.bin", string([]byte{0, 255, 1, 2}))
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
	for _, cleaned := range []bool{false, true} {
		if cleaned {
			var err error
			thread, err = workspace.Cleanup(t.Context(), thread, true)
			if err != nil {
				t.Fatal(err)
			}
			thread.State = api.ThreadCleaned
			store.threads[thread.ID] = thread
		}
		var repositories sessionRepositoriesResponse
		decodeRepositoryResponse(t, serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=thread-one"), &repositories)
		if len(repositories.Repositories) != 1 || repositories.Repositories[0].Name != "repo-a" {
			t.Fatalf("repositories=%+v", repositories)
		}
		var changes sessionRepositoryChangesResponse
		decodeRepositoryResponse(t, serveRepository(t, handler, "/internal/v1/session-workspaces/repository-changes?workspaceId=workspace-1&conversationId=thread-one&repository=repo-a"), &changes)
		if len(changes.Files) != 1 || changes.Files[0].Path != "hello.txt" {
			t.Fatalf("changes=%+v", changes)
		}
		assertThreadHTTPFile(t, handler, "repositories", "repo-a/hello.txt", []byte("changed"))
		assertThreadHTTPFile(t, handler, "inputs", "brief.md", []byte("frozen brief"))
		assertThreadHTTPFile(t, handler, "artifacts", "plot.bin", []byte{0, 255, 1, 2})
	}
}

func assertThreadHTTPFile(t *testing.T, handler http.Handler, scope, name string, content []byte) {
	t.Helper()
	base := "?workspaceId=workspace-1&conversationId=thread-one&scope=" + scope
	var files sessionFileListResponse
	decodeRepositoryResponse(t, serveRepository(t, handler, "/internal/v1/session-workspaces/files"+base), &files)
	if len(files.Files) == 0 {
		t.Fatal("empty file list")
	}
	var read sessionFileReadResponse
	decodeRepositoryResponse(t, serveRepository(t, handler, "/internal/v1/session-workspaces/file"+base+"&path="+name+"&offset=0&limit=1024"), &read)
	if read.ContentBase64 != base64.StdEncoding.EncodeToString(content) || !read.EOF {
		t.Fatalf("scope=%s read=%+v", scope, read)
	}
}

func TestThreadHTTPGitRejectsUndeclaredRepositoriesAndMissingDiffs(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
	base := "/internal/v1/session-workspaces/repository-diff?workspaceId=workspace-1&conversationId=thread-one&"
	for _, query := range []string{"repository=other-thread&path=hello.txt", "repository=repo-a&path=hello.txt", "repository=../outside&path=hello.txt"} {
		response := serveRepository(t, handler, base+query)
		if response.Code == http.StatusOK {
			t.Fatalf("undeclared change accepted: %s", query)
		}
	}
}

func TestThreadDirectoryCannotBeReboundToMutableProjectOrOtherThread(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	for _, root := range []string{thread.Context.Project.RootPath, filepath.Join(workspace.root, "threads", thread.WorkspaceID, thread.ProjectID, "other-thread")} {
		thread.RootPath = root
		store.threads[thread.ID] = thread
		_, err := ProjectDirectoryResolverForStore(store, workspace.root)(t.Context(), thread.WorkspaceID, thread.ID, "")
		if !errors.Is(err, conversations.ErrConflict) {
			t.Fatalf("rebound root accepted: %s %v", root, err)
		}
	}
	thread.RootPath = workspace.threadRoot(thread)
	thread.Title, thread.Revision = "renamed", 99
	if _, err := workspace.readManifest(thread); err != nil {
		t.Fatalf("mutable title invalidated binding: %v", err)
	}
}
