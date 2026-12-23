package project

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type unavailableThreadStore struct {
	*threadStoreFixture
	failure error
}

func (s *unavailableThreadStore) Thread(context.Context, string, string) (api.Thread, error) {
	return api.Thread{}, s.failure
}

func TestThreadScopeResolverDistinguishesActiveOrdinaryAndCleanedSessions(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	resolve := ThreadScopeResolver(store, workspace.root)
	root, err := resolve(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || root != thread.RootPath {
		t.Fatalf("active scope=%s %v", root, err)
	}
	root, err = resolve(t.Context(), thread.WorkspaceID, "ordinary")
	if err != nil || root != "" {
		t.Fatalf("ordinary session got Thread write scope: %s %v", root, err)
	}
	thread.State = api.ThreadCleaned
	store.threads[thread.ID] = thread
	if _, err = resolve(t.Context(), thread.WorkspaceID, thread.ID); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("cleaned write scope=%v", err)
	}
}

func TestThreadStoreFailureCannotFallBackToMutableProjectRoot(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	failure := errors.New("thread authority unavailable")
	store := &unavailableThreadStore{threadStoreFixture: &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}, failure: failure}
	if _, err := ProjectDirectoryResolverForStore(store, workspace.root)(t.Context(), thread.WorkspaceID, thread.ID, ""); !errors.Is(err, failure) {
		t.Fatalf("read root fell back after authority error: %v", err)
	}
	if _, err := ThreadExecutionRootResolver(store, workspace.root)(t.Context(), thread.WorkspaceID, thread.ID, ""); !errors.Is(err, failure) {
		t.Fatalf("execution root fell back after authority error: %v", err)
	}
	if err := ThreadAccessGuard(store)(t.Context(), thread.WorkspaceID, thread.ID); !errors.Is(err, failure) {
		t.Fatalf("IDE guard ignored authority error: %v", err)
	}
	handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
	assertThreadPostRejected(t, handler, "/prepare", thread)
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=thread-one")
	if response.Code == http.StatusOK {
		t.Fatal("repository list succeeded after authority failure")
	}
}

func TestThreadHTTPWriteLeaseRetainsRequestValidationAndLegacyCloneBehavior(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
	for _, body := range []string{
		"{broken",
		`{"workspaceId":"workspace-1","projectId":"project-1","url":"file:///forbidden"}`,
		`{"workspaceId":"workspace-1","conversationId":"ordinary","url":"file:///forbidden"}`,
		strings.Repeat("x", maxSessionFileEditBody+1),
	} {
		request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone")
		request.Body = io.NopCloser(strings.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid clone changed behavior: %d %s", response.Code, response.Body.String())
		}
	}
}

func TestThreadArchiveFileReaderRequiresValidManifestAndCompletionMarker(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"missing manifest", "missing complete marker"} {
		t.Run(fault, func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t, "repo-a")
			thread := preparedThread(t, workspace, seed)
			thread, err := workspace.Cleanup(t.Context(), thread, false)
			if err != nil {
				t.Fatal(err)
			}
			thread.State = api.ThreadCleaned
			store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
			handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
			name := filepath.Join(workspace.stateRoot(thread), "manifest.json")
			if fault == "missing complete marker" {
				name = filepath.Join(workspace.stateRoot(thread), "archive", ".complete")
			}
			if err = os.Remove(name); err != nil {
				t.Fatal(err)
			}
			response := serveRepository(t, handler, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=thread-one&scope=repositories&path=repo-a/hello.txt&offset=0&limit=1024")
			if response.Code == http.StatusOK {
				t.Fatal("unproven archive returned file data")
			}
		})
	}
}

func TestThreadFrozenContextValidationCannotBeReboundToAnotherProject(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	for _, mutate := range []func(*api.Thread){
		func(thread *api.Thread) { thread.ID = "../outside" },
		func(thread *api.Thread) { thread.Context.Project.ID = "other-project" },
	} {
		thread := seed
		mutate(&thread)
		if _, err := workspace.Prepare(t.Context(), thread); !errors.Is(err, conversations.ErrInvalid) {
			t.Fatalf("invalid frozen binding=%v", err)
		}
	}
}
