package agentconversation_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
)

type projectThreadFixtureExecutor struct{ barriers string }

func (projectThreadFixtureExecutor) ProjectCapacity(context.Context, string, []string, []string) api.ProjectCapacity {
	return api.ProjectCapacity{Known: true, Limit: 8, Available: 8, Source: "fixture"}
}

func (e projectThreadFixtureExecutor) Run(ctx context.Context, request native.RunRequest, emit func(native.Event) error) error {
	if e.barriers != "" && strings.HasPrefix(request.Prompt, "[thread-work:hold]") {
		if err := e.hold(ctx, request.TurnID); err != nil {
			return err
		}
	}
	if strings.Contains(request.Prompt, "[thread-work:fail]") {
		cost := 0.02
		return emit(native.Event{Sequence: 1, Kind: "failed", ErrorCode: "thread_blocked", Text: "fixture execution failed: " + request.TurnID, InputTokens: 9, OutputTokens: 3, ReportedCostUSD: &cost})
	}
	cost := 0.04
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: "fixture execution completed: " + request.TurnID, InputTokens: 13, OutputTokens: 5, ReportedCostUSD: &cost})
}

func (e projectThreadFixtureExecutor) hold(ctx context.Context, id string) error {
	if filepath.Base(id) != id {
		return fmt.Errorf("invalid fixture turn")
	}
	if err := os.WriteFile(filepath.Join(e.barriers, id+".started"), nil, 0o600); err != nil {
		return err
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := os.WriteFile(filepath.Join(e.barriers, id+".cancel"), nil, 0o600); err != nil {
				return err
			}
			return e.waitRelease(id, ctx.Err())
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(e.barriers, id+".release")); err == nil {
				return nil
			}
		}
	}
}

func (e projectThreadFixtureExecutor) waitRelease(id string, canceled error) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-deadline.C:
			return canceled
		case <-ticker.C:
			if _, err := os.Stat(filepath.Join(e.barriers, id+".release")); err == nil {
				return canceled
			}
		}
	}
}
func (projectThreadFixtureExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func TestProjectThreadsFixtureServer(t *testing.T) {
	if os.Getenv("FUSION_PROJECT_THREADS_SERVER") != "1" {
		t.Skip("started by the control-plane integration test")
	}
	owner, data := os.Getenv("FUSION_DUAL_END_OWNER"), os.Getenv("FUSION_CONVERSATION_FIXTURE_DIR")
	if owner == "" || data == "" {
		t.Fatal("parent-owned identity and fixture directory are required")
	}
	root := filepath.Join(data, "workspace")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, stopSignals := projectThreadsFixtureContext(t)
	t.Cleanup(stopSignals)
	store := projectThreadFixtureStore(t, data, root, owner)
	executor := projectThreadFixtureExecutor{}
	if os.Getenv("FUSION_THREAD_WORK_BARRIERS") == "1" {
		executor.barriers = filepath.Join(data, "barriers")
		if err := os.MkdirAll(executor.barriers, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	selected, configureThreadWorkspace := projectThreadsSelectedExecutor(t, store, root, owner, executor)
	if os.Getenv("FUSION_MAIN_INPUT_FIXTURE") == "1" {
		selected = &mainInputFixtureExecutor{fallback: selected, barrier: executor, runs: map[string]*mainInputFixtureRun{}}
	}
	server, err := conversations.NewServer(ctx, store, 7, selected)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	editor, err := project.OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = editor.Close() })
	workspaces := project.NewThreadWorkspace(root)
	store.SetThreadWorkspace(workspaces)
	configureThreadWorkspace(workspaces)
	resolver := project.ProjectDirectoryResolverForStore(store, root)
	files := project.WithThreadWorkspaces(project.NewControlledProjectSessionWorkspaceHandler(root, owner, resolver, editor, nil), store, workspaces)
	rpc := grpc.NewServer(grpc.MaxRecvMsgSize(api.MaxMessageBytes), grpc.MaxSendMsgSize(api.MaxMessageBytes))
	api.Register(rpc, server)
	t.Cleanup(rpc.Stop)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			rpc.ServeHTTP(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	httpServer := &http.Server{Handler: handler, Protocols: protocols}
	t.Cleanup(func() { _ = httpServer.Close() })
	go func() { _ = httpServer.Serve(listener) }()
	fmt.Fprintf(os.Stderr, "FUSION_PROJECT_THREADS_READY %s\n", listener.Addr().String())
	<-ctx.Done()
}

func projectThreadFixtureStore(t *testing.T, data, root, owner string) *conversations.Store {
	t.Helper()
	store, err := conversations.Open(filepath.Join(data, "conversations"), owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	memories, err := recordstest.New(recordstest.Config{Root: filepath.Join(data, "memory")})
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(memories)
	store.SetProjectRootResolver(project.DevelopmentProjectRootResolver(root))
	return store
}
