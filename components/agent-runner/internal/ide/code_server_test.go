package ide

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type managedRootSpy struct {
	mu           sync.Mutex
	pids         []int
	unregistered int
}

func (s *managedRootSpy) RegisterManagedRoot(pid int) func() {
	s.mu.Lock()
	s.pids = append(s.pids, pid)
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.unregistered++
			s.mu.Unlock()
		})
	}
}

func TestCodeServerLauncherRegistersAndUnregistersManagedRoot(t *testing.T) {
	launcher, binding, config := descendantCodeServer(t)
	registry := &managedRootSpy{}
	launcher.ProcessRegistry = registry
	process, err := launcher.Launch(t.Context(), binding, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Stop() })
	registry.mu.Lock()
	count, unregistered := len(registry.pids), registry.unregistered
	registry.mu.Unlock()
	if count != 1 || registry.pids[0] <= 0 || unregistered != 0 {
		t.Fatalf("registry after start = (%v, %d)", registry.pids, unregistered)
	}
	if err := process.Stop(); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	unregistered = registry.unregistered
	registry.mu.Unlock()
	if unregistered != 1 {
		t.Fatalf("unregistered after stop = %d, want 1", unregistered)
	}
}

func TestCodeServerStopClosesDescendantSocket(t *testing.T) {
	launcher, binding, config := descendantCodeServer(t)
	process, err := launcher.Launch(t.Context(), binding, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Stop() })
	if err := process.Stop(); err != nil {
		t.Fatal(err)
	}
	assertSocketClosed(t, config.SocketPath)
	if err := process.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestCodeServerContextClosesDescendantSocket(t *testing.T) {
	launcher, binding, config := descendantCodeServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	process, err := launcher.Launch(ctx, binding, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Stop() })
	cancel()
	select {
	case <-process.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("code-server parent did not stop")
	}
	assertSocketClosed(t, config.SocketPath)
}

// 模拟 code-server 的父进程和持有 Unix socket 的子进程。
func descendantCodeServer(t *testing.T) (CodeServerLauncher, runnerv1.SessionBinding, LaunchConfig) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("process lifecycle tests require python3")
	}
	root, err := os.MkdirTemp("/tmp", "fusion-ide-process-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	command := filepath.Join(root, "code-server")
	script := "#!" + python + "\n" + `import os,pathlib,socket,sys,time
path=sys.argv[sys.argv.index('--socket')+1]
pid=os.fork()
if pid==0:
 pathlib.Path(path+'.child').write_text(str(os.getpid()))
 server=socket.socket(socket.AF_UNIX)
 server.bind(path)
 server.listen()
 while True:
  conn,_=server.accept()
  conn.close()
else:
 while True:time.sleep(60)
`
	if err := os.WriteFile(command, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	config := LaunchConfig{SocketPath: filepath.Join(root, "server.sock")}
	t.Cleanup(func() {
		content, err := os.ReadFile(config.SocketPath + ".child")
		if err == nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(content)))
			if pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return CodeServerLauncher{Command: command}, runnerv1.SessionBinding{WorkDir: root}, config
}

func assertSocketClosed(t *testing.T, path string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		connection, err := net.DialTimeout("unix", path, 20*time.Millisecond)
		if err != nil {
			return
		}
		_ = connection.Close()
		select {
		case <-deadline.C:
			t.Fatal("code-server descendant still accepts connections after cancellation")
		case <-ticker.C:
		}
	}
}
