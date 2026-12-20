package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// ProjectIDEPrefix 是项目 IDE 传输入口的稳定路由前缀。
const ProjectIDEPrefix = "/internal/v1/project-ide/workspaces/"

var errProjectIDECapacity = errors.New("project IDE capacity reached")

// LaunchConfig 是一次 IDE 进程启动所需的目录、身份和扩展配置。
type LaunchConfig struct {
	Root          string
	WorkspaceFile string
	SocketPath    string
	UserDataDir   string
	ExtensionsDir string
	Environment   []string
}

// Process 提供 IDE 进程的传输及退出控制。
type Process interface {
	Transport() http.RoundTripper
	Stop() error
	Done() <-chan error
}

// Launcher 负责创建可独立关闭和等待的 IDE 进程。
type Launcher interface {
	Launch(context.Context, LaunchConfig) (Process, error)
}

// Host 拥有项目 IDE 进程的共享、空闲回收和浏览器控制生命周期。
type Host struct {
	ctx           context.Context
	cancel        context.CancelFunc
	ownerID       string
	generation    uint64
	runtimeRoot   string
	extensions    string
	idleTTL       time.Duration
	resolve       func(context.Context, string, string, string) (string, error)
	fileRoots     func(context.Context, string, string, string) (*os.Root, error)
	launcher      Launcher
	activity      interface{ Begin() func() }
	mu            sync.Mutex
	instances     map[string]*projectIDEInstance
	quiescing     map[string]bool
	epochs        map[string]uint64
	accessGuard   func(context.Context, string, string) error
	previews      map[projectIDEPreviewScope]map[int]runnerv1.ProjectPreviewRegistration
	previewActive map[string]int
	requests      map[*workspaceRequest]struct{}
	closed        chan struct{}
	closeOnce     sync.Once
	wait          sync.WaitGroup
	startup       sync.WaitGroup
	closing       bool
}

type projectIDEInstance struct {
	workspaceFile string
	process       Process
	control       *projectIDEControl
	lastUsed      time.Time
	active        int
	ready         chan struct{}
	startErr      error
	stopErr       error
	cancel        context.CancelFunc
}

type projectIDERoute struct {
	workspaceID    string
	conversationID string
	suffix         string
}

type projectIDEPreviewScope struct {
	projectKey     string
	conversationID string
}

type projectIDEStatus struct {
	SchemaVersion string   `json:"schemaVersion"`
	Status        string   `json:"status"`
	Running       bool     `json:"running"`
	Generation    uint64   `json:"generation"`
	RootPath      string   `json:"rootPath"`
	Capabilities  []string `json:"capabilities"`
}

// NewProjectIDEHost 创建用户级项目 IDE 边界。resolver 始终是会话绑定项目与规范工作目录的
// 唯一权威；请求只能提交 Workspace/Conversation 标识，不能指定文件系统路径或切换项目。
// NewProjectIDEHost 绑定目录解析和进程启动能力，不在构造时启动 IDE。
func NewProjectIDEHost(ctx context.Context, ownerID string, generation uint64, runtimeRoot, extensions string, resolver func(context.Context, string, string, string) (string, error), launcher Launcher, activity interface{ Begin() func() }) (*Host, error) {
	if err := validateProjectIDEHost(ctx, ownerID, generation, runtimeRoot, extensions, resolver, launcher); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(runtimeRoot, 0o750); err != nil {
		return nil, fmt.Errorf("create project IDE runtime root: %w", err)
	}
	state, err := openProjectIDEState(runtimeRoot)
	if err != nil {
		return nil, err
	}
	if err := state.Close(); err != nil {
		return nil, err
	}
	if typed, ok := launcher.(CodeServerLauncher); ok && typed.ProcessRegistry == nil {
		if registrar, ok := activity.(interface{ RegisterManagedRoot(int) func() }); ok {
			typed.ProcessRegistry = registrar
			launcher = typed
		}
	}
	runtimeContext, cancel := context.WithCancel(ctx)
	host := &Host{ctx: runtimeContext, cancel: cancel, ownerID: ownerID, generation: generation, runtimeRoot: runtimeRoot, extensions: extensions, idleTTL: 30 * time.Minute, resolve: resolver, launcher: launcher, activity: activity, instances: map[string]*projectIDEInstance{}, previews: map[projectIDEPreviewScope]map[int]runnerv1.ProjectPreviewRegistration{}, closed: make(chan struct{})}
	host.wait.Add(1)
	go safego.Run("projectide.reap_idle", host.reapIdle)
	return host, nil
}

