package autopilotim

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const (
	defaultPollInterval = 5 * time.Second
	defaultLeaseTTL     = 30 * time.Second
	feishuOpenOrigin    = "https://open.feishu.cn"
	larkOpenOrigin      = "https://open.larksuite.com"
)

// TurnTimeoutProvider 为托管 Agent IM 渠道提供实时生效的单轮等待超时。
type TurnTimeoutProvider interface {
	EffectiveTurnTimeout(context.Context) (time.Duration, error)
}

// ExternalIdentityResolver 按企业 IM 跨应用统一的 union_id 解析平台真实用户 Principal。
type ExternalIdentityResolver interface {
	ResolvePrincipalByUnionID(ctx context.Context, provider, externalTenantID, unionID string) (iam.Principal, error)
}

// SubjectIdentityResolver 是可选扩展接口，供 Slack/钉钉/企业微信按外部用户主体 ID 解析平台真实用户 Principal。
type SubjectIdentityResolver interface {
	ResolvePrincipalBySubject(ctx context.Context, provider, externalTenantID, subject string) (iam.Principal, error)
	ResolveOrganizationProviderTenant(ctx context.Context, provider string) (externalTenantID string, loginEnabled bool, err error)
}

// AuthLinkNotifier 通过平台全局 IM Bot 按 union_id 私聊推送授权/绑定链接。
type AuthLinkNotifier interface {
	SendAuthLinkByUnionID(ctx context.Context, provider, expectedTenantID, unionID, text, dedupKey string) error
	ConsoleBaseURL(ctx context.Context) string
}

// Config 配置 Managed Agent IM 运行时监督器。
type Config struct {
	Service              *autopilot.Service
	Registry             *imgateway.Registry
	IdentityResolver     ExternalIdentityResolver
	AuthNotifier         AuthLinkNotifier
	AttachmentDownloader AttachmentDownloader
	SessionFileReader    SessionFileReader
	Owner                string
	PollInterval         time.Duration
	LeaseTTL             time.Duration
	TurnTimeout          time.Duration
	TurnTimeoutProvider  TurnTimeoutProvider
	ReplyPollInterval    time.Duration
	CollaborationHooks   GroupCollaborationHooks
	Logger               *slog.Logger
	Now                  func() time.Time
}

type runningWorker struct {
	conn       autopilot.IMConnection
	leaseToken string
	usesLease  bool
	adapter    imgateway.Adapter
	cancel     context.CancelFunc
	done       chan struct{}
}

// Supervisor 按租约监督所有已发布 Managed Agent 的企业 IM 机器人连接并路由 Webhook 回调。
type Supervisor struct {
	service      *autopilot.Service
	registry     *imgateway.Registry
	owner        string
	pollInterval time.Duration
	leaseTTL     time.Duration
	logger       *slog.Logger
	now          func() time.Time
	bridge       *Bridge
	wake         chan struct{}

	mu      sync.Mutex
	workers map[string]*runningWorker
}

// NewSupervisor 构造 Managed Agent IM 监督器；具体渠道插件注册表须由装配根注入。
func NewSupervisor(cfg Config) (*Supervisor, error) {
	if cfg.Service == nil || cfg.Service.Store == nil || cfg.Registry == nil {
		return nil, autopilot.ErrUnavailable
	}
	registry := cfg.Registry
	owner := strings.TrimSpace(cfg.Owner)
	if owner == "" {
		owner = newRuntimeToken("owner")
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = defaultPollInterval
	}
	leaseTTL := cfg.LeaseTTL
	if leaseTTL <= 0 {
		leaseTTL = defaultLeaseTTL
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	b := newBridge(cfg.Service, cfg.IdentityResolver, cfg.AuthNotifier, cfg.TurnTimeout, cfg.TurnTimeoutProvider, cfg.ReplyPollInterval, logger, nowFn)
	b.attachmentDownloader = cfg.AttachmentDownloader
	b.sessionFileReader = cfg.SessionFileReader
	b.setHooks(cfg.CollaborationHooks)
	return &Supervisor{
		service:      cfg.Service,
		registry:     registry,
		owner:        owner,
		pollInterval: poll,
		leaseTTL:     leaseTTL,
		logger:       logger,
		now:          nowFn,
		bridge:       b,
		wake:         make(chan struct{}, 1),
		workers:      make(map[string]*runningWorker),
	}, nil
}

// Notify 立即唤醒后台对账循环，使新绑定、启停、解绑与发布即时生效。
func (s *Supervisor) Notify() {
	if s == nil || s.wake == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run 周期对账已发布的托管 Agent IM 连接，直到 ctx 取消后优雅关闭所有适配器与租约。
func (s *Supervisor) Run(ctx context.Context) error {
	defer s.shutdownAll(ctx)
	s.reconcileBestEffort(ctx)
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
			s.reconcileBestEffort(ctx)
		case <-ticker.C:
			s.reconcileBestEffort(ctx)
		}
	}
}

