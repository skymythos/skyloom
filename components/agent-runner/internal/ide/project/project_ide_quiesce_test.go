package project

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func quiescenceHost(t *testing.T) (*Host, string) {
	t.Helper()
	root := projectIDETestDirectory(t)
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, projectIDETestDirectory(t), projectIDETestDirectory(t), func(context.Context, string, string, string) (string, error) {
		return root, nil
	}, &projectIDEFakeLauncher{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	return host, root
}

func TestQuiesceWorkspaceStopsOnlyRegisteredRoot(t *testing.T) {
	host, root := quiescenceHost(t)
	instance, err := host.acquire(t.Context(), root, "workspace", projectIDEKey(7, "workspace", root))
	if err != nil {
		t.Fatal(err)
	}
	host.release(projectIDEKey(7, "workspace", root))
	other := newProjectIDEFakeProcess()
	otherKey := projectIDEKey(7, "other", root)
	host.instances[otherKey] = &projectIDEInstance{process: other, control: instance.control}
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	select {
	case <-instance.process.Done():
	default:
		t.Fatal("registered process did not stop")
	}
	select {
	case <-other.Done():
		t.Fatal("unrelated workspace process was stopped")
	default:
	}
	if _, err = host.acquire(t.Context(), root, "workspace", projectIDEKey(7, "workspace", root)); err == nil {
		t.Fatal("new process admitted during cleanup")
	}
	release()
	release()
	if host.quiescing[projectIDEKey(7, "workspace", root)] {
		t.Fatal("cleanup reservation not released")
	}
}

func TestQuiesceWorkspaceRejectsActiveAndDirtyClients(t *testing.T) {
	host, root := quiescenceHost(t)
	key := projectIDEKey(7, "workspace", root)
	instance, err := host.acquire(t.Context(), root, "workspace", key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = host.QuiesceWorkspace(t.Context(), "workspace", root, true); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatalf("active IDE: %v", err)
	}
	host.release(key)
	instance.control.mu.Lock()
	instance.control.clients["client"] = &projectIDEClient{Dirty: true}
	instance.control.mu.Unlock()
	if _, err = host.QuiesceWorkspace(t.Context(), "workspace", root, false); !errors.Is(err, ErrWorkspaceDirty) {
		t.Fatalf("dirty IDE: %v", err)
	}
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, true)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestQuiesceEmptyWorkspaceAndInvalidRequests(t *testing.T) {
	host, root := quiescenceHost(t)
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = host.QuiesceWorkspace(t.Context(), "workspace", root, false); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatalf("overlapping cleanup: %v", err)
	}
	if _, err = host.running(t.Context(), projectIDEKey(7, "workspace", root), false); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatalf("late request: %v", err)
	}
	release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = host.QuiesceWorkspace(ctx, "workspace", root, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	for _, candidate := range []string{"relative", filepath.Join(root, "..") + "/."} {
		if _, err = host.QuiesceWorkspace(t.Context(), "workspace", candidate, false); err == nil {
			t.Fatalf("invalid root accepted: %s", candidate)
		}
	}
}

func TestIDEAccessGuardDeniesWritesButPreservesStatus(t *testing.T) {
	host, _ := quiescenceHost(t)
	host.SetAccessGuard(func(context.Context, string, string) error { return ErrWorkspaceBusy })
	for _, suffix := range []string{"/open", "/editor", "/commands", "/events", "/previews", "/preview/3000/"} {
		response := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/thread"+suffix, nil)
		if response.Code != http.StatusConflict {
			t.Fatalf("guard %s: %d", suffix, response.Code)
		}
	}
	response := projectIDERequest(t, host, http.MethodGet, ProjectIDEPrefix+"workspace/conversations/thread/status", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("read-only status: %d", response.Code)
	}
	host.SetAccessGuard(nil)
	if err := host.checkAccess(t.Context(), "workspace", "thread"); err != nil {
		t.Fatal(err)
	}
}