// validateProjectIDEHost 检查启动依赖和目录身份，不执行文件系统操作。
func validateProjectIDEHost(ctx context.Context, ownerID string, generation uint64, runtimeRoot, extensions string, resolver func(context.Context, string, string, string) (string, error), launcher Launcher) error {
	if ctx == nil || strings.TrimSpace(ownerID) == "" || generation == 0 || !filepath.IsAbs(runtimeRoot) || !filepath.IsAbs(extensions) || resolver == nil || launcher == nil {
		return errors.New("invalid project IDE configuration")
	}
	return nil
}

func (host *Host) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	route, err := parseProjectIDERoute(request.URL.Path)
	if err != nil {
		http.NotFound(writer, request)
		return
	}
	if strings.TrimSpace(request.Header.Get("X-Forwarded-User")) != host.ownerID || request.Header.Get("X-Fusion-Runtime-Generation") != strconv.FormatUint(host.generation, 10) {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	if !validProjectIDEAction(route.suffix) {
		http.NotFound(writer, request)
		return
	}
	// 静态文件以会话文件面板的只读 scope 授权；已归档 Thread 没有可写 IDE 根。
	if strings.HasPrefix(route.suffix, "/files/") {
		host.servePreviewFile(writer, request, route)
		return
	}
	root, err := host.resolve(request.Context(), route.workspaceID, route.conversationID, "")
	if err != nil || root == "" {
		http.Error(writer, "project IDE unavailable", http.StatusConflict)
		return
	}
	key := projectIDEKey(host.generation, route.workspaceID, root)
	if route.suffix == "/status" {
		if request.Method != http.MethodGet {
			methodNotAllowed(writer, http.MethodGet)
			return
		}
		host.serveStatus(writer, key, root)
		return
	}
	admissionContext := host.workspaceAdmission(request.Context(), key)
	admissionContext, finishRequest, err := host.beginWorkspaceRequest(admissionContext, key)
	if err != nil {
		http.Error(writer, "project IDE workspace is read only", http.StatusConflict)
		return
	}
	defer finishRequest()
	if err := host.checkAccess(admissionContext, route.workspaceID, route.conversationID); err != nil {
		http.Error(writer, "project IDE workspace is read only", http.StatusConflict)
		return
	}
	request = request.WithContext(admissionContext)
	if route.suffix == "/previews" {
		host.registerPreview(writer, request, route, key)
		return
	}
	if strings.HasPrefix(route.suffix, "/preview/") {
		host.proxyPreview(writer, request, route, key)
		return
	}
	var instance *projectIDEInstance
	if route.suffix == "/open" {
		if request.Method != http.MethodPost {
			methodNotAllowed(writer, http.MethodPost)
			return
		}
		instance, err = host.acquire(admissionContext, root, route.workspaceID, key)
	} else {
		instance, err = host.running(admissionContext, key, strings.HasPrefix(route.suffix, "/editor"))
	}
	if err != nil {
		if errors.Is(err, errProjectIDECapacity) {
			http.Error(writer, err.Error(), http.StatusTooManyRequests)
			return
		}
		http.Error(writer, "project IDE is not open", http.StatusConflict)
		return
	}
	if strings.HasPrefix(route.suffix, "/editor") {
		defer host.release(key)
		if host.activity != nil {
			defer host.activity.Begin()()
		}
	}
	if route.suffix == "/open" || route.suffix == "/commands" || route.suffix == "/events" {
		if route.suffix == "/open" {
			defer host.release(key)
		}
		instance.control.serveBrowser(writer, request, route, root, instance.workspaceFile, host.generation)
		return
	}
	if route.suffix != "/editor" && !strings.HasPrefix(route.suffix, "/editor/") {
		http.NotFound(writer, request)
		return
	}
	host.proxy(writer, request, route, instance)
}

