package runtimefeature

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

// 模拟 Node 边界而不下载浏览器；生产进程组的取消和临时目录清理仍真实执行。
func TestBrowserProcessReadinessCancellationAndCleanup(t *testing.T) {
	tools := t.TempDir()
	// 与真实 worker 一致：后代已启动才宣布 ready，取消测试不与尚未创建的子进程竞速。
	if err := os.WriteFile(filepath.Join(tools, "node"), []byte("#!/bin/sh\ntest \"$FUSION_BROWSER_MODE\" = headless || exit 9\nsleep 60 &\nchild=$!\nprintf 'FUSION_BROWSER_READY\\n'\nwait \"$child\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	driver := &BrowserDriver{root: t.TempDir(), manifest: browserManifest{Directory: "chrome-test"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- driver.Run(ctx, contract.ModeHeadless, func() { close(ready) }) }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("missing readiness")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("browser process did not exit")
	}
	entries, err := os.ReadDir(driver.root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "cache.lock" {
		t.Fatalf("temporary state leaked: %v %v", entries, err)
	}
}

func TestRuntimeExitWithoutReadyDoesNotClaimRunning(t *testing.T) {
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "node"), []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	driver := &BrowserDriver{root: t.TempDir()}
	if err := driver.Run(t.Context(), contract.ModeHeadless, func() { t.Error("unready process advertised readiness") }); err == nil {
		t.Fatal("process failure was lost")
	}
}

// 有头模式作为环境合同传给 Node worker；启动失败必须传播而不是静默降级为 headless。
func TestHeadedModeReachesWorkerAndCancelsCleanly(t *testing.T) {
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "node"), []byte("#!/bin/sh\ntest \"$FUSION_BROWSER_MODE\" = headed || exit 9\nprintf 'FUSION_BROWSER_READY\\n'\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	driver := &BrowserDriver{root: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- driver.Run(ctx, contract.ModeHeaded, func() { close(ready) }) }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("headed worker did not become ready")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("headed worker did not exit")
	}
}

// 真正创建Chrome形状的AF_UNIX socket：长HOME/cache路径不能成为socket临时根。
func TestLongCacheRootUsesShortPrivateSocketDirectoryAndCleansIt(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	probe := filepath.Join(tools, "socket_probe.py")
	code := `import os,pathlib,socket,time
root=os.environ['TMPDIR']
pathlib.Path(os.environ['BROWSER_SOCKET_RECORD']).write_text(root)
folder=pathlib.Path(root)/'org.chromium.Chromium.ABCDEF'
folder.mkdir()
sock=socket.socket(socket.AF_UNIX)
sock.bind(str(folder/'SingletonSocket'))
print('FUSION_BROWSER_READY',flush=True)
time.sleep(60)
`
	if err := os.WriteFile(probe, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	command := "#!/bin/sh\nexec " + strconv.Quote(python) + " " + strconv.Quote(probe) + "\n"
	if err := os.WriteFile(filepath.Join(tools, "node"), []byte(command), 0o700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(tools, "record")
	t.Setenv("BROWSER_SOCKET_RECORD", record)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := filepath.Join(t.TempDir(), strings.Repeat("long-home-", 8), strings.Repeat("cache-", 12))
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	driver := &BrowserDriver{root: root}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- driver.Run(ctx, contract.ModeHeadless, func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("Chrome-style socket failed under long cache root: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("socket never became ready")
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	temporary := string(data)
	if !strings.HasPrefix(temporary, "/tmp/fb-") || len(temporary) > 40 {
		t.Fatal("socket path is not short and independent", temporary)
	}
	info, err := os.Stat(temporary)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(info, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("browser socket process did not stop")
	}
	if _, err := os.Stat(temporary); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("socket directory leaked", err)
	}
}

func TestBrowserDriverRegistersAndUnregistersManagedRoot(t *testing.T) {
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "node"), []byte("#!/bin/sh\nprintf 'FUSION_BROWSER_READY\\n'\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	var regCount, unregCount int
	driver := &BrowserDriver{
		root: t.TempDir(),
		ProcessRegistry: managedRootFunc(func(pid int) func() {
			if pid > 0 {
				regCount++
			}
			return func() { unregCount++ }
		}),
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- driver.Run(ctx, contract.ModeHeadless, func() { close(ready) }) }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("browser driver did not become ready")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("browser driver did not exit")
	}
	if regCount != 1 || unregCount != 1 {
		t.Fatalf("registration = (%d, %d), want (1, 1)", regCount, unregCount)
	}
}

type managedRootFunc func(int) func()

func (f managedRootFunc) RegisterManagedRoot(pid int) func() { return f(pid) }
