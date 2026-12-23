package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// childExit 是一次子进程退出的结果；name 用于稳定区分 x11vnc 与 websockify。
type childExit struct {
	name string
	err  error
}

// asError 把子进程退出结果转换为可判断的错误；启动阶段与监督阶段的语义一致。
func (exit childExit) asError() error {
	if exit.err == nil {
		return fmt.Errorf("%w: %s 提前结束", ErrChildExited, exit.name)
	}
	return fmt.Errorf("%w: %s（%w）", ErrChildExited, exit.name, exit.err)
}

// child 是由 service 唯一拥有的子进程；done 在 Wait 返回后关闭，err 在关闭前写入。
type child struct {
	name       string
	command    *exec.Cmd
	done       chan struct{}
	unregister func()
	mu         sync.Mutex
	err        error
}

// service 按顺序启动并监督 x11vnc 与 websockify。
//
// 不变量：children 中的每个子进程都在独立进程组中，stop 返回前全部进程组已回收；
// exited 容量等于 childCount，观察者发送退出事件时永不阻塞。
type service struct {
	config   config
	mu       sync.Mutex
	children []*child
	exited   chan childExit
}

// start 先保证 loopback VNC 端口就绪（ExternalVNC 等待已有 Xtigervnc，否则启动 x11vnc），
// 再启动 websockify 并等待 HTTP 端口，确保就绪标记出现时两个端口都可连接；任一步失败立即返回错误。
func (s *service) start(ctx context.Context) error {
	if s.config.externalVNC {
		if err := s.waitAddress(ctx, "vnc", s.config.vncAddress); err != nil {
			return err
		}
	} else if err := s.startChild(ctx, "x11vnc", s.config.x11vnc, s.config.vncArguments(), s.config.vncAddress); err != nil {
		return err
	}
	return s.startChild(ctx, "websockify", s.config.websockify, s.config.webArguments(), s.config.httpAddress)
}

func (s *service) waitAddress(ctx context.Context, name, address string) error {
	probeContext, cancel := context.WithTimeout(ctx, s.config.startupTimeout)
	defer cancel()
	return probeError(name, address, s.config.probe(probeContext, address))
}

func (s *service) startChild(ctx context.Context, name, executable string, args []string, address string) error {
	child, err := s.launch(name, executable, args)
	if err != nil {
		return err
	}
	return s.waitListen(ctx, child, address)
}

// launch 启动一个独立进程组的子进程，并用 goroutine 把 Wait 结果写入 exited；
// 子进程的 stdout 也进入 stderr，保证调用方的 stdout 只有就绪标记。
//
// 原因：可执行文件路径需要可注入（测试用 fake 脚本），因此先 LookPath 再直接构造 exec.Cmd，
// 避免依赖 shell；子进程使用独立进程组，stop 按组回收，脚本派生的后代不会泄漏。
func (s *service) launch(name, executable string, args []string) (*child, error) {
	path, err := exec.LookPath(executable)
	if err != nil {
		return nil, fmt.Errorf("desktop: 查找 %s 可执行文件失败: %w", name, err)
	}
	command := &exec.Cmd{
		Path:        path,
		Args:        append([]string{executable}, args...),
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true},
		WaitDelay:   2 * time.Second,
	}
	command.Stdout = s.config.stderr
	command.Stderr = s.config.stderr
	child := &child{name: name, command: command, done: make(chan struct{})}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("desktop: 启动 %s 失败: %w", name, err)
	}
	if s.config.processRegistry != nil && command.Process != nil {
		child.unregister = s.config.processRegistry.RegisterManagedRoot(command.Process.Pid)
	}
	s.mu.Lock()
	s.children = append(s.children, child)
	s.mu.Unlock()
	go safego.Run("desktop.observeChild", func() { s.observe(child) })
	return child, nil
}

// observe 等待子进程退出并记录结果；exited 是缓冲通道，不会阻塞等待者。
func (s *service) observe(child *child) {
	err := child.command.Wait()
	if child.unregister != nil {
		child.unregister()
	}
	child.mu.Lock()
	child.err = err
	child.mu.Unlock()
	close(child.done)
	s.exited <- childExit{name: child.name, err: err}
}

// waitListen 等待子进程监听 address，同时监视它是否在就绪前退出。
//
// 输入：child 已启动；address 为 127.0.0.1:<port>；期限为 config.startupTimeout。
// 输出：端口可连接返回 nil；子进程先退出或等待超时返回带子进程名的错误。
func (s *service) waitListen(ctx context.Context, child *child, address string) error {
	probeContext, cancel := context.WithTimeout(ctx, s.config.startupTimeout)
	defer cancel()
	result := make(chan error, 1)
	go safego.Run("desktop.probeListen", func() { result <- s.config.probe(probeContext, address) })
	select {
	case err := <-result:
		return probeError(child.name, address, err)
	case exit := <-s.exited:
		return exit.asError()
	case <-probeContext.Done():
		return probeError(child.name, address, probeContext.Err())
	}
}

func probeError(name, address string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return fmt.Errorf("desktop: 等待 %s 监听 %s 超时: %w", name, address, err)
	default:
		return fmt.Errorf("desktop: 等待 %s 监听 %s 失败: %w", name, address, err)
	}
}

// wait 在就绪后监督两个子进程：取消是正常退出；任一子进程提前退出返回 ErrChildExited。
func (s *service) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return nil
	case exit := <-s.exited:
		return exit.asError()
	}
}

// stop 回收本次启动的所有子进程组：先 SIGTERM，超过 shutdownTimeout 后升级为 SIGKILL。
//
// 输出：全部回收返回 nil；SIGKILL 后仍在期限内未退出返回错误。
// 子进程被终止信号结束是预期结果，不作为错误返回。
func (s *service) stop() error {
	children := s.snapshot()
	if len(children) == 0 {
		return nil
	}
	for _, child := range children {
		signalGroup(child, syscall.SIGTERM)
	}
	if waitChildren(children, s.config.shutdownTimeout) {
		return nil
	}
	for _, child := range children {
		signalGroup(child, syscall.SIGKILL)
	}
	if waitChildren(children, s.config.shutdownTimeout) {
		return nil
	}
	return errors.New("desktop: 视图子进程未能在退出期限内回收")
}

func (s *service) snapshot() []*child {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*child(nil), s.children...)
}

func signalGroup(child *child, signal syscall.Signal) {
	if child.command.Process == nil {
		return
	}
	// 进程组已退出时返回 ESRCH，属于预期结果。
	_ = syscall.Kill(-child.command.Process.Pid, signal)
}

// waitChildren 在共享期限内等待全部子进程退出；重复调用对已关闭的 done 立即返回。
func waitChildren(children []*child, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for _, child := range children {
		select {
		case <-child.done:
		case <-deadline.C:
			return false
		}
	}
	return true
}

// tcpProbe 轮询连接 address，直到成功或上下文结束。
// 仅用于本机 loopback 端口，连接成功后立即关闭，不发送协议数据。
func tcpProbe(ctx context.Context, address string) error {
	dialer := net.Dialer{Timeout: probeDialTimeout}
	for {
		connection, err := dialer.DialContext(ctx, "tcp", address)
		if err == nil {
			_ = connection.Close()
			return nil
		}
		timer := time.NewTimer(probeInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