func (host *Host) Close() error {
	host.closeOnce.Do(func() {
		host.mu.Lock()
		host.closing = true
		host.mu.Unlock()
		host.cancel()
		close(host.closed)
	})
	host.wait.Wait()
	host.startup.Wait()
	host.mu.Lock()
	instances := make([]*projectIDEInstance, 0, len(host.instances))
	for _, instance := range host.instances {
		instances = append(instances, instance)
	}
	host.instances = map[string]*projectIDEInstance{}
	host.mu.Unlock()
	var result error
	for _, instance := range instances {
		if instance.process == nil {
			continue
		}
		result = errors.Join(result, instance.process.Stop(), instance.control.Close())
	}
	return result
}

func (host *Host) serveStatus(writer http.ResponseWriter, key, root string) {
	host.mu.Lock()
	instance := host.instances[key]
	running := instance != nil && instance.process != nil && instance.startErr == nil
	host.mu.Unlock()
	status := "stopped"
	if running {
		status = "running"
	}
	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, projectIDEStatus{SchemaVersion: "fusion.project-ide-status/v1", Status: status, Running: running, Generation: host.generation, RootPath: root, Capabilities: []string{runnerv1.ProjectPreviewPathV1}})
}

func (host *Host) acquire(ctx context.Context, root, workspaceID, key string) (*projectIDEInstance, error) {
	host.mu.Lock()
	if host.closing || host.quiescing[key] || !host.admissionCurrent(ctx, key) {
		host.mu.Unlock()
		return nil, context.Canceled
	}
	if instance := host.instances[key]; instance != nil {
		ready := instance.ready
		host.mu.Unlock()
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		host.mu.Lock()
		defer host.mu.Unlock()
		if instance.startErr != nil || host.instances[key] != instance || host.quiescing[key] || !host.admissionCurrent(ctx, key) {
			return nil, errors.New("project IDE start failed")
		}
		instance.active++
		instance.lastUsed = time.Now()
		return instance, nil
	}
	if len(host.instances) >= 2 {
		var retired *projectIDEInstance
		for retiredKey, candidate := range host.instances {
			if candidate.process != nil && candidate.active == 0 && !candidate.control.hasDirtyClients() {
				retired = candidate
				delete(host.instances, retiredKey)
				break
			}
		}
		host.mu.Unlock()
		if retired == nil {
			return nil, errProjectIDECapacity
		}
		_ = retired.process.Stop()
		_ = retired.control.Close()
		return host.acquire(ctx, root, workspaceID, key)
	}
	// IDE 属于 Host 生命周期；保留本次请求上下文的值，取消由 Host 或永久删除接管。
	processContext, cancelProcess := context.WithCancel(context.WithoutCancel(ctx))
	instance := &projectIDEInstance{active: 1, lastUsed: time.Now(), ready: make(chan struct{}), cancel: host.bindProcessLifetime(cancelProcess)}
	epoch := host.epochs[key]
	host.instances[key] = instance
	host.startup.Add(1)
	host.mu.Unlock()
	defer host.startup.Done()
	return host.launchIDEInstance(processContext, instance, root, workspaceID, key, epoch)
}

func (host *Host) launchIDEInstance(processContext context.Context, instance *projectIDEInstance, root, workspaceID, key string, epoch uint64) (*projectIDEInstance, error) {
	base := filepath.Join(host.runtimeRoot, key)
	launchEnv, control, err := host.prepareIDEInstanceLaunch(root, workspaceID, base)
	if err != nil {
		return host.failStart(key, instance, err)
	}
	process, err := host.launcher.Launch(processContext, launchEnv)
	if err != nil {
		_ = control.Close()
		return host.failStart(key, instance, err)
	}
	return host.commitStartedIDEInstance(instance, process, control, launchEnv.WorkspaceFile, key, epoch)
}

