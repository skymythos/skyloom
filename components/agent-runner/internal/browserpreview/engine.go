package browserpreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/desktop"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// Installation 提供固定浏览器制品与跨功能使用租约，生命周期由调用方持有。
type Installation interface {
	Installed() bool
	AcquireInstallation(context.Context, func(int64, int64)) (string, func(), error)
}

// Engine 复用固定制品与桌面传输，只创建独立 profile/display/连接文件和进程组。
type Engine struct {
	Cache           Installation
	Root            string
	ResolveFiles    FileRootResolver
	ImportDownload  DownloadImporter
	ProcessRegistry interface{ RegisterManagedRoot(pid int) func() }
}

func (e *Engine) Installed() bool { return e.Cache.Installed() }

// Run 在当前会话结束前持有安装租约，返回前等待 Chrome、Xvfb、静态服务和视图全部回收。
func (e *Engine) Run(parent context.Context, id string, launch runnerv1.BrowserPreviewCommand, progress func(int64, int64), ready func(Runtime)) error {
	executable, release, err := e.Cache.AcquireInstallation(parent, progress)
	if err != nil {
		return err
	}
	defer release()
	if err := os.MkdirAll(e.Root, 0o700); err != nil {
		return err
	}
	directory, err := os.MkdirTemp(e.Root, "session-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(directory) }()
	display, releaseDisplay, err := reserveDisplay()
	if err != nil {
		return err
	}
	defer releaseDisplay()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	socketDirectory, err := os.MkdirTemp("/tmp", "fb-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(socketDirectory) }()
	port, vncPort, err := viewPorts()
	if err != nil {
		return err
	}
	browserDone, connection, err := startChrome(ctx, executable, directory, display, socketDirectory, vncPort, e.ProcessRegistry)
	if err != nil {
		return err
	}
	defer func() { cancel(); <-browserDone }()
	endpoint, err := awaitChrome(ctx, connection, browserDone)
	if err != nil {
		return err
	}
	return e.serveDesktop(ctx, directory, display, port, vncPort, endpoint, browserDone, launch, ready)
}

var previewDisplays = struct {
	sync.Mutex
	busy map[string]bool
}{busy: make(map[string]bool)}

func reserveDisplay() (string, func(), error) {
	previewDisplays.Lock()
	defer previewDisplays.Unlock()
	for number := 100; number < 200; number++ {
		name := strconv.Itoa(number)
		if previewDisplays.busy[name] {
			continue
		}
		_, socketErr := os.Lstat("/tmp/.X11-unix/X" + name)
		_, lockErr := os.Lstat("/tmp/.X" + name + "-lock")
		if errors.Is(socketErr, os.ErrNotExist) && errors.Is(lockErr, os.ErrNotExist) {
			previewDisplays.busy[name] = true
			return ":" + name, func() {
				previewDisplays.Lock()
				defer previewDisplays.Unlock()
				delete(previewDisplays.busy, name)
			}, nil
		}
	}
	return "", nil, errors.New("preview display capacity exceeded")
}

func startChrome(ctx context.Context, executable, directory, display, socketDirectory string, vncPort int, registry interface{ RegisterManagedRoot(pid int) func() }) (<-chan error, string, error) {
	connection := filepath.Join(directory, "connection.json")
	command := exec.CommandContext(ctx, "node", "/opt/fusion/browser/serve.mjs")
	command.Env = append(os.Environ(), "FUSION_BROWSER_EXECUTABLE="+executable,
		"FUSION_BROWSER_CONNECTION_FILE="+connection, "FUSION_BROWSER_MODE=headed",
		"FUSION_BROWSER_DISPLAY="+display, "FUSION_BROWSER_VNC_PORT="+strconv.Itoa(vncPort),
		"FUSION_BROWSER_PROFILE="+filepath.Join(directory, "profile"), "TMPDIR="+socketDirectory)
	command.Stdout = io.Discard
	command.Stderr = os.Stderr
	processgroup.ConfigureCancellation(command)
	command.Cancel = func() error {
		err := syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	if err := command.Start(); err != nil {
		return nil, "", err
	}
	var unregister func()
	if registry != nil && command.Process != nil {
		unregister = registry.RegisterManagedRoot(command.Process.Pid)
	}
	done := make(chan error, 1)
	go safego.Run("browserpreview.waitChrome", func() {
		err := command.Wait()
		if unregister != nil {
			unregister()
		}
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		done <- err
		close(done)
	})
	return done, connection, nil
}

func awaitChrome(ctx context.Context, connection string, done <-chan error) (string, error) {
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var value struct {
			WSEndpoint string `json:"wsEndpoint"`
		}
		if data, err := readConnection(connection); err == nil && json.Unmarshal(data, &value) == nil && value.WSEndpoint != "" {
			return value.WSEndpoint, nil
		}
		select {
		case <-startup.Done():
			return "", startup.Err()
		case <-done:
			return "", errors.New("preview Chrome exited before ready")
		case <-ticker.C:
		}
	}
}

func (e *Engine) serveDesktop(ctx context.Context, directory, display string, port, vncPort int, endpoint string, browserDone <-chan error, launch runnerv1.BrowserPreviewCommand, ready func(Runtime)) error {
	files := &fileServers{resolve: e.ResolveFiles, servers: map[string]*http.Server{}, urls: map[string]string{}}
	defer files.close()
	downloadCtx, stopDownloads := context.WithCancel(ctx)
	sink, err := startDownloads(downloadCtx, endpoint, filepath.Join(directory, "downloads"), e.ImportDownload)
	if err != nil {
		stopDownloads()
		return err
	}
	defer func() { stopDownloads(); sink.wait.Wait() }()
	controller := &cdpControl{endpoint: endpoint, files: files, sink: sink}
	if err := controller.downloads(ctx, launch.WorkspaceID, launch.ConversationID); err != nil {
		return err
	}
	viewReady := make(chan struct{})
	output := &readyMarker{ready: func() { close(viewReady) }}
	desktopCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go safego.Run("browserpreview.serveDesktop", func() {
		done <- desktop.Serve(desktopCtx, desktop.Options{Display: display, Port: port, VNCPort: vncPort, ExternalVNC: true, Stdout: output, Stderr: os.Stderr, ProcessRegistry: e.ProcessRegistry})
		close(done)
	})
	defer func() { cancel(); <-done }()
	if err := awaitView(ctx, viewReady, done); err != nil {
		return err
	}
	ready(Runtime{ViewURL: fmt.Sprintf("http://127.0.0.1:%d", port), ResizeSupported: true, Control: controller.apply, LastError: sink.errorCode, BindDownloads: sink.bind,
		UseBrowser: func(ctx context.Context, input sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
			return executeBrowserAction(ctx, endpoint, input)
		}, SetViewOnly: func(ctx context.Context, enabled bool) error {
			return desktop.SetTigerVNCViewOnly(ctx, display, enabled)
		}})
	return monitorView(ctx, browserDone, done)
}

func awaitView(ctx context.Context, ready <-chan struct{}, done <-chan error) error {
	select {
	case <-ready:
		return nil
	case <-done:
		return errors.New("preview view failed before ready")
	case <-ctx.Done():
		return ctx.Err()
	}
}
func monitorView(ctx context.Context, browserDone, desktopDone <-chan error) error {
	select {
	case err := <-desktopDone:
		if err != nil {
			return err
		}
		return errors.New("preview view exited")
	case <-browserDone:
		return errors.New("preview Chrome exited")
	case <-ctx.Done():
		return ctx.Err()
	}
}
func readConnection(name string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(name))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(filepath.Base(name))
}
func viewPorts() (int, int, error) {
	port, err := unusedPort()
	if err != nil {
		return 0, 0, err
	}
	vnc, err := unusedPort()
	if err != nil {
		return 0, 0, err
	}
	if port == vnc {
		return 0, 0, errors.New("preview port allocation conflict")
	}
	return port, vnc, nil
}

func unusedPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	return port, listener.Close()
}

type readyMarker struct {
	mu     sync.Mutex
	buffer string
	once   sync.Once
	ready  func()
}

func (w *readyMarker) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buffer += string(data)
	if len(w.buffer) > 4096 {
		w.buffer = w.buffer[len(w.buffer)-4096:]
	}
	if strings.Contains(w.buffer, desktop.ReadyMarker+"\n") {
		w.once.Do(w.ready)
	}
	return len(data), nil
}
