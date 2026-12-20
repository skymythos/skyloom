package desktop

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// 下面三种 fake 脚本用于在没有真实 Xvfb 的环境验证 supervisor 的参数、就绪、失败与回收。
const (
	// cooperativeX11VNC 先在同进程组派生长生命周期孙进程并落盘 PID，再记录参数；
	// 这样参数可见时孙进程一定已存在，取消后可断言整个进程组被回收。
	cooperativeX11VNC = `sleep 60 &
printf '%s' "$!" > "$FAKE_GRANDCHILD"
{ printf 'x11vnc'; for arg in "$@"; do printf ' %s' "$arg"; done; printf '\n'; } >> "$FAKE_X11VNC_LOG"
exec sleep 30`
	// cooperativeWebsockify 记录参数后保持运行，等待取消。
	cooperativeWebsockify = `{ printf 'websockify'; for arg in "$@"; do printf ' %s' "$arg"; done; printf '\n'; } >> "$FAKE_WEBSOCKIFY_LOG"
exec sleep 30`
	// failingX11VNC 在就绪前立即失败，用于验证启动失败传播。
	failingX11VNC = `printf 'x11vnc failed\n' >&2
exit 1`
	// crashingWebsockify 在就绪后退出，用于验证监督阶段的异常传播与兄弟进程回收。
	crashingWebsockify = `sleep 0.2
exit 1`
)

// lockedBuffer 支持服务 goroutine 写、测试 goroutine 并发读。
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (buffer *lockedBuffer) Write(value []byte) (int, error) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.buf.Write(value)
}

func (buffer *lockedBuffer) String() string {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.buf.String()
}

type fixture struct {
	socketDir  string
	x11vncLog  string
	webLog     string
	grandchild string
	x11vnc     string
	websockify string
}

// newFixture 创建真实 Unix socket（模拟 Xvfb 的 display）与记录参数的 fake 可执行文件。
func newFixture(t *testing.T, x11vncBody, websockifyBody string) *fixture {
	t.Helper()
	root := t.TempDir()
	// Unix socket 路径上限约 104 字节；macOS 的 t.TempDir 路径过长，使用 /tmp 下的短目录。
	socketDir := shortTempDir(t)
	listener, err := net.Listen("unix", filepath.Join(socketDir, "X99"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	fixture := &fixture{
		socketDir:  socketDir,
		x11vncLog:  filepath.Join(root, "x11vnc.log"),
		webLog:     filepath.Join(root, "websockify.log"),
		grandchild: filepath.Join(root, "grandchild.pid"),
	}
	t.Setenv("FAKE_X11VNC_LOG", fixture.x11vncLog)
	t.Setenv("FAKE_WEBSOCKIFY_LOG", fixture.webLog)
	t.Setenv("FAKE_GRANDCHILD", fixture.grandchild)
	fixture.x11vnc = writeFake(t, root, "x11vnc", x11vncBody)
	fixture.websockify = writeFake(t, root, "websockify", websockifyBody)
	return fixture
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "fusion-desktop-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func writeFake(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func (fixture *fixture) options(stdout io.Writer) Options {
	return Options{
		Display:         ":99",
		Port:            16080,
		VNCPort:         15900,
		X11VNC:          fixture.x11vnc,
		Websockify:      fixture.websockify,
		NoVNCWeb:        "/usr/share/novnc",
		X11SocketDir:    fixture.socketDir,
		Stdout:          stdout,
		Stderr:          io.Discard,
		StartupTimeout:  5 * time.Second,
		ShutdownTimeout: 3 * time.Second,
		Probe:           func(context.Context, string) error { return nil },
	}
}

func TestServeStartsWithExpectedArgumentsAndReportsReady(t *testing.T) {
	fixture := newFixture(t, cooperativeX11VNC, cooperativeWebsockify)
	stdout := &lockedBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, fixture.options(stdout)) }()
	waitFor(t, "就绪标记", func() bool { return strings.Contains(stdout.String(), ReadyMarker+"\n") })
	// 注入的 Probe 立即成功，就绪标记可能先于 fake 脚本写参数；等参数与孙进程 PID 都可见再断言。
	waitFor(t, "子进程参数", func() bool {
		return len(readLines(t, fixture.x11vncLog)) == 1 && len(readLines(t, fixture.webLog)) == 1
	})

	if got, want := readLines(t, fixture.x11vncLog)[0], "x11vnc -display :99 -localhost -nopw -forever -shared -rfbport 15900"; got != want {
		t.Fatalf("x11vnc 参数错误: %q", got)
	}
	if got, want := readLines(t, fixture.webLog)[0], "websockify --web /usr/share/novnc 127.0.0.1:16080 127.0.0.1:15900"; got != want {
		t.Fatalf("websockify 参数错误: %q", got)
	}
	if got := stdout.String(); got != ReadyMarker+"\n" {
		t.Fatalf("stdout 应只包含就绪标记: %q", got)
	}

	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("取消后应正常退出: %v", err)
	}
	fixture.assertGroupReclaimed(t)
}

