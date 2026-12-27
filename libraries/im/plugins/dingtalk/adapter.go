// Package dingtalk 负责钉钉 Stream 消息的协议转换和机器人消息投递。
package dingtalk

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/gorilla/websocket"
)

const maxBody = 256 * 1024

type Adapter struct {
	cfg                    imgateway.AdapterConfig
	client                 *http.Client
	apiBase                string
	oapiBase               string
	dial                   func(context.Context, string) (*websocket.Conn, error)
	mu                     sync.Mutex
	sendMu                 sync.Mutex
	started, closed, ready bool
	cancel                 context.CancelFunc
	conn                   *websocket.Conn
}

// Provider 提供角色机器人连接，支持 AI 流式卡片、Stream 交互回调与图片/文件附件。
func Provider() imgateway.Provider {
	return imgateway.Provider{
		ID: "dingtalk",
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

// New 校验角色身份或组织平台 Bot 凭据；不完整的配置不会打开网络连接。
func New(c imgateway.AdapterConfig) (*Adapter, error) {
	active, err := c.RoleIngress.Mode()
	if err != nil || c.Provider != "dingtalk" {
		return nil, imgateway.ErrInvalid
	}
	if !active && c.RobotCode == "" {
		c.RobotCode = c.AppID
	}
	if !validConfig(c, active) {
		return nil, imgateway.ErrInvalid
	}
	a := &Adapter{
		cfg:      c,
		apiBase:  defaultAPIBase,
		oapiBase: defaultOAPIBase,
		client:   safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true),
	}
	a.dial = func(ctx context.Context, endpoint string) (*websocket.Conn, error) {
		conn, resp, err := websocket.DefaultDialer.DialContext(ctx, endpoint, nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return conn, err
	}
	return a, nil
}

func validConfig(c imgateway.AdapterConfig, roleMode bool) bool {
	if c.AppID == "" || c.AppSecret == "" || c.RobotCode == "" || c.HandleInbound == nil || c.BotReplies == nil {
		return false
	}
	if roleMode {
		return validRoleIngressConfig(c)
	}
	return c.TenantID != "" && c.AuthorizeDelivery != nil && c.RoleSetup == nil && c.RoleActions == nil
}

func validRoleIngressConfig(c imgateway.AdapterConfig) bool {
	return c.TenantID == c.RoleIngress.ExternalScope && c.RoleIngress.ExternalScope == c.AppID && c.RoleIngress.ExternalBotID == c.RobotCode && c.Actions == nil
}

func (a *Adapter) gate() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready && !a.closed
}

// VerifyReady 通过换取企业内部应用 accessToken 核验凭据有效，供单次主动发送使用。
func (a *Adapter) VerifyReady(ctx context.Context) error {
	var access struct {
		Token string `json:"accessToken"`
	}
	if err := a.post(ctx, "/v1.0/oauth2/accessToken", "", map[string]string{"appKey": a.cfg.AppID, "appSecret": a.cfg.AppSecret}, &access); err != nil {
		return err
	}
	if access.Token == "" {
		return imgateway.ErrIdentityUnverified
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || ctx.Err() != nil {
		return imgateway.ErrForbidden
	}
	a.ready = true
	return nil
}

// Start 持有长连接直到取消、Stop 或供应商断开；失败交给宿主监督器处理。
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
	defer cancel()
	defer func() { a.mu.Lock(); a.closed, a.ready = true, false; a.conn = nil; a.mu.Unlock() }()
	endpoint, err := a.open(run)
	if err != nil {
		return err
	}
	conn, err := a.dial(run, endpoint)
	if err != nil {
		return imgateway.ErrUnavailable
	}
	defer func() { _ = conn.Close() }()
	conn.SetReadLimit(maxBody)
	a.mu.Lock()
	if a.closed || run.Err() != nil {
		a.mu.Unlock()
		return imgateway.ErrForbidden
	}
	a.conn = conn
	a.ready = true
	a.mu.Unlock()
	if a.cfg.OnState != nil {
		a.cfg.OnState(imgateway.StateConnected, nil)
	}
	stopClose := context.AfterFunc(run, func() { _ = conn.Close() })
	defer stopClose()
	err = a.receive(run, conn)
	if run.Err() != nil {
		return nil
	}
	return err
}

// Stop 取消建连或关闭当前连接，Start 返回后实例不能再次启动。
func (a *Adapter) Stop(context.Context) error {
	a.mu.Lock()
	a.closed, a.ready = true, false
	cancel, conn := a.cancel, a.conn
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	return nil
}

func (a *Adapter) SendOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	if !a.cfg.RoleIngress.IsZero() {
		return imgateway.ErrForbidden
	}
	return a.sendPlatformOutbox(ctx, outbox)
}
