package transport

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"net/url"
	"strings"
	"sync"
	"time"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// Adapter 是平台协议插件的远程代理。每次 Open 都建立独立会话；Stop 永久关闭，
// 不自动重连或重发。持久工作由现有 CP 租约恢复，避免对不确定发送作成功推断。
type Adapter struct {
	peer       *peer
	connection *grpc.ClientConn
	once       sync.Once
	stopped    chan struct{}
	stopErr    error
}

// Open 连接已配置的 http(s) gRPC origin 并验证首帧版本/会话身份。
// 仅支持平台 Lark/飞书，必需回调缺失或带角色配置时拒绝，不回退到其他 transport。
func Open(ctx context.Context, endpoint, token string, config imgateway.AdapterConfig, options ...grpc.DialOption) (*Adapter, error) {
	if !validConfig(config) || strings.TrimSpace(token) == "" {
		return nil, imgateway.ErrInvalid
	}
	target, transport, err := endpointCredentials(endpoint)
	if err != nil {
		return nil, err
	}
	options = append([]grpc.DialOption{grpc.WithTransportCredentials(transport)}, options...)
	connection, err := grpc.NewClient(target, options...)
	if err != nil {
		return nil, err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	// 只限制握手；建立后流的生命周期由会话与 Stop 管理。
	timer := time.AfterFunc(10*time.Second, cancel)
	streamCtx = metadata.AppendToOutgoingContext(streamCtx, "authorization", "Bearer "+strings.TrimSpace(token))
	stream, err := pb.NewIMTransportServiceClient(connection).Connect(streamCtx)
	if err == nil {
		err = handshake(stream, config)
	}
	timer.Stop()
	if err != nil {
		cancel()
		_ = connection.Close()
		return nil, unavailableOnDisconnect(err)
	}
	p := newPeer(streamCtx, cancel, clientSend(stream), clientReceive(stream), callbackHandler(config))
	adapter := &Adapter{peer: p, connection: connection, stopped: make(chan struct{})}
	p.start(streamCtx)
	return adapter, nil
}

func validConfig(config imgateway.AdapterConfig) bool {
	return platformConfig(config) && config.HandleInbound != nil && config.AuthorizeDelivery != nil &&
		config.RoleIngress.IsZero() && config.RoleSetup == nil && config.RoleActions == nil && noOtherCredentials(config)
}

func platformConfig(config imgateway.AdapterConfig) bool {
	return imgateway.IsLarkProvider(config.Provider) && strings.TrimSpace(config.TenantID) != "" &&
		strings.TrimSpace(config.AppID) != "" && strings.TrimSpace(config.AppSecret) != ""
}

func noOtherCredentials(config imgateway.AdapterConfig) bool {
	return config.BotToken == "" && config.SigningSecret == "" && config.BotID == "" && config.BotSecret == "" && config.RobotCode == ""
}

func endpointCredentials(endpoint string) (string, credentials.TransportCredentials, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" && parsed.Path != "/" {
		return "", nil, imgateway.ErrInvalid
	}
	switch parsed.Scheme {
	case "https":
		return "passthrough:///" + parsed.Host, credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: parsed.Hostname()}), nil
	case "http":
		return "passthrough:///" + parsed.Host, insecure.NewCredentials(), nil
	default:
		return "", nil, imgateway.ErrInvalid
	}
}

func handshake(stream pb.IMTransportService_ConnectClient, config imgateway.AdapterConfig) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	sessionID := hex.EncodeToString(nonce[:])
	open := &pb.Open{SchemaVersion: schemaVersion, SessionId: sessionID, Config: &pb.AdapterConfig{
		Provider: config.Provider, TenantId: config.TenantID, AppId: config.AppID, AppSecret: config.AppSecret, Domain: config.Domain}, Callbacks: callbacks(config)}
	if err := stream.Send(&pb.ConnectRequest{Body: &pb.ConnectRequest_Open{Open: open}}); err != nil {
		return err
	}
	frame, err := stream.Recv()
	if err != nil {
		return err
	}
	ready := frame.GetReady()
	if ready == nil || ready.SchemaVersion != schemaVersion || ready.SessionId != sessionID || !ready.Acknowledgement {
		return imgateway.ErrInvalid
	}
	return nil
}

// Start 阻塞到远端插件连接结束；调用取消会终止整个会话并清理远端连接。
func (a *Adapter) Start(ctx context.Context) error {
	err := a.peer.call(ctx, pb.Operation_OPERATION_START, empty{}, &empty{})
	if err != nil {
		a.peer.stop()
	}
	return err
}

// Stop 先请求插件关闭，再取消流并等待本地回调退出；重复关闭返回相同结果。
func (a *Adapter) Stop(ctx context.Context) error {
	a.once.Do(func() {
		defer close(a.stopped)
		a.stopErr = a.peer.call(ctx, pb.Operation_OPERATION_STOP, empty{}, &empty{})
		a.peer.stop()
		_ = a.connection.Close()
		<-a.peer.readerDone
		<-a.peer.writerDone
		a.peer.waitWorkers()
	})
	<-a.stopped
	return a.stopErr
}

// SendOutbox 的成功只表示远端插件完成发送及其同步存储回调。
func (a *Adapter) SendOutbox(ctx context.Context, outbox imgateway.Outbox) error {
	return a.peer.call(ctx, pb.Operation_OPERATION_SEND_OUTBOX, outbox, &empty{})
}

// SendBotReply 保留原 Reply 的租约、修订和原始投递检查点。
func (a *Adapter) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	return a.peer.call(ctx, pb.Operation_OPERATION_SEND_BOT_REPLY, reply, &empty{})
}

// Acknowledge 代理原消息反馈，不把发送成功当作业务受理确认。
func (a *Adapter) Acknowledge(ctx context.Context, reply imgateway.Reply) error {
	return a.peer.call(ctx, pb.Operation_OPERATION_ACKNOWLEDGE, reply, &empty{})
}

var _ imgateway.Adapter = (*Adapter)(nil)
var _ imgateway.AcknowledgementSender = (*Adapter)(nil)