func (s *Supervisor) reconcileBestEffort(ctx context.Context) {
	if err := s.ReconcileOnce(ctx); err != nil {
		s.logger.Debug("autopilot IM reconcile pass skipped", "error", err)
	}
}

// ReconcileOnce 执行一轮连接对账：停止失效/轮换连接，并为活跃且已发布的连接抢占租约与启动适配器。
func (s *Supervisor) ReconcileOnce(ctx context.Context) error {
	desired, err := s.loadDesiredConnections(ctx)
	if err != nil {
		s.logger.Warn("autopilot IM reconcile load failed", "error", err)
		return err
	}
	s.stopStaleWorkers(ctx, desired)
	for _, conn := range desired {
		s.ensureWorker(ctx, conn)
	}
	return nil
}

// ServeWebhook 处理官方事件回调（例如 POST /api/v1/autopilot/im/connections/{connectionId}/events）。
func (s *Supervisor) ServeWebhook(w http.ResponseWriter, r *http.Request) {
	connID := strings.TrimSpace(r.PathValue("connectionId"))
	if connID == "" {
		http.NotFound(w, r)
		return
	}
	if handler := s.runningWebhookHandler(connID); handler != nil {
		handler.ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

func (s *Supervisor) runningWebhookHandler(connID string) http.Handler {
	s.mu.Lock()
	w := s.workers[connID]
	s.mu.Unlock()
	if w == nil {
		return nil
	}
	h, _ := w.adapter.(http.Handler)
	return h
}

func (s *Supervisor) loadDesiredConnections(ctx context.Context) (map[string]autopilot.IMConnection, error) {
	conns, err := s.service.Store.ListActiveIMConnections(ctx)
	if err != nil {
		return nil, err
	}
	desired := make(map[string]autopilot.IMConnection, len(conns))
	for _, conn := range conns {
		agent, gErr := s.service.Store.GetAgent(ctx, conn.WorkspaceID, conn.AgentID)
		if gErr != nil || agent.PublishedVersion == nil {
			continue
		}
		desired[conn.ID] = conn
	}
	return desired, nil
}

func (s *Supervisor) stopStaleWorkers(ctx context.Context, desired map[string]autopilot.IMConnection) {
	var toStop []*runningWorker
	s.mu.Lock()
	for id, w := range s.workers {
		next, ok := desired[id]
		if !ok || next.Revision != w.conn.Revision {
			delete(s.workers, id)
			toStop = append(toStop, w)
		}
	}
	s.mu.Unlock()
	for _, w := range toStop {
		s.stopWorker(ctx, w)
	}
}

func (s *Supervisor) ensureWorker(ctx context.Context, conn autopilot.IMConnection) {
	s.mu.Lock()
	existing := s.workers[conn.ID]
	s.mu.Unlock()
	if existing != nil {
		s.renewExistingWorker(ctx, existing)
		return
	}
	usesLease := s.connectionRequiresLease(ctx, conn)
	token := ""
	if usesLease {
		token = newRuntimeToken("lease")
		acquired, err := s.service.Store.AcquireIMLease(ctx, conn.ID, s.owner, token, s.leaseTTL, s.now())
		if err != nil || !acquired {
			return
		}
	}
	err := s.startWorker(ctx, conn, token, usesLease)
	if err == nil {
		return
	}
	cleanupCtx, cancel := cleanupContext(ctx)
	defer cancel()
	if usesLease {
		if relErr := s.service.Store.ReleaseIMLease(cleanupCtx, conn.ID, s.owner, token); relErr != nil {
			s.logger.Warn("autopilot IM release lease failed", "connection_id", conn.ID, "error", relErr)
		}
	}
	if repErr := s.service.ReportIMConnectionHealth(cleanupCtx, conn.ID, autopilot.IMHealthDegraded, "adapter_start_failed"); repErr != nil {
		s.logger.Warn("autopilot IM report health failed", "connection_id", conn.ID, "error", repErr)
	}
	s.logger.Warn("autopilot IM start adapter failed", "connection_id", conn.ID, "provider", conn.Provider, "error", err)
}

func (s *Supervisor) renewExistingWorker(ctx context.Context, w *runningWorker) {
	if !w.usesLease {
		return
	}
	acquired, err := s.service.Store.AcquireIMLease(ctx, w.conn.ID, s.owner, w.leaseToken, s.leaseTTL, s.now())
	if err == nil && acquired {
		return
	}
	s.mu.Lock()
	if s.workers[w.conn.ID] == w {
		delete(s.workers, w.conn.ID)
	}
	s.mu.Unlock()
	s.stopWorker(ctx, w)
}

func (s *Supervisor) startWorker(parent context.Context, conn autopilot.IMConnection, token string, usesLease bool) error {
	creds, err := s.service.DecryptIMCredentials(parent, conn)
	if err != nil {
		return err
	}
	var adapterSlot atomic.Pointer[imgateway.Adapter]
	cfg := s.newWorkerAdapterConfig(context.WithoutCancel(parent), conn, creds, &adapterSlot)
	adapter, err := s.registry.Open(cfg)
	if err != nil {
		return err
	}
	adapterSlot.Store(&adapter)
	workerCtx, cancel := context.WithCancel(parent)
	w := &runningWorker{
		conn:       conn,
		leaseToken: token,
		usesLease:  usesLease,
		adapter:    adapter,
		cancel:     cancel,
		done:       make(chan struct{}),
	}
	s.mu.Lock()
	s.workers[conn.ID] = w
	s.mu.Unlock()
	go safego.Run("autopilotim.workerLoop", func() { s.runWorkerLoop(workerCtx, w) })
	return nil
}

func (s *Supervisor) newWorkerAdapterConfig(stateBase context.Context, conn autopilot.IMConnection, creds map[string]string, adapterSlot *atomic.Pointer[imgateway.Adapter]) imgateway.AdapterConfig {
	resolveSender := func() imgateway.ReplySender {
		if ptr := adapterSlot.Load(); ptr != nil {
			return *ptr
		}
		return nil
	}
	roleActions := roleCardActionFunc(func(ctx context.Context, ev imgateway.RoleCardActionEvent) error {
		return s.bridge.HandleRoleCardAction(ctx, conn, resolveSender(), ev)
	})
	return buildAdapterConfig(
		conn,
		creds,
		s.bridge.deliveryStore(),
		roleActions,
		func(ctx context.Context, ev imgateway.InboundEvent) error {
			return s.bridge.HandleInbound(ctx, conn, resolveSender(), ev)
		},
		func(state string, stateErr error) { s.onAdapterState(stateBase, conn.ID, state, stateErr) },
		func(ctx context.Context, ev imgateway.InboundEvent) (imgateway.InboundEvent, bool, error) {
			s.observeGroupInboundEvent(ctx, conn, ev)
			return ev, false, nil
		},
		func(ctx context.Context, ev imgateway.GroupLifecycleEvent) error {
			if fn := s.bridge.currentHooks().OnGroupLifecycle; fn != nil {
				return fn(ctx, conn, ev)
			}
			return nil
		},
		func(ctx context.Context, ev imgateway.MessageLifecycleEvent) error {
			if fn := s.bridge.currentHooks().OnMessageLifecycle; fn != nil {
				return fn(ctx, conn, ev)
			}
			return nil
		},
	)
}

func (s *Supervisor) observeGroupInboundEvent(ctx context.Context, conn autopilot.IMConnection, ev imgateway.InboundEvent) {
	if ev.ChatType != imgateway.ChatTypeGroup {
		return
	}
	obs := s.bridge.currentHooks().ObserveGroupInbound
	if obs == nil {
		return
	}
	if err := obs(ctx, conn, ev); err != nil {
		s.logger.Warn("autopilot IM group observe failed", "connection_id", conn.ID, "error", err)
	}
}

func (s *Supervisor) runWorkerLoop(ctx context.Context, w *runningWorker) {
	defer close(w.done)
	err := w.adapter.Start(ctx)
	s.mu.Lock()
	if s.workers[w.conn.ID] == w {
		delete(s.workers, w.conn.ID)
	}
	s.mu.Unlock()
	cleanupCtx, cancel := cleanupContext(ctx)
	defer cancel()
	if w.usesLease {
		if relErr := s.service.Store.ReleaseIMLease(cleanupCtx, w.conn.ID, s.owner, w.leaseToken); relErr != nil {
			s.logger.Warn("autopilot IM release lease failed", "connection_id", w.conn.ID, "error", relErr)
		}
	}
	if err != nil && ctx.Err() == nil {
		if repErr := s.service.ReportIMConnectionHealth(cleanupCtx, w.conn.ID, autopilot.IMHealthDegraded, "connection_error"); repErr != nil {
			s.logger.Warn("autopilot IM report health failed", "connection_id", w.conn.ID, "error", repErr)
		}
		s.logger.Warn("autopilot IM adapter exited with error", "connection_id", w.conn.ID, "provider", w.conn.Provider, "error", err)
	}
}

func (s *Supervisor) stopWorker(ctx context.Context, w *runningWorker) {
	w.cancel()
	stopCtx, cancel := cleanupContext(ctx)
	defer cancel()
	if stopErr := w.adapter.Stop(stopCtx); stopErr != nil {
		s.logger.Warn("autopilot IM adapter stop failed", "connection_id", w.conn.ID, "error", stopErr)
	}
	<-w.done
}

func (s *Supervisor) shutdownAll(ctx context.Context) {
	s.mu.Lock()
	all := make([]*runningWorker, 0, len(s.workers))
	for id, w := range s.workers {
		all = append(all, w)
		delete(s.workers, id)
	}
	s.mu.Unlock()
	for _, w := range all {
		s.stopWorker(ctx, w)
	}
	s.bridge.Close()
}

func (s *Supervisor) onAdapterState(ctx context.Context, connectionID, state string, stateErr error) {
	health, reason := mapAdapterHealth(state, stateErr)
	reportCtx, cancel := cleanupContext(ctx)
	defer cancel()
	if repErr := s.service.ReportIMConnectionHealth(reportCtx, connectionID, health, reason); repErr != nil {
		s.logger.Warn("autopilot IM report health failed", "connection_id", connectionID, "error", repErr)
	}
}

func cleanupContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
}

func mapAdapterHealth(state string, stateErr error) (string, string) {
	switch state {
	case imgateway.StateConnected:
		return autopilot.IMHealthReady, ""
	case imgateway.StateReconnecting:
		return autopilot.IMHealthPending, "reconnecting"
	default:
		if stateErr != nil {
			return autopilot.IMHealthDegraded, "connection_failed"
		}
		return autopilot.IMHealthDegraded, state
	}
}

func (s *Supervisor) connectionRequiresLease(ctx context.Context, conn autopilot.IMConnection) bool {
	if !strings.EqualFold(strings.TrimSpace(conn.Provider), "slack") {
		return true
	}
	// Slack Socket Mode（配置了 appToken）需单活租约防止多副本重复建连；纯 HTTP Webhook 须每副本注册 handler。
	creds, err := s.service.DecryptIMCredentials(ctx, conn)
	if err != nil {
		return false
	}
	return strings.TrimSpace(creds["appToken"]) != ""
}

type roleCardActionFunc func(context.Context, imgateway.RoleCardActionEvent) error

func (fn roleCardActionFunc) HandleRoleCardAction(ctx context.Context, ev imgateway.RoleCardActionEvent) error {
	return fn(ctx, ev)
}
