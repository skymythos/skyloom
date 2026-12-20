package managed

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	taskruntime "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/runtime"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	sandboxprovider "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestMemberCloseRejectsNewExecutionsAndWaitsForCleanup(t *testing.T) {
	root := t.TempDir()
	started, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	legacyStarted, legacyRelease := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			<-r.Context().Done()
			close(cancelled)
		}
		<-release
	})
	legacy := NewSupervisorManagedEngine("user-1", root, func(context.Context, sandboxprovider.Sandbox, model.Resolved, func(taskruntime.ManagedEvent)) (taskruntime.ManagedRuntime, error) {
		close(legacyStarted)
		<-legacyRelease
		return nil, errors.New("legacy startup released")
	})
	engine := newTestMemberEngine(legacy, handler, 7)
	defer engine.Close()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release); close(legacyRelease) }) }
	defer unblock()
	request := managedEngineTestRequest()
	request.RuntimeID, request.ActionMode = "codex", "automatic"
	workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
	if _, err := engine.Start(t.Context(), request, workspace); err != nil {
		t.Fatal(err)
	}
	<-started
	legacyRequest := request
	legacyRequest.RuntimeID, legacyRequest.InvocationID = "", "starting-invocation"
	legacyDone := make(chan error, 1)
	go func() { _, err := engine.Start(t.Context(), legacyRequest, workspace); legacyDone <- err }()
	defer func() { unblock(); <-legacyDone }()
	<-legacyStarted
	closed := make(chan struct{}, 2)
	go func() { engine.Close(); closed <- struct{}{} }()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("legacy startup blocks cancellation of an active member")
	}
	go func() { engine.Close(); closed <- struct{}{} }()
	for _, runtime := range []string{"codex", ""} {
		request.RuntimeID, request.InvocationID = runtime, "late-invocation"
		if _, err := engine.Start(t.Context(), request, workspace); err == nil {
			t.Fatalf("Start during Close accepted runtime %q", runtime)
		}
	}
	select {
	case <-closed:
		t.Fatal("Close returned before execution cleanup")
	default:
	}
	// 先完成执行清理，再验证并发关闭共享同一次回收。
	unblock()
	for range 2 {
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not finish after execution cleanup")
		}
	}
	if _, err := engine.Start(t.Context(), request, workspace); err == nil {
		t.Fatal("Start after Close accepted")
	}
}

type blockingTaskRuntime struct {
	started chan struct{}
	once    sync.Once
}

func (r *blockingTaskRuntime) Close() error { return nil }
func (r *blockingTaskRuntime) ExecuteManaged(ctx context.Context, _ taskruntime.ManagedStageRequest) error {
	r.once.Do(func() { close(r.started) })
	<-ctx.Done()
	return ctx.Err()
}

func TestMemberCancelStopsLegacySupervisorExecution(t *testing.T) {
	root := t.TempDir()
	rt := &blockingTaskRuntime{started: make(chan struct{})}
	legacy := NewSupervisorManagedEngine("user-1", root, func(context.Context, sandboxprovider.Sandbox, model.Resolved, func(taskruntime.ManagedEvent)) (taskruntime.ManagedRuntime, error) {
		return rt, nil
	})
	engine := newTestMemberEngine(legacy, http.NotFoundHandler(), 7)
	defer engine.Close()

	request := managedEngineTestRequest()
	request.RuntimeID = ""
	workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	startedExec, err := engine.Start(t.Context(), request, workspace)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-rt.started:
	case <-time.After(2 * time.Second):
		t.Fatal("legacy supervisor runtime did not start")
	}
	if !engine.Active() {
		t.Fatal("engine should be active while legacy supervisor execution runs")
	}
	if err := engine.Cancel(t.Context(), managedrole.GetRequest{WorkspaceID: "other", ConversationID: request.ConversationID, ExecutionID: startedExec.ExecutionID}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("foreign cancel err=%v, want os.ErrNotExist", err)
	}
	getReq := managedrole.GetRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, ExecutionID: startedExec.ExecutionID}
	if err := engine.Cancel(t.Context(), getReq); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	got, err := engine.Get(t.Context(), getReq)
	if err != nil {
		t.Fatalf("get after cancel failed: %v", err)
	}
	if got.State != managedrole.StateFailed || got.ErrorCode != "managed_execution_failed" || engine.Active() {
		t.Fatalf("after cancel got=%+v active=%v", got, engine.Active())
	}
	if err := engine.Cancel(t.Context(), getReq); err != nil {
		t.Fatalf("idempotent cancel failed: %v", err)
	}
}
