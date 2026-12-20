// Package browserpreview 拥有与 Agent 自动化分离的人工预览浏览器及有界重连租约。
package browserpreview

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

var (
	ErrInvalid          = errors.New("invalid browser preview command")
	ErrConflict         = errors.New("browser preview revision or session changed")
	ErrClosed           = errors.New("browser preview service closed")
	ErrAgentControl     = errors.New("browser control is not enabled for this conversation")
	ErrAgentUnsupported = errors.New("browser agent control is unavailable")
)

// Runtime 是已启动会话的固定画面地址与受信控制口；不序列化给浏览器。
type Runtime struct {
	ViewURL         string
	ResizeSupported bool
	Control         func(context.Context, runnerv1.BrowserPreviewCommand) error
	LastError       func() string
	BindDownloads   func(string, string)
	UseBrowser      func(context.Context, sessiontools.BrowserInput) (sessiontools.BrowserResult, error)
	SetViewOnly     func(context.Context, bool) error
}

// Driver 运行并监督单个独立浏览器，返回前必须回收其全部独占资源。
type Driver interface {
	Installed() bool
	Run(context.Context, string, runnerv1.BrowserPreviewCommand, func(int64, int64), func(Runtime)) error
}

// Config 指定监督上下文、默认两分钟重连宽限和实际浏览器驱动。
type Config struct {
	Context        context.Context
	Driver         Driver
	ReconnectGrace time.Duration
}

type session struct {
	id          string
	ctx         context.Context
	cancel      context.CancelFunc
	runtime     Runtime
	expires     time.Time
	connections int
	launch      runnerv1.BrowserPreviewCommand
	agentCancel context.CancelFunc
	agentDone   chan struct{}
}

type operation struct {
	command runnerv1.BrowserPreviewCommand
}

// Service 串行受理命令，异步监督浏览器；状态查询不会启动进程或延长租约。
type Service struct {
	commands   sync.Mutex
	mu         sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	driver     Driver
	grace      time.Duration
	status     runnerv1.BrowserPreviewStatus
	current    *session
	operations []operation
	closed     bool
	wait       sync.WaitGroup
	agentGate  chan struct{}
	agentHolds map[*agentBinding]struct{}
}

// New 创建默认关闭的服务；不恢复旧运行意图，不下载或启动浏览器。
func New(config Config) (*Service, error) {
	if config.Context == nil || config.Driver == nil {
		return nil, ErrInvalid
	}
	if config.ReconnectGrace <= 0 {
		config.ReconnectGrace = 2 * time.Minute
	}
	ctx, cancel := context.WithCancel(config.Context)
	s := &Service{ctx: ctx, cancel: cancel, driver: config.Driver, grace: config.ReconnectGrace, agentGate: make(chan struct{}, 1), agentHolds: make(map[*agentBinding]struct{})}
	s.status = runnerv1.BrowserPreviewStatus{State: "stopped", Revision: 1, Installed: s.driver.Installed(), UpdatedAt: time.Now().UTC()}
	s.wait.Add(1)
	go safego.Run("browserpreview.reap", s.reap)
	return s, nil
}

// Status 返回当前生命周期事实，不触碰进程或租约。
func (s *Service) Status() runnerv1.BrowserPreviewStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.status
	if s.current != nil && s.current.runtime.LastError != nil {
		status.ErrorCode = s.current.runtime.LastError()
	}
	return status
}

// Close 撤销画面连接并等待所有独占进程及租约监督任务结束；可重复调用。
func (s *Service) Close() {
	s.commands.Lock()
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.cancel()
		if s.current != nil {
			s.current.cancel()
		}
	}
	s.mu.Unlock()
	s.commands.Unlock()
	s.wait.Wait()
}

func (s *Service) reap() {
	defer s.wait.Done()
	interval := min(s.grace/4, 10*time.Second)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-ticker.C:
			s.expire(now)
		}
	}
}

func (s *Service) expire(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.current
	if current == nil || current.ctx.Err() != nil || current.connections > 0 || s.agentHeldLocked() || now.Before(current.expires) {
		return
	}
	current.cancel()
	s.status.State = "stopping"
	s.status.Revision++
	s.status.SessionID = ""
	s.status.UpdatedAt = now.UTC()
}

func (s *Service) startLocked(command runnerv1.BrowserPreviewCommand) error {
	if s.status.State == "stopping" {
		return ErrConflict
	}
	if s.current != nil {
		s.current.expires = time.Now().Add(s.grace)
		s.current.launch = command
		if s.current.runtime.BindDownloads != nil {
			s.current.runtime.BindDownloads(command.WorkspaceID, command.ConversationID)
		}
		return nil
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(s.ctx)
	current := &session{id: hex.EncodeToString(raw), ctx: ctx, cancel: cancel, expires: time.Now().Add(s.grace), launch: command}
	s.current = current
	s.status = runnerv1.BrowserPreviewStatus{State: "starting", Revision: s.status.Revision + 1, Installed: s.driver.Installed(), SessionID: current.id, UpdatedAt: time.Now().UTC()}
	s.wait.Add(1)
	go safego.Run("browserpreview.run", func() { s.run(current, command) })
	return nil
}

func (s *Service) run(current *session, launch runnerv1.BrowserPreviewCommand) {
	defer s.wait.Done()
	defer current.cancel()
	err := s.driver.Run(current.ctx, current.id, launch, func(downloaded, total int64) {
		s.publishProgress(current, downloaded, total)
	}, func(runtime Runtime) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.current != current || current.ctx.Err() != nil {
			return
		}
		current.runtime = runtime
		if runtime.BindDownloads != nil {
			runtime.BindDownloads(current.launch.WorkspaceID, current.launch.ConversationID)
		}
		s.status.State = "running"
		s.status.Installed = true
		s.status.AgentSupported = runtime.UseBrowser != nil
		s.status.ResizeSupported = runtime.ResizeSupported
		s.status.UpdatedAt = time.Now().UTC()
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != current {
		return
	}
	s.current = nil
	s.status.State = "stopped"
	if current.ctx.Err() == nil {
		s.status.State = "failed"
		s.status.ErrorCode = "preview_exited"
		if err != nil {
			s.status.ErrorCode = "preview_start_or_runtime_failed"
		}
	}
	s.status.SessionID = ""
	s.clearAgentLocked()
	s.status.AgentSupported = false
	s.status.ResizeSupported = false
	s.status.AgentViewOnly = false
	s.status.Installed = s.driver.Installed()
	s.status.UpdatedAt = time.Now().UTC()
}

// Active 在真实画面连接或获准会话的运行轮次期间阻止闲置回收，查询不会续租。
func (s *Service) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current != nil && (s.current.connections > 0 || s.agentHeldLocked()) && s.current.ctx.Err() == nil
}

func (current *session) interrupt(cancel context.CancelFunc) func() bool {
	return context.AfterFunc(current.ctx, cancel)
}

func (s *Service) publishProgress(current *session, downloaded, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current != current || current.ctx.Err() != nil {
		return
	}
	s.status.DownloadedBytes = downloaded
	s.status.TotalBytes = total
	s.status.State = "starting"
	if total > 0 && downloaded < total {
		s.status.State = "downloading"
	}
	s.status.UpdatedAt = time.Now().UTC()
}