func (host *Host) prepareIDEInstanceLaunch(root, workspaceID, base string) (LaunchConfig, *projectIDEControl, error) {
	userBase, err := projectIDEUserBase(host.runtimeRoot, workspaceID, root)
	if err != nil {
		return LaunchConfig{}, nil, err
	}
	userState, err := openProjectIDEState(userBase)
	if err != nil {
		return LaunchConfig{}, nil, err
	}
	defer func() { _ = userState.Close() }()
	if err := prepareProjectIDEUserState(userState); err != nil {
		return LaunchConfig{}, nil, err
	}
	runtimeState, err := openProjectIDEState(base)
	if err != nil {
		return LaunchConfig{}, nil, err
	}
	defer func() { _ = runtimeState.Close() }()
	workspaceFile, err := prepareProjectIDEWorkspace(runtimeState, root)
	if err != nil {
		return LaunchConfig{}, nil, err
	}
	extensionsDir, err := prepareProjectIDEExtensions(userState, host.extensions)
	if err != nil {
		return LaunchConfig{}, nil, err
	}
	control, err := newProjectIDEControl(filepath.Join(base, "control.sock"))
	if err != nil {
		return LaunchConfig{}, nil, err
	}
	return LaunchConfig{
		Root: root, WorkspaceFile: workspaceFile, SocketPath: filepath.Join(base, "server.sock"), UserDataDir: filepath.Join(userBase, "data"), ExtensionsDir: extensionsDir,
		Environment: []string{
			"FUSION_PROJECT_IDE_ROOT=" + root,
			"FUSION_PROJECT_IDE_WORKSPACE_FILE=" + workspaceFile,
			"FUSION_PROJECT_IDE_CONTROL_SOCKET=" + control.socketPath,
			"FUSION_PROJECT_IDE_CONTROL_TOKEN=" + control.token,
			"FUSION_PROJECT_IDE_WORKSPACE_ID=" + workspaceID,
			"FUSION_PROJECT_IDE_HANDSHAKE_ROOT=" + filepath.Join(base, "clients"),
		},
	}, control, nil
}

func projectIDEKey(generation uint64, workspaceID, root string) string {
	digest := sha256.Sum256([]byte(strconv.FormatUint(generation, 10) + "\x00" + workspaceID + "\x00" + filepath.Clean(root)))
	return fmt.Sprintf("g%d-%s", generation, hex.EncodeToString(digest[:12]))
}

// CodeServerLauncher 启动实际 code-server 进程。
type CodeServerLauncher struct {
	command         string
	extraArgs       []string
	startupTimeout  time.Duration
	ProcessRegistry interface{ RegisterManagedRoot(pid int) func() }
}

func (launcher CodeServerLauncher) Launch(ctx context.Context, config LaunchConfig) (Process, error) {
	command := strings.TrimSpace(launcher.command)
	if command == "" {
		command = "code-server"
	}
	timeout := launcher.startupTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	_ = os.Remove(config.SocketPath)
	arguments := []string{"--socket", config.SocketPath, "--socket-mode", "0660", "--auth", "none", "--disable-telemetry", "--disable-update-check", "--disable-proxy", "--user-data-dir", config.UserDataDir, "--extensions-dir", config.ExtensionsDir, "--idle-timeout-seconds", "0"}
	arguments = append(arguments, launcher.extraArgs...)
	if config.WorkspaceFile != "" {
		arguments = append(arguments, config.WorkspaceFile)
	} else {
		arguments = append(arguments, config.Root)
	}
	childCtx, cancel := context.WithCancel(ctx)
	child := exec.CommandContext(childCtx, command, arguments...)
	child.Dir = config.Root
	child.Env = append(os.Environ(), config.Environment...)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	processgroup.ConfigureCancellation(child)
	if err := child.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start project code-server: %w", err)
	}
	var unregister func()
	if launcher.ProcessRegistry != nil && child.Process != nil {
		unregister = launcher.ProcessRegistry.RegisterManagedRoot(child.Process.Pid)
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", config.SocketPath)
	}}
	process := &codeServerProjectIDEProcess{command: child, cancel: cancel, done: make(chan error, 1), stopped: make(chan struct{}), transport: transport}
	go safego.Run("projectide.code_server_wait", func() {
		waitErr := child.Wait()
		if unregister != nil {
			unregister()
		}
		process.done <- waitErr
		close(process.done)
	})
	if err := waitProjectIDESocket(ctx, config.SocketPath, timeout, process); err != nil {
		return nil, err
	}
	return process, nil
}