func TestIDECleanupRevokesLateOpenAndAllowsFreshAdmission(t *testing.T) {
	host, root := quiescenceHost(t)
	entered, resume := make(chan struct{}), make(chan struct{})
	host.SetAccessGuard(func(context.Context, string, string) error {
		close(entered)
		<-resume
		return nil
	})
	request := httptest.NewRequest(http.MethodPost, ProjectIDEPrefix+"workspace/conversations/thread/open", nil)
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, done := httptest.NewRecorder(), make(chan struct{})
	go func() { host.ServeHTTP(response, request); close(done) }()
	<-entered
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, false)
	if err != nil {
		t.Fatal(err)
	}
	release()
	close(resume)
	<-done
	if response.Code != http.StatusConflict || len(host.instances) != 0 {
		t.Fatalf("late IDE restarted: %d", response.Code)
	}
	host.SetAccessGuard(nil)
	fresh := projectIDERequest(t, host, http.MethodPost, request.URL.Path, nil)
	if fresh.Code != http.StatusCreated {
		t.Fatalf("fresh admission failed: %d %s", fresh.Code, fresh.Body.String())
	}
}

func TestIDEQuiescenceRejectsOldEpochForRunningInstance(t *testing.T) {
	host, root := quiescenceHost(t)
	key := projectIDEKey(7, "workspace", root)
	old := host.workspaceAdmission(t.Context(), key)
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, false)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err = host.acquire(old, root, "workspace", key); err == nil {
		t.Fatal("old admission created a process after cleanup")
	}
	fresh := host.workspaceAdmission(t.Context(), key)
	if _, err = host.acquire(fresh, root, "workspace", key); err != nil {
		t.Fatal(err)
	}
	host.release(key)
	if _, err = host.running(old, key, true); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatalf("old editor attached to fresh instance: %v", err)
	}
}

func TestIDEPreviewRegistrationBodyCannotOutliveCleanup(t *testing.T) {
	host, root := quiescenceHost(t)
	entered := make(chan struct{})
	host.SetAccessGuard(func(context.Context, string, string) error { close(entered); return nil })
	body, input := io.Pipe()
	t.Cleanup(func() { _ = body.Close(); _ = input.Close() })
	request := httptest.NewRequest(http.MethodPost, ProjectIDEPrefix+"workspace/conversations/thread/previews", body)
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, done := httptest.NewRecorder(), make(chan struct{})
	go func() { host.ServeHTTP(response, request); close(done) }()
	<-entered
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, false)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err = input.Write([]byte(`{"port":3000}`)); err != nil {
		t.Fatal(err)
	}
	_ = input.Close()
	<-done
	if response.Code != http.StatusConflict || len(host.previews) != 0 {
		t.Fatalf("late preview registration: %d %#v", response.Code, host.previews)
	}
}

func TestIDEPreviewLeaseBlocksCleanupWithoutIDEInstance(t *testing.T) {
	host, root := quiescenceHost(t)
	key := projectIDEKey(7, "workspace", root)
	scope := projectIDEPreviewScope{projectKey: key, conversationID: "thread"}
	host.previews[scope] = map[int]runnerv1.ProjectPreviewRegistration{3000: {Port: 3000}}
	old := host.workspaceAdmission(t.Context(), key)
	_, done, err := host.acquirePreview(old, key, "thread", 3000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = host.QuiesceWorkspace(t.Context(), "workspace", root, false); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatalf("active preview did not block cleanup: %v", err)
	}
	done()
	done()
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, false)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if len(host.previews) != 0 {
		t.Fatal("preview without IDE survived cleanup")
	}
	host.previews[scope] = map[int]runnerv1.ProjectPreviewRegistration{3000: {Port: 3000}}
	if _, _, err = host.acquirePreview(old, key, "thread", 3000); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatalf("late preview reached a fresh registration: %v", err)
	}
}
