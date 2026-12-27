// Package wecom 实现企业微信智能机器人长连接，身份授权由宿主负责。
package wecom

import (
	"context"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/gorilla/websocket"
)

const endpoint = "wss://openws.work.weixin.qq.com"

// Adapter 管理单次连接生命周期；断线后由宿主创建新实例，避免抢占同 Bot 的新连接。
type Adapter struct {
	cfg                    imgateway.AdapterConfig
	url                    string
	dialer                 *websocket.Dialer
	heartbeat              time.Duration
	ackTimeout             time.Duration
	mu                     sync.Mutex
	writeMu                sync.Mutex
	deliveryMu             sync.Mutex
	started, closed, ready bool
	cancel                 context.CancelFunc
	conn                   *websocket.Conn
	done                   chan struct{}
	disconnected           chan struct{}
	pending                map[string]chan response
	actionCards            map[string]wecomActionCard
	actionOrder            []string
	sends                  sync.WaitGroup
}

// Provider 返回支持流式回复、模板卡片交互与加密附件收发的企微智能机器人插件工厂。
func Provider() imgateway.Provider {
	return imgateway.Provider{
		ID: "wecom",
		Capabilities: imgateway.Capabilities{
			Streaming:      true,
			Actions:        true,
			Files:          true,
			MessageUpdates: true,
			GroupMessages:  imgateway.CoverageMentionsOnly,
		},
		Open: func(c imgateway.AdapterConfig) (imgateway.Adapter, error) { return New(c) },
	}
}

// New 校验角色身份或组织平台 Bot 凭据，不建立连接；不完整配置返回 ErrInvalid。
func New(c imgateway.AdapterConfig) (*Adapter, error) {
	active, err := c.RoleIngress.Mode()
	if err != nil || !validConfig(c, active) {
		return nil, imgateway.ErrInvalid
	}
	return &Adapter{
		cfg:          c,
		url:          endpoint,
		dialer:       websocket.DefaultDialer,
		heartbeat:    30 * time.Second,
		ackTimeout:   10 * time.Second,
		done:         make(chan struct{}),
		disconnected: make(chan struct{}),
		pending:      make(map[string]chan response),
		actionCards:  make(map[string]wecomActionCard),
	}, nil
}

func validConfig(c imgateway.AdapterConfig, roleMode bool) bool {
	if !validWeComBaseConfig(c) {
		return false
	}
	if roleMode {
		return c.TenantID == c.RoleIngress.ExternalScope && c.BotID == c.RoleIngress.ExternalBotID && c.Actions == nil
	}
	return c.TenantID != "" && c.AuthorizeDelivery != nil && c.RoleSetup == nil && c.RoleActions == nil
}

func validWeComBaseConfig(c imgateway.AdapterConfig) bool {
	return c.Provider == "wecom" && c.BotID != "" && c.BotSecret != "" && c.HandleInbound != nil && c.BotReplies != nil
}

// Start 订阅成功才开放发送；连接中断返回错误，由宿主监督重启。
func (a *Adapter) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return imgateway.ErrForbidden
	}
	if a.started {
		a.mu.Unlock()
		return imgateway.ErrConflict
	}
	run, cancel := context.WithCancel(ctx)
	a.started, a.cancel = true, cancel
	a.mu.Unlock()
	defer a.finish(cancel)
	conn, err := a.connect(run)
	if err != nil {
		return err
	}
	conn.SetReadLimit(1024 * 1024)
	var workers sync.WaitGroup
	safego.Go(&workers, "wecom-close-on-done", func() { <-run.Done(); _ = conn.Close() })
	readDone := make(chan error, 1)
	events := make(chan frame, 32)
	safego.Go(&workers, "wecom-read-loop", func() {
		err := a.readLoop(run, conn, events)
		close(a.disconnected)
		readDone <- err
	})
	authenticated := make(chan struct{})
	safego.Go(&workers, "wecom-consume", func() {
		select {
		case <-authenticated:
			a.consume(run, events)
		case <-run.Done():
		}
	})
	defer func() { cancel(); _ = conn.Close(); workers.Wait() }()
	if err := a.request(run, "aibot_subscribe", map[string]any{"bot_id": a.cfg.BotID, "secret": a.cfg.BotSecret}); err != nil {
		return err
	}
	if err := a.markReady(run); err != nil {
		return err
	}
	close(authenticated)
	if a.cfg.OnState != nil {
		a.cfg.OnState(imgateway.StateConnected, nil)
	}
	return a.runHeartbeat(run, readDone)
}

func (a *Adapter) connect(ctx context.Context) (*websocket.Conn, error) {
	conn, resp, err := a.dialer.DialContext(ctx, a.url, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return nil, imgateway.ErrUnavailable
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		_ = conn.Close()
		return nil, imgateway.ErrForbidden
	}
	a.conn = conn
	return conn, nil
}

func (a *Adapter) markReady(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || ctx.Err() != nil {
		return imgateway.ErrForbidden
	}
	a.ready = true
	return nil
}

func (a *Adapter) runHeartbeat(ctx context.Context, readDone <-chan error) error {
	ticker := time.NewTicker(a.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-readDone:
			return err
		case <-ticker.C:
			if err := a.request(ctx, "ping", nil); err != nil {
				return err
			}
		}
	}
}

func (a *Adapter) finish(cancel context.CancelFunc) {
	cancel()
	a.mu.Lock()
	a.closed, a.ready = true, false
	close(a.done)
	a.mu.Unlock()
}

// Stop 关闭连接并等待 Start 与所有发送调用退出；超时通过 ctx 返回。
func (a *Adapter) Stop(ctx context.Context) error {
	a.mu.Lock()
	a.closed, a.ready = true, false
	cancel, started := a.cancel, a.started
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if started {
		select {
		case <-a.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	finished := make(chan struct{})
	go safego.Run("wecom-stop-wait", func() { a.sends.Wait(); close(finished) })
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SendOutbox 禁止角色连接使用旧的组织平台投递路径；平台连接按已授权载荷投递。
func (a *Adapter) SendOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	if !a.cfg.RoleIngress.IsZero() {
		return imgateway.ErrForbidden
	}
	return a.sendPlatformOutbox(ctx, outbox)
}
