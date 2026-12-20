package agentconversation_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectThreadsNativeExecutor struct {
	manager *agentsession.Manager
	owner   string
}

// Run 直接委托正式Manager；Model和瞬态凭据完全来自CP的受管RunRequest。
func (e projectThreadsNativeExecutor) Run(ctx context.Context, in native.RunRequest, emit func(native.Event) error) error {
	return e.manager.Run(ctx, e.owner, 7, in, emit)
}
func (e projectThreadsNativeExecutor) Permission(ctx context.Context, in native.PermissionResponse) error {
	return e.manager.Permission(ctx, e.owner, 7, in)
}
func (e projectThreadsNativeExecutor) ProjectCapacity(ctx context.Context, workspace string, threads, queuedTurnIDs []string) api.ProjectCapacity {
	return e.manager.ProjectCapacity(ctx, workspace, threads, queuedTurnIDs)
}

// projectThreadsSelectedExecutor 只有显式opt-in使用真实CLI；普通合同测试保持受控executor。
// 受管模式使用隔离HOME/会话目录及正式Thread resolver，不读取用户额外扩展和skills。
func projectThreadsSelectedExecutor(t *testing.T, store *conversations.Store, root, owner string, fallback conversations.Executor) (conversations.Executor, func(*project.ThreadWorkspace)) {
	t.Helper()
	if os.Getenv("FUSION_PROJECT_THREADS_REAL_MODEL") != "1" {
		return fallback, func(*project.ThreadWorkspace) {}
	}
	paths, err := projectThreadsRealPaths()
	if err != nil {
		t.Fatal(err)
	}
	resolve := project.ThreadExecutionRootResolver(store, root)
	maxLiveSessions := 8
	if configured := os.Getenv("FUSION_PROJECT_THREADS_REAL_MAX_LIVE_SESSIONS"); configured != "" {
		maxLiveSessions, err = strconv.Atoi(configured)
		if err != nil || maxLiveSessions < 1 || maxLiveSessions > 8 {
			t.Fatal("FUSION_PROJECT_THREADS_REAL_MAX_LIVE_SESSIONS must be 1..8")
		}
	}
	manager, err := agentsession.New(agentsession.Config{NativeFactory: acpbot.New,
		Root: root, OwnerID: owner, Generation: 7, Questions: store,
		MaxLiveSessions:        maxLiveSessions,
		Commands:               map[string][]string{"pi": {paths.node, paths.bridge}},
		ResolveThreadWorkspace: project.ThreadScopeResolver(store, root),
		ResolveWorkingDirectory: func(ctx context.Context, workspace, conversation string) (string, error) {
			return resolve(ctx, workspace, conversation, "")
		}, NativeCommands: map[string]string{"pi": paths.pi},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	configure := func(workspaces *project.ThreadWorkspace) {
		workspaces.SetQuiesce(func(ctx context.Context, workspace, directory string, _ bool) (func(), error) {
			return manager.QuiesceConversation(ctx, workspace, filepath.Base(directory))
		})
	}
	return projectThreadsNativeExecutor{manager, owner}, configure
}

type projectThreadsPiPaths struct{ node, bridge, pi string }

func projectThreadsRepoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(wd)
	if err != nil {
		dir = wd
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.work")); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("locate real Thread fixture repository root")
		}
		dir = parent
	}
}

func projectThreadsRealPaths() (projectThreadsPiPaths, error) {
	var paths projectThreadsPiPaths
	repoRoot, err := projectThreadsRepoRoot()
	if err != nil {
		return paths, err
	}
	adapter := filepath.Join(repoRoot, "libraries", "agentruntime", "npm", "pi-acp")
	paths.bridge = filepath.Join(adapter, "dist", "src", "cli.js")
	paths.node, err = exec.LookPath("node")
	if err != nil {
		return paths, errors.New("real Thread fixture requires Node.js")
	}
	paths.pi = os.Getenv("FUSION_PI_COMMAND")
	if paths.pi == "" {
		paths.pi = filepath.Join(adapter, "..", "node_modules", ".bin", "pi")
	}
	paths.pi, err = exec.LookPath(paths.pi)
	if err != nil {
		return paths, errors.New("real Thread fixture requires the Pi CLI")
	}
	for _, name := range []string{paths.node, paths.bridge, paths.pi} {
		info, e := os.Stat(name)
		if e != nil || !info.Mode().IsRegular() {
			return paths, errors.New("real Thread fixture runtime files are unavailable")
		}
	}
	return paths, nil
}

func TestProjectThreadsDefaultExecutorRemainsControlled(t *testing.T) {
	t.Setenv("FUSION_PROJECT_THREADS_REAL_MODEL", "")
	selected, _ := projectThreadsSelectedExecutor(t, nil, "", "", projectThreadFixtureExecutor{})
	if _, ok := selected.(projectThreadFixtureExecutor); !ok {
		t.Fatal("default fixture selected real executor")
	}
}

// projectThreadsFixtureContext 将真实E2E的中断转成正常退出，让正式Manager回收其进程组。
func projectThreadsFixtureContext(t *testing.T) (context.Context, context.CancelFunc) {
	if os.Getenv("FUSION_PROJECT_THREADS_REAL_MODEL") != "1" {
		return t.Context(), func() {}
	}
	return signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
}

// 真实OS中断必须让测试正常返回并执行资源cleanup，不能依赖Process.Kill的进程终止。
func TestProjectThreadsSignalRunsCleanupAndReapsChild(t *testing.T) {
	directory := t.TempDir()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, "-test.run", "^TestProjectThreadsSignalFixtureHelper$", "-test.timeout", "20s")
	command.Env = append(os.Environ(), "FUSION_PROJECT_THREADS_REAL_MODEL=1", "FUSION_THREAD_SIGNAL_PROBE="+directory)
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	finished := false
	t.Cleanup(func() {
		if !finished {
			_ = command.Process.Kill()
			<-exited
		}
	})
	pid := awaitProjectThreadSignalChild(t, directory)
	if err = command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-exited:
		finished = true
		if err != nil {
			t.Fatalf("interrupt did not return normally: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("signal cleanup timed out")
	}
	if _, err = os.Stat(filepath.Join(directory, "cleaned")); err != nil {
		t.Fatal("test cleanup did not run")
	}
	if err = syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("fixture child %d remains after cleanup: %v", pid, err)
	}
}
func TestProjectThreadsSignalFixtureHelper(t *testing.T) {
	directory := os.Getenv("FUSION_THREAD_SIGNAL_PROBE")
	if directory == "" {
		t.Skip("subprocess signal probe")
	}
	ctx, stop := projectThreadsFixtureContext(t)
	defer stop()
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
		if err := os.WriteFile(filepath.Join(directory, "cleaned"), nil, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(filepath.Join(directory, "child"), []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	<-ctx.Done()
}
func awaitProjectThreadSignalChild(t *testing.T, directory string) int {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(filepath.Join(directory, "child"))
		if err == nil {
			pid, e := strconv.Atoi(string(data))
			if e != nil {
				t.Fatal(e)
			}
			return pid
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatal("signal probe did not start its child")
			return 0
		}
	}
}
