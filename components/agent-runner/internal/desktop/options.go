package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// config 是 Options 归一化后的运行参数；Serve 只读取该结构，不再访问 Options 实例。
type config struct {
	display         string
	port            int
	vncPort         int
	x11vnc          string
	externalVNC     bool
	websockify      string
	noVNCWeb        string
	x11SocketDir    string
	startupTimeout  time.Duration
	shutdownTimeout time.Duration
	stdout          io.Writer
	stderr          io.Writer
	probe           func(ctx context.Context, address string) error
	processRegistry interface{ RegisterManagedRoot(pid int) func() }
	vncAddress      string
	httpAddress     string
}

// config 归一化默认值并校验参数。
//
// 输入：Options，其中 Display/Port/VNCPort 等零值表示使用默认值。
// 输出：完整 config；display 非本地形式或端口非法时返回错误且不产生副作用。
func (options Options) config() (config, error) {
	config := config{
		display:         options.Display,
		port:            options.Port,
		vncPort:         options.VNCPort,
		x11vnc:          options.X11VNC,
		externalVNC:     options.ExternalVNC,
		websockify:      options.Websockify,
		noVNCWeb:        options.NoVNCWeb,
		x11SocketDir:    options.X11SocketDir,
		startupTimeout:  options.StartupTimeout,
		shutdownTimeout: options.ShutdownTimeout,
		stdout:          options.Stdout,
		stderr:          options.Stderr,
		probe:           options.Probe,
		processRegistry: options.ProcessRegistry,
	}
	config.setDefaults()
	if _, err := DisplaySocket(config.display, config.x11SocketDir); err != nil {
		return config, err
	}
	if err := config.validatePorts(); err != nil {
		return config, err
	}
	config.vncAddress = net.JoinHostPort("127.0.0.1", strconv.Itoa(config.vncPort))
	config.httpAddress = net.JoinHostPort("127.0.0.1", strconv.Itoa(config.port))
	return config, nil
}

func (config *config) setDefaults() {
	config.setAddressDefaults()
	config.setToolDefaults()
	config.setRuntimeDefaults()
}

func (config *config) setAddressDefaults() {
	if config.display == "" {
		config.display = defaultDisplay
	}
	if config.port == 0 {
		config.port = defaultPort
	}
	if config.vncPort == 0 {
		config.vncPort = defaultVNCPort
	}
	if config.x11SocketDir == "" {
		config.x11SocketDir = defaultX11SocketDir
	}
}

func (config *config) setToolDefaults() {
	if config.x11vnc == "" {
		config.x11vnc = defaultX11VNC
	}
	if config.websockify == "" {
		config.websockify = defaultWebsockify
	}
	if config.noVNCWeb == "" {
		config.noVNCWeb = defaultNoVNCWeb
	}
}

func (config *config) setRuntimeDefaults() {
	if config.startupTimeout <= 0 {
		config.startupTimeout = defaultStartupTimeout
	}
	if config.shutdownTimeout <= 0 {
		config.shutdownTimeout = defaultShutdownTimeout
	}
	if config.stdout == nil {
		config.stdout = os.Stdout
	}
	if config.stderr == nil {
		config.stderr = os.Stderr
	}
	if config.probe == nil {
		config.probe = tcpProbe
	}
}

// validatePorts 要求两个端口都在 1-65535 且互不相同，否则 websockify 无法转发到 x11vnc。
func (config *config) validatePorts() error {
	if !validPort(config.port) {
		return fmt.Errorf("desktop: --port 必须在 1-65535 之间: %d", config.port)
	}
	if !validPort(config.vncPort) {
		return fmt.Errorf("desktop: --vnc-port 必须在 1-65535 之间: %d", config.vncPort)
	}
	if config.port == config.vncPort {
		return fmt.Errorf("desktop: --port 与 --vnc-port 不能相同: %d", config.port)
	}
	return nil
}

func validPort(port int) bool { return port > 0 && port <= 65535 }

var displayPattern = regexp.MustCompile(`^:([0-9]+)(?:\.[0-9]+)?$`)

// DisplaySocket 从 X display 名推导本地 X11 socket 路径。
//
// 输入：display 形如 ":99" 或带屏幕号的 ":99.0"；socketDir 是 X11 socket 目录。
// 输出：socket 路径（如 "/tmp/.X11-unix/X99"）；非本地 display 形式返回 ErrInvalidDisplay。
// 示例：DisplaySocket(":99", "/tmp/.X11-unix") → "/tmp/.X11-unix/X99", nil。
func DisplaySocket(display, socketDir string) (string, error) {
	match := displayPattern.FindStringSubmatch(display)
	if match == nil {
		return "", fmt.Errorf("%w: %q，应形如 :99", ErrInvalidDisplay, display)
	}
	return filepath.Join(socketDir, "X"+match[1]), nil
}

// requireDisplay 确认有头浏览器已经创建 X display socket。
//
// 输入：config 中的 display 与 socket 目录。
// 输出：socket 存在且为 Unix socket 时返回 nil；否则返回包装 ErrDisplayMissing 的错误，
// 并提示先开启有头模式。该检查发生在启动任何子进程之前，失败时没有副作用。
func requireDisplay(config config) error {
	path, err := DisplaySocket(config.display, config.x11SocketDir)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	switch {
	case err == nil && info.Mode()&os.ModeSocket != 0:
		return nil
	case err == nil:
		return fmt.Errorf("%w: %s 的 socket 路径 %s 存在但不是 Unix socket", ErrDisplayMissing, config.display, path)
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%w: %s（缺少 %s）。请先在附加功能中开启浏览器有头模式，再启动桌面视图", ErrDisplayMissing, config.display, path)
	default:
		return fmt.Errorf("desktop: 检查 X display %s 失败: %w", config.display, err)
	}
}

// vncArguments 返回 x11vnc 参数：只监听 loopback、无密码共享，端口固定为 --vnc-port。
func (config config) vncArguments() []string {
	return []string{"-display", config.display, "-localhost", "-nopw", "-forever", "-shared", "-rfbport", strconv.Itoa(config.vncPort)}
}

// webArguments 返回 websockify 参数：静态根为 noVNC 目录，HTTP 只监听 loopback 并转发到 loopback VNC。
// 视图服务与 VNC 都不绑定 Pod 网络；控制面若要代理，必须经 Sandbox 内受信代理或另行评审暴露范围。
func (config config) webArguments() []string {
	return []string{"--web", config.noVNCWeb, config.httpAddress, config.vncAddress}
}
