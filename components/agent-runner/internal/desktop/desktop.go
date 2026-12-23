// Package desktop 为 Sandbox 中的有头浏览器提供按需 noVNC 视图。
//
// 设计：桌面视图不是常驻 runtime feature，而是一次前台调用拥有的子进程组。
// 原因：只有用户需要远程查看或操作时才占用 VNC 与 HTTP 端口，调用结束（取消或信号）
// 必须回收整个进程组，不能留下监听端口或孤儿进程。安全边界：VNC 只监听 loopback，
// noVNC 只暴露固定静态目录，因此不向视图暴露 HOME 或项目文件。
package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// ReadyMarker 是视图可用后写入 stdout 的唯一就绪标记，供 CLI、容器 smoke 与调用方稳定断言。
	ReadyMarker = "FUSION_DESKTOP_READY"
	// childCount 是 supervisor 固定持有的子进程数量：x11vnc 与 websockify。
	childCount = 2
	// 默认值与 CLI 参数保持一致：有头浏览器的 Xvfb 使用 :99，noVNC 暴露 6080。
	defaultDisplay         = ":99"
	defaultPort            = 6080
	defaultVNCPort         = 5900
	defaultX11VNC          = "x11vnc"
	defaultVNCConfig       = "vncconfig"
	defaultWebsockify      = "websockify"
	defaultNoVNCWeb        = "/usr/share/novnc"
	defaultX11SocketDir    = "/tmp/.X11-unix"
	defaultStartupTimeout  = 10 * time.Second
	defaultShutdownTimeout = 3 * time.Second
	probeInterval          = 50 * time.Millisecond
	probeDialTimeout       = 300 * time.Millisecond
)

var (
	// ErrDisplayMissing 表示有头浏览器尚未创建 X display；调用方应先开启浏览器有头模式。
	ErrDisplayMissing = errors.New("desktop: X display 不存在")
	// ErrInvalidDisplay 表示 display 参数不是本地 X display 形式（如 :99）。
	ErrInvalidDisplay = errors.New("desktop: 非法 X display")
	// ErrChildExited 表示视图子进程在调用结束前自行退出。
	ErrChildExited = errors.New("desktop: 视图子进程提前退出")
)

// Options 描述一次 desktop serve 的输入；零值字段由 Serve 使用默认值。
//
// 可注入项（X11VNC/Websockify 可执行路径、X11SocketDir、Probe、超时与输出 writer）
// 让单元测试用 fake 脚本验证参数、就绪、失败传播与取消回收，不需要真实 Xvfb。
type Options struct {
	// Display 是有头浏览器使用的 X display，形如 ":99" 或 ":99.0"；空值默认 ":99"。
	Display string
	// Port 是 noVNC HTTP 端口；0 默认 6080。
	Port int
	// VNCPort 是 x11vnc 监听在本机 loopback 的 RFB 端口；0 默认 5900。
	VNCPort int
	// X11VNC 是 x11vnc 可执行文件路径；空值默认 "x11vnc"。
	X11VNC string
	// ExternalVNC 为 true 时表示 X display 自身已监听 VNCPort（如 Xtigervnc），
	// Serve 只等待该端口就绪并启动 websockify，不再拉起 x11vnc。
	ExternalVNC bool
	// Websockify 是 websockify 可执行文件路径；空值默认 "websockify"。
	Websockify string
	// NoVNCWeb 是 websockify 提供的 noVNC 静态目录；空值默认 "/usr/share/novnc"。
	NoVNCWeb string
	// X11SocketDir 是 X display socket 目录；空值默认 "/tmp/.X11-unix"。
	X11SocketDir string
	// Stdout 只接收一行就绪标记；空值默认 os.Stdout。
	Stdout io.Writer
	// Stderr 接收两个子进程的诊断，可能并发写入；空值默认 os.Stderr。
	Stderr io.Writer
	// StartupTimeout 是等待每个子进程监听端口的期限；0 默认 10s。
	StartupTimeout time.Duration
	// ShutdownTimeout 是发送 SIGTERM 后等待子进程退出的期限；0 默认 3s。
	ShutdownTimeout time.Duration
	// Probe 等待子进程监听地址；nil 使用 TCP 连接探测。
	Probe func(ctx context.Context, address string) error
	// ProcessRegistry 可选登记长生命周期根进程 PID（如 x11vnc/websockify），退出时注销。
	ProcessRegistry interface{ RegisterManagedRoot(pid int) func() }
}

// Serve 前台运行 x11vnc 与 websockify，直到 ctx 取消或任一子进程异常退出。
//
// 输入：ctx 控制生命周期（CLI 把 SIGINT/SIGTERM 映射为取消）；options 见 Options。
// 输出：子进程就绪后向 options.Stdout 写一行 ReadyMarker；取消时回收整个进程组并返回 nil；
// 启动失败或子进程提前退出时返回错误，errors.Is 可判定 ErrDisplayMissing 或 ErrChildExited。
// 副作用：启动两个子进程并占用 port 与 vncPort；返回前一定终止本次启动的全部子进程组。
// 边界：子进程异常退出后不再重启；只有本次调用启动的进程由本次调用回收。
func Serve(ctx context.Context, options Options) (result error) {
	config, err := options.config()
	if err != nil {
		return err
	}
	if err := requireDisplay(config); err != nil {
		return err
	}
	// 子进程由本次调用独占；取消路径统一经 stop 先 SIGTERM 再升级 SIGKILL 回收。
	service := &service{config: config, exited: make(chan childExit, childCount)}
	defer func() { result = errors.Join(result, service.stop()) }()
	if err := service.start(ctx); err != nil {
		if ctx.Err() != nil {
			return nil // 就绪前被取消属于正常前台退出，不再报告启动错误。
		}
		return err
	}
	if _, err := fmt.Fprintln(config.stdout, ReadyMarker); err != nil {
		return fmt.Errorf("desktop: 写入就绪标记失败: %w", err)
	}
	return service.wait(ctx)
}