func TestServeRejectsMissingDisplayBeforeStartingChildren(t *testing.T) {
	fixture := newFixture(t, cooperativeX11VNC, cooperativeWebsockify)
	options := fixture.options(io.Discard)
	options.X11SocketDir = t.TempDir() // 空目录：没有 X99 socket
	err := Serve(t.Context(), options)
	if !errors.Is(err, ErrDisplayMissing) {
		t.Fatalf("应返回 ErrDisplayMissing: %v", err)
	}
	if !strings.Contains(err.Error(), "有头模式") {
		t.Fatalf("错误应提示先开启有头模式: %v", err)
	}
	if _, statErr := os.Stat(fixture.x11vncLog); !os.IsNotExist(statErr) {
		t.Fatal("display 缺失时不应启动子进程")
	}
}

func TestServeRejectsInvalidOptions(t *testing.T) {
	fixture := newFixture(t, cooperativeX11VNC, cooperativeWebsockify)
	cases := []struct {
		name   string
		mutate func(*Options)
		check  func(error) bool
	}{
		{name: "远程 display", mutate: func(options *Options) { options.Display = "localhost:99" }, check: func(err error) bool { return errors.Is(err, ErrInvalidDisplay) }},
		{name: "非法 display", mutate: func(options *Options) { options.Display = ":abc" }, check: func(err error) bool { return errors.Is(err, ErrInvalidDisplay) }},
		{name: "端口越界", mutate: func(options *Options) { options.Port = -1 }, check: func(err error) bool { return strings.Contains(err.Error(), "--port") }},
		{name: "VNC 端口越界", mutate: func(options *Options) { options.VNCPort = 70000 }, check: func(err error) bool { return strings.Contains(err.Error(), "--vnc-port") }},
		{name: "端口冲突", mutate: func(options *Options) { options.Port = 15900 }, check: func(err error) bool { return strings.Contains(err.Error(), "不能相同") }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			options := fixture.options(io.Discard)
			testCase.mutate(&options)
			err := Serve(t.Context(), options)
			if err == nil || !testCase.check(err) {
				t.Fatalf("期望参数错误，实际: %v", err)
			}
		})
	}
	if _, statErr := os.Stat(fixture.x11vncLog); !os.IsNotExist(statErr) {
		t.Fatal("参数非法时不应启动子进程")
	}
}

func TestServePropagatesStartupFailure(t *testing.T) {
	fixture := newFixture(t, failingX11VNC, cooperativeWebsockify)
	options := fixture.options(io.Discard)
	// 让探测阻塞，保证 x11vnc 的退出事件先被观察到。
	options.Probe = func(ctx context.Context, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	}
	err := Serve(t.Context(), options)
	if !errors.Is(err, ErrChildExited) || !strings.Contains(err.Error(), "x11vnc") {
		t.Fatalf("应传播 x11vnc 启动失败: %v", err)
	}
	if lines := readLines(t, fixture.webLog); len(lines) != 0 {
		t.Fatalf("x11vnc 失败后不应启动 websockify: %q", lines)
	}
}

func TestServeReportsChildExitAndReclaimsPeer(t *testing.T) {
	fixture := newFixture(t, cooperativeX11VNC, crashingWebsockify)
	stdout := &lockedBuffer{}
	err := Serve(t.Context(), fixture.options(stdout))
	if !errors.Is(err, ErrChildExited) || !strings.Contains(err.Error(), "websockify") {
		t.Fatalf("应传播 websockify 异常退出: %v", err)
	}
	if !strings.Contains(stdout.String(), ReadyMarker) {
		t.Fatalf("应在就绪后报告异常: %q", stdout.String())
	}
	fixture.assertGroupReclaimed(t)
}

func TestServeCancelBeforeReadyReclaimsChildren(t *testing.T) {
	fixture := newFixture(t, cooperativeX11VNC, cooperativeWebsockify)
	options := fixture.options(io.Discard)
	options.Probe = func(ctx context.Context, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, options) }()
	// 孙进程 PID 落盘说明 x11vnc 已启动且进程组已建立，此时取消才有回收意义。
	waitFor(t, "x11vnc 启动", func() bool {
		_, err := os.Stat(fixture.grandchild)
		return err == nil
	})
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("就绪前取消应正常退出: %v", err)
	}
	fixture.assertGroupReclaimed(t)
}

