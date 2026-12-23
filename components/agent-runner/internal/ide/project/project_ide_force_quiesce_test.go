package project

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type forcedLifecycleLauncher struct{ command, binary, root string }

func (l forcedLifecycleLauncher) Launch(ctx context.Context, config LaunchConfig) (Process, error) {
	config.SocketPath = filepath.Join(l.root, "server.sock")
	config.Environment = append(config.Environment, "FUSION_LIFECYCLE_BINARY="+l.binary, "FUSION_LIFECYCLE_ROOT="+l.root, "FUSION_LIFECYCLE_STARTUP=false")
	return (CodeServerLauncher{command: l.command}).Launch(ctx, config)
}

func TestForceQuiesceWorkspaceKillsActiveIDEProcessGroup(t *testing.T) {
	host, root := quiescenceHost(t)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "code-server")
	if err = os.WriteFile(script, []byte("#!/bin/sh\nexec \"$FUSION_LIFECYCLE_BINARY\" -test.run=TestCodeServerLifecycleHelper\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	host.launcher = forcedLifecycleLauncher{command: script, binary: binary, root: root}
	key := projectIDEKey(7, "workspace", root)
	instance, err := host.acquire(t.Context(), root, "workspace", key)
	if err != nil {
		t.Fatal(err)
	}
	instance.control.mu.Lock()
	instance.control.clients["dirty"] = &projectIDEClient{Dirty: true}
	instance.control.mu.Unlock()
	parent, child := waitLifecyclePID(t, filepath.Join(root, "parent")), waitLifecyclePID(t, filepath.Join(root, "child"))
	release, err := host.ForceQuiesceWorkspace(t.Context(), "workspace", root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	assertLifecycleProcessStopped(t, parent)
	assertLifecycleProcessStopped(t, child)
	if _, err = host.acquire(t.Context(), root, "workspace", key); err == nil {
		t.Fatal("new IDE entered permanent deletion")
	}
}

type forcedLateLauncher struct {
	started chan context.Context
	release chan struct{}
	process *projectIDEFakeProcess
}

func (l forcedLateLauncher) Launch(ctx context.Context, _ LaunchConfig) (Process, error) {
	l.started <- ctx
	<-l.release
	return l.process, nil
}

func TestForceQuiesceWorkspaceFencesLateStartupAfterCanceledWait(t *testing.T) {
	host, root := quiescenceHost(t)
	launcher := forcedLateLauncher{started: make(chan context.Context, 1), release: make(chan struct{}), process: newProjectIDEFakeProcess()}
	host.launcher = launcher
	key := projectIDEKey(7, "workspace", root)
	old := host.workspaceAdmission(t.Context(), key)
	started := make(chan error, 1)
	go func() { _, err := host.acquire(old, root, "workspace", key); started <- err }()
	launchContext := <-launcher.started
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan error, 1)
	go func() { _, err := host.ForceQuiesceWorkspace(ctx, "workspace", root); finished <- err }()
	<-launchContext.Done()
	cancel()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(launcher.release)
	if err := <-started; err == nil {
		t.Fatal("late IDE startup succeeded")
	}
	select {
	case <-launcher.process.Done():
	default:
		t.Fatal("late process survived canceled purge wait")
	}
	release, err := host.ForceQuiesceWorkspace(t.Context(), "workspace", root)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err = host.acquire(old, root, "workspace", key); err == nil {
		t.Fatal("old admission epoch recreated deleted runtime")
	}
}

func TestForceQuiesceWorkspaceCancelsActivePreviewAndKeepsOtherRequests(t *testing.T) {
	host, root := quiescenceHost(t)
	entered, exited := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(exited)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	port, _ := strconv.Atoi(u.Port())
	key := projectIDEKey(7, "workspace", root)
	host.previews[projectIDEPreviewScope{projectKey: key, conversationID: "conversation"}] = map[int]runnerv1.ProjectPreviewRegistration{port: {Port: port}}
	other, finishOther, err := host.beginWorkspaceRequest(t.Context(), "other-workspace")
	if err != nil {
		t.Fatal(err)
	}
	defer finishOther()
	request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("%sworkspace/conversations/conversation/preview/%d/", ProjectIDEPrefix, port), nil)
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	finished := make(chan struct{})
	go func() { host.ServeHTTP(httptest.NewRecorder(), request); close(finished) }()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	release, err := host.ForceQuiesceWorkspace(ctx, "workspace", root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	<-finished
	<-exited
	if other.Err() != nil {
		t.Fatal("unrelated workspace request was canceled")
	}
	if len(host.previews) != 0 {
		t.Fatal("preview registration survived permanent deletion")
	}
}

type retryStopProcess struct {
	*projectIDEFakeProcess
	mu     sync.Mutex
	failed bool
}

func (p *retryStopProcess) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.failed {
		p.failed = true
		return errors.New("injected process stop failure")
	}
	return p.projectIDEFakeProcess.Stop()
}

func TestForceQuiesceWorkspaceKeepsFailedStopForRetry(t *testing.T) {
	host, root := quiescenceHost(t)
	key := projectIDEKey(7, "workspace", root)
	instance, err := host.acquire(t.Context(), root, "workspace", key)
	if err != nil {
		t.Fatal(err)
	}
	instance.process = &retryStopProcess{projectIDEFakeProcess: instance.process.(*projectIDEFakeProcess)}
	if _, err = host.ForceQuiesceWorkspace(t.Context(), "workspace", root); err == nil {
		t.Fatal("failed process termination reported success")
	}
	if host.quiescing[key] || host.instances[key] != instance {
		t.Fatal("failed stop lost retry state or leaked reservation")
	}
	release, err := host.ForceQuiesceWorkspace(t.Context(), "workspace", root)
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
}
