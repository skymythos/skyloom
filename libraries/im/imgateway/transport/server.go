package transport

import (
	"context"
	"crypto/subtle"
	"sync"
	"time"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Server 仅接受受认证的平台 Lark/飞书会话。open 必须创建真实协议插件；
// 调用方负责在 Gateway 注册服务，token 为空时拒绝构造而非匿名运行。
type Server struct {
	pb.UnimplementedIMTransportServiceServer
	token    string
	open     func(imgateway.AdapterConfig) (imgateway.Adapter, error)
	sessions chan struct{}
}

// NewServer 创建最多 64 个并行连接的协议服务，不创建业务存储或队列。
func NewServer(token string, open func(imgateway.AdapterConfig) (imgateway.Adapter, error)) (*Server, error) {
	if token == "" || open == nil {
		return nil, imgateway.ErrInvalid
	}
	return &Server{token: token, open: open, sessions: make(chan struct{}, maxInflight)}, nil
}

func (s *Server) Connect(stream pb.IMTransportService_ConnectServer) error {
	md, _ := metadata.FromIncomingContext(stream.Context())
	auth := md.Get("authorization")
	if len(auth) != 1 || subtle.ConstantTimeCompare([]byte(auth[0]), []byte("Bearer "+s.token)) != 1 {
		return status.Error(codes.Unauthenticated, "IM transport authentication required")
	}
	select {
	case s.sessions <- struct{}{}:
		defer func() { <-s.sessions }()
	default:
		return status.Error(codes.ResourceExhausted, "IM transport session limit")
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	config, enabled, err := validateOpen(first.GetOpen())
	if err != nil {
		return status.Error(codes.InvalidArgument, "invalid IM transport handshake")
	}
	p := newPeer(stream.Context(), nil, serverSend(stream), serverReceive(stream), nil)
	configureCallbacks(&config, p, enabled)
	adapter, err := s.open(config)
	if err != nil {
		return status.Error(codes.FailedPrecondition, "IM transport plugin unavailable")
	}
	commands := &adapterCommands{adapter: adapter, config: config}
	p.handle = commands.handle
	defer func() { p.stop(); commands.shutdown(stream.Context()); p.waitWorkers() }()
	_, ack := adapter.(imgateway.AcknowledgementSender)
	if err = stream.Send(&pb.ConnectResponse{Body: &pb.ConnectResponse_Ready{Ready: &pb.Ready{SessionId: first.GetOpen().SessionId, SchemaVersion: schemaVersion, Acknowledgement: ack}}}); err != nil {
		return err
	}
	p.start(stream.Context())
	<-p.ctx.Done()
	return nil
}

func validateOpen(open *pb.Open) (imgateway.AdapterConfig, map[pb.Operation]bool, error) {
	if open == nil || open.SchemaVersion != schemaVersion || len(open.SessionId) != 32 || open.Config == nil {
		return imgateway.AdapterConfig{}, nil, imgateway.ErrInvalid
	}
	cfg := open.Config
	config := imgateway.AdapterConfig{Provider: cfg.Provider, TenantID: cfg.TenantId, AppID: cfg.AppId, AppSecret: cfg.AppSecret, Domain: cfg.Domain}
	if !platformConfig(config) || len(cfg.AppSecret) > 16000 || len(cfg.Domain) > 2000 {
		return config, nil, imgateway.ErrInvalid
	}
	enabled, err := validateCallbacks(open.Callbacks)
	return config, enabled, err
}

func validateCallbacks(operations []pb.Operation) (map[pb.Operation]bool, error) {
	enabled := make(map[pb.Operation]bool)
	for _, op := range operations {
		if op < pb.Operation_OPERATION_HANDLE_INBOUND || op > pb.Operation_OPERATION_GROUP_LIFECYCLE || enabled[op] {
			return nil, imgateway.ErrInvalid
		}
		enabled[op] = true
	}
	if !enabled[pb.Operation_OPERATION_HANDLE_INBOUND] || !enabled[pb.Operation_OPERATION_AUTHORIZE_DELIVERY] || enabled[pb.Operation_OPERATION_CARD_MESSAGE_ID] != enabled[pb.Operation_OPERATION_RECORD_CARD_MESSAGE_ID] {
		return nil, imgateway.ErrInvalid
	}
	return enabled, nil
}

type adapterCommands struct {
	adapter          imgateway.Adapter
	config           imgateway.AdapterConfig
	mu               sync.Mutex
	started, stopped bool
	runCancel        context.CancelFunc
	stopOnce         sync.Once
	stopErr          error
}

func (c *adapterCommands) handle(ctx context.Context, op pb.Operation, data []byte) (any, error) {
	switch op {
	case pb.Operation_OPERATION_START:
		return effect(ctx, data, func(ctx context.Context, _ empty) error { return c.start(ctx) })
	case pb.Operation_OPERATION_STOP:
		return effect(ctx, data, func(ctx context.Context, _ empty) error { return c.stop(ctx) })
	case pb.Operation_OPERATION_SEND_OUTBOX:
		return effect(ctx, data, c.sendOutbox)
	case pb.Operation_OPERATION_SEND_BOT_REPLY:
		return effect(ctx, data, func(ctx context.Context, reply imgateway.Reply) error { return c.reply(ctx, reply, false) })
	case pb.Operation_OPERATION_ACKNOWLEDGE:
		return effect(ctx, data, func(ctx context.Context, reply imgateway.Reply) error { return c.reply(ctx, reply, true) })
	default:
		return nil, imgateway.ErrForbidden
	}
}

func (c *adapterCommands) start(ctx context.Context) error {
	c.mu.Lock()
	if c.started || c.stopped {
		c.mu.Unlock()
		return imgateway.ErrConflict
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.started, c.runCancel = true, cancel
	c.mu.Unlock()
	defer cancel()
	return c.adapter.Start(runCtx)
}

func (c *adapterCommands) stop(ctx context.Context) error {
	c.mu.Lock()
	c.stopped = true
	cancel := c.runCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.stopOnce.Do(func() { c.stopErr = c.adapter.Stop(ctx) })
	return c.stopErr
}

func (c *adapterCommands) shutdown(base context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(base), 5*time.Second)
	defer cancel()
	_ = c.stop(ctx) // 断流已使调用失败；清理错误不能变成成功回执。
}

func (c *adapterCommands) available(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	stopped := c.stopped
	c.mu.Unlock()
	if stopped {
		return imgateway.ErrUnavailable
	}
	return nil
}

func (c *adapterCommands) sendOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	if err := c.available(ctx); err != nil {
		return err
	}
	var payload imgateway.OutboxPayload
	if err := decode(outbox.Payload, &payload); err != nil {
		return err
	}
	if !scoped(c.config, payload.Provider, payload.TenantID) {
		return imgateway.ErrForbidden
	}
	return c.adapter.SendOutbox(ctx, outbox)
}

func (c *adapterCommands) reply(ctx context.Context, reply imgateway.Reply, acknowledge bool) error {
	if err := c.available(ctx); err != nil {
		return err
	}
	if !scoped(c.config, reply.Provider, reply.TenantID) || !reply.RoleIngress().IsZero() {
		return imgateway.ErrForbidden
	}
	if acknowledge {
		sender, ok := c.adapter.(imgateway.AcknowledgementSender)
		if !ok {
			return imgateway.ErrUnavailable
		}
		return sender.Acknowledge(ctx, reply)
	}
	return c.adapter.SendBotReply(ctx, reply)
}

func (p *peer) waitWorkers() {
	p.mu.Lock()
	p.cancel()
	p.mu.Unlock()
	p.workers.Wait()
}