func TestDisplaySocket(t *testing.T) {
	valid := map[string]string{":99": "X99", ":99.0": "X99", ":0": "X0", ":123": "X123"}
	for display, socketName := range valid {
		got, err := DisplaySocket(display, "/tmp/.X11-unix")
		if err != nil || got != filepath.Join("/tmp/.X11-unix", socketName) {
			t.Fatalf("%s: %q, %v", display, got, err)
		}
	}
	for _, display := range []string{"", "localhost:99", ":abc", ":99:0", ":99.0.1"} {
		if _, err := DisplaySocket(display, "/tmp/.X11-unix"); !errors.Is(err, ErrInvalidDisplay) {
			t.Fatalf("%q 应返回 ErrInvalidDisplay: %v", display, err)
		}
	}
}

type desktopRegistrySpy struct {
	mu           sync.Mutex
	pids         []int
	unregistered int
}

func (s *desktopRegistrySpy) RegisterManagedRoot(pid int) func() {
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

func TestServeRegistersAndUnregistersManagedRoots(t *testing.T) {
	f := newFixture(t, cooperativeX11VNC, cooperativeWebsockify)
	registry := &desktopRegistrySpy{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, Options{
			X11VNC:          f.x11vnc,
			Websockify:      f.websockify,
			X11SocketDir:    f.socketDir,
			Stdout:          &lockedBuffer{},
			Stderr:          io.Discard,
			Probe:           func(context.Context, string) error { return nil },
			ProcessRegistry: registry,
		})
	}()
	waitFor(t, "desktop children registered", func() bool {
		registry.mu.Lock()
		defer registry.mu.Unlock()
		return len(registry.pids) == 2
	})
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	unreg := registry.unregistered
	registry.mu.Unlock()
	if unreg != 2 {
		t.Fatalf("unregistered = %d, want 2", unreg)
	}
}

func (fixture *fixture) assertGroupReclaimed(t *testing.T) {
	t.Helper()
	pid := readPID(t, fixture.grandchild)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("孙进程 %d 未被进程组回收", pid)
		case <-ticker.C:
		}
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		raw, err := os.ReadFile(path)
		if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
			pid, convertErr := strconv.Atoi(strings.TrimSpace(string(raw)))
			if convertErr != nil {
				t.Fatalf("非法 PID %q: %v", raw, convertErr)
			}
			return pid
		}
		select {
		case <-deadline.C:
			t.Fatalf("等待 PID 文件超时: %s", path)
			return 0
		case <-ticker.C:
		}
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

func TestServeExternalVNCWaitsAddressAndSkipsX11VNC(t *testing.T) {
	fixture := newFixture(t, failingX11VNC, cooperativeWebsockify)
	stdout := &lockedBuffer{}
	var probed []string
	var probedMu sync.Mutex
	options := fixture.options(stdout)
	options.ExternalVNC = true
	options.Probe = func(_ context.Context, address string) error {
		probedMu.Lock()
		probed = append(probed, address)
		probedMu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, options) }()
	waitFor(t, "ExternalVNC 就绪标记", func() bool { return strings.Contains(stdout.String(), ReadyMarker+"\n") })
	waitFor(t, "ExternalVNC websockify 参数", func() bool { return len(readLines(t, fixture.webLog)) == 1 })
	if _, statErr := os.Stat(fixture.x11vncLog); !os.IsNotExist(statErr) {
		t.Fatal("ExternalVNC 不应启动 x11vnc")
	}
	probedMu.Lock()
	gotProbed := append([]string(nil), probed...)
	probedMu.Unlock()
	if len(gotProbed) != 2 || gotProbed[0] != "127.0.0.1:15900" || gotProbed[1] != "127.0.0.1:16080" {
		t.Fatalf("探测地址顺序异常: %v", gotProbed)
	}
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("ExternalVNC 取消后应正常退出: %v", err)
	}
}

func TestServeExternalVNCPropagatesProbeFailure(t *testing.T) {
	fixture := newFixture(t, failingX11VNC, cooperativeWebsockify)
	options := fixture.options(io.Discard)
	options.ExternalVNC = true
	options.Probe = func(context.Context, string) error { return errors.New("vnc not listening") }
	err := Serve(t.Context(), options)
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:15900") {
		t.Fatalf("应传播 VNC 端口探测失败: %v", err)
	}
	if lines := readLines(t, fixture.webLog); len(lines) != 0 {
		t.Fatalf("VNC 端口未就绪不应启动 websockify: %v", lines)
	}
}

func waitFor(t *testing.T, description string, condition func() bool) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("等待%s超时", description)
		case <-ticker.C:
		}
	}
}

func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Serve 未在期限内退出")
		return nil
	}
}
