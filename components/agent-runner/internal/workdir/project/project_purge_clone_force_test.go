package project

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestForceProjectPurgeStopsRunningGitCloneBeforeReservation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	started, remoteExited, releaseRemote := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	remote := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		select {
		case <-r.Context().Done():
		case <-releaseRemote:
		}
		close(remoteExited)
	}))
	defer remote.Close()
	defer close(releaseRemote)
	gate, finished, projectRoot := startForceCloneRequest(t, ctx, remote.URL)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("git clone never reached remote:", ctx.Err())
	}
	purger := &ProjectPurger{Gate: gate}
	release, err := purger.ForceReservePurge(ctx, "workspace", "project")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if response := <-finished; response.Code != http.StatusGatewayTimeout {
		t.Fatalf("clone cancellation: %d %s", response.Code, response.Body.String())
	}
	select {
	case <-remoteExited:
	case <-ctx.Done():
		t.Fatal("git transport remained alive after reservation:", ctx.Err())
	}
	if _, err = os.Stat(filepath.Join(projectRoot, "repositories", "repo")); !os.IsNotExist(err) {
		t.Fatalf("clone cleanup was incomplete at purge admission: %v", err)
	}
}

func startForceCloneRequest(t *testing.T, ctx context.Context, remote string) (*ProjectPurgeGate, <-chan *httptest.ResponseRecorder, string) {
	t.Helper()
	root := t.TempDir()
	projectRoot := filepath.Join(root, "projects", "workspace", "project")
	if err := os.MkdirAll(projectRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	handler := NewProjectSessionWorkspaceHandler(root, "user-1", func(context.Context, string, string, string) (string, error) { return projectRoot, nil })
	gate := &ProjectPurgeGate{}
	gated := gate.Handler(handler, nil)
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/clone?cloneId=force-clone")
	request.Body = io.NopCloser(jsonBody(`{"workspaceId":"workspace","projectId":"project","url":"` + remote + `/repo.git"}`))
	request = request.WithContext(ctx)
	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		gated.ServeHTTP(response, request)
		finished <- response
	}()
	return gate, finished, projectRoot
}
