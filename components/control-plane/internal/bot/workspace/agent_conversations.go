package conversationworkspace

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/grpcpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var serviceGRPCPools sync.Map // *Service -> *grpcpool.Pool

func (s *Service) grpcPool() *grpcpool.Pool {
	if s == nil {
		return nil
	}
	if p, ok := serviceGRPCPools.Load(s); ok {
		return p.(*grpcpool.Pool)
	}
	pool := grpcpool.New(grpcpool.Config{})
	actual, loaded := serviceGRPCPools.LoadOrStore(s, pool)
	if loaded {
		_ = pool.Close()
	}
	return actual.(*grpcpool.Pool)
}

// EvictGRPC removes pooled gRPC connections for host (e.g. after sandbox restart/release).
func (s *Service) EvictGRPC(host string) {
	if s == nil {
		return
	}
	if p, ok := serviceGRPCPools.Load(s); ok {
		p.(*grpcpool.Pool).Evict(host)
	}
}

// Close releases pooled gRPC connections owned by this Service.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	if p, ok := serviceGRPCPools.LoadAndDelete(s); ok {
		return p.(*grpcpool.Pool).Close()
	}
	return nil
}

type AgentConversationClient struct {
	service           *Service
	ResolvePrincipal  func(context.Context, string) (iam.Principal, error)
	Authorize         func(context.Context, iam.Principal, string, string, string) error
	Capabilities      func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.MCPServer, string, func(), error)
	LocalSessionTools func(context.Context, iam.Principal, native.RunRequest, api.Accept, int) (native.SessionTools, func(), error)
	LarkCLI           func(context.Context, iam.Principal, native.RunRequest, api.Accept) ([]native.LarkCLIConnection, func(), error)
	lifetimeLimit     time.Duration // 测试可缩短显式期限或无期限任务的状态确认宽限。
}

func (s *Service) AgentConversations(resolve func(context.Context, string) (iam.Principal, error)) *AgentConversationClient {
	return &AgentConversationClient{service: s, ResolvePrincipal: resolve}
}
func (c *AgentConversationClient) CallAgentConversation(ctx context.Context, user string, q api.Request) (api.Response, error) {
	var empty api.Response
	if c == nil || c.service == nil || c.ResolvePrincipal == nil {
		return empty, ErrUnavailable
	}
	principal, err := resolveScopedPrincipal(ctx, user, c.ResolvePrincipal)
	if err != nil || principal.SubjectID != user || (q.Operation != "learning.pending" && q.Operation != api.OperationObservabilityPending && q.Operation != "collaboration.pending" && q.Operation != "locate" && q.Operation != "members.get" && q.Operation != "proposal.get" && !principal.CanAccessWorkspace(q.WorkspaceID)) {
		return empty, ErrForbidden
	}
	if c.service.guard != nil {
		if err := c.service.guard.ValidateConversation(ctx, principal, q); err != nil {
			return empty, err
		}
	}
	retained := false
	var generation uint64
	closeTransport := func() {}
	var call func(context.Context, api.Request) (api.Response, error)
	access, e := c.service.scopedRuntime(ctx, principal, q)
	if e != nil {
		return empty, ErrUnavailable
	}
	closeTransport = access.release
	defer func() {
		if !retained {
			closeTransport()
		}
	}()
	generation = access.Generation
	target, e := url.Parse(access.BaseURL)
	if e != nil || target.Host == "" || target.User != nil || target.RawQuery != "" || target.Fragment != "" || (target.Path != "" && target.Path != "/") {
		return empty, ErrUnavailable
	}
	var security credentials.TransportCredentials
	switch target.Scheme {
	case "http":
		security = insecure.NewCredentials()
	case "https":
		security = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	default:
		return empty, ErrUnavailable
	}
	pool := c.service.grpcPool()
	conn, releaseConn, e := pool.Acquire(target.Scheme, target.Host, target.Host, grpc.WithTransportCredentials(security))
	if e != nil {
		return empty, ErrUnavailable
	}
	closeTransport = func() { releaseConn(); access.release() }
	call = func(ctx context.Context, request api.Request) (api.Response, error) {
		md, _ := metadata.FromOutgoingContext(ctx)
		md = md.Copy()
		md.Set("x-fusion-user-id", user)
		md.Set("x-fusion-runtime-generation", strconv.FormatUint(generation, 10))
		md.Delete("x-fusion-group-id")
		if access.GroupID != "" {
			md.Set("x-fusion-group-id", access.GroupID)
		}
		md.Delete("authorization")
		if access.BearerToken != "" {
			md.Set("authorization", "Bearer "+access.BearerToken)
		}
		reply, callErr := api.Call(metadata.NewOutgoingContext(ctx, md), conn, request)
		if callErr != nil {
			invalidateRequestScopeRuntime(ctx, c.service, principal.SubjectID)
			if shouldEvictGRPCConn(conn, callErr) {
				pool.Evict(target.Host)
			}
		}
		return reply, callErr
	}
	if q.Operation == "permission" && q.Permission != nil {
		q.Permission.RuntimeGeneration = generation
	}
	if q.Operation != "accept" && q.Operation != "start" && q.Operation != api.OperationMainInputAccept {
		timeout := 15 * time.Second
		if q.Operation == api.OperationStateWatch || q.Operation == api.OperationEventsWatch {
			timeout = 30 * time.Second
		}
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		reply, e := call(callCtx, q)
		if e != nil {
			return empty, ErrUnavailable
		}
		if q.Operation == api.OperationStateSnapshot || q.Operation == api.OperationStateWatch || q.Operation == api.OperationEventsWatch {
			if e := c.validateStateResponse(callCtx, user, q, generation, reply); e != nil {
				return empty, e
			}
		}
		return reply, nil
	}
	if q.Native == nil || q.Accept == nil || c.service.agentSessionModels == nil {
		return empty, ErrInvalid
	}
	request := *q.Native
	request.RuntimeGeneration = generation
	request.LarkCLI = nil      // 客户端不得自带代理租约。
	request.SessionTools = nil // 本地工具许可必须由本次目标协商和平台授权共同签发。
	if request.TimeoutSeconds < 0 || request.TimeoutSeconds > 3600 {
		return empty, ErrInvalid
	}
	if request.WorkspaceID != q.WorkspaceID || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return empty, ErrForbidden
	}
	request.GitCredentials = nil
	if access.GroupID != "" {
		request.MCPServers = nil
	}
	lifetime, stop, confirmActive := c.grantLifetime(ctx, request.TimeoutSeconds)
	model, closeModel, e := c.service.agentSessionModels.Open(lifetime, request.WorkspaceID, request.ConversationID, request.TurnID, request.Model)
	if e != nil {
		stop()
		return empty, ErrUnavailable
	}
	request.Model = model
	closeSmart := func() {}
	if request.SmartApprovalModel != nil {
		bridgedSmart, smartClose, smartErr := c.service.agentSessionModels.Open(lifetime, request.WorkspaceID, request.ConversationID, request.TurnID+":smart-approval", *request.SmartApprovalModel)
		if smartErr != nil || smartClose == nil {
			slog.Warn("open smart approval model bridge failed, falling back to session model",
				"workspaceId", request.WorkspaceID, "conversationId", request.ConversationID, "turnId", request.TurnID, "error", smartErr)
			request.SmartApprovalModel = nil
		} else {
			request.SmartApprovalModel = &bridgedSmart
			closeSmart = smartClose
		}
	}
	closeLocalTools, err := c.prepareLocalSessionTools(lifetime, principal, &request, *q.Accept, call)
	if err != nil {
		closeSmart()
		closeModel()
		stop()
		return empty, err
	}

	closeCapabilities := func() {}
	if c.Capabilities != nil {
		endpoints, prompt, closeTools, e := c.Capabilities(lifetime, principal, request, *q.Accept)
		if e != nil || closeTools == nil {
			closeLocalTools()
			closeSmart()
			closeModel()
			stop()
			return empty, capabilityPreparationError(request, e)
		}
		request.MCPServers = endpoints
		request.Context += "\n" + prompt
		closeCapabilities = closeTools
	}
	closeCLI := func() {}
	if c.LarkCLI != nil {
		connections, closeLease, e := c.LarkCLI(lifetime, principal, request, *q.Accept)
		if e != nil || closeLease == nil {
			closeLocalTools()
			closeCapabilities()
			closeSmart()
			closeModel()
			stop()
			return empty, ErrUnavailable
		}
		request.LarkCLI = connections
		if len(connections) > 0 {
			request.Context += "\n本轮可用的 Lark/飞书连接（仅标识信息）: " + native.LarkCLIConnectionSummary(connections) + "。多个连接时，运行官方 CLI 前设置 FUSION_LARK_CLI_CONNECTION_ID 为所选 id。"
		} else {
			request.Context += "\n" + native.LarkCLIAuthorizationGuidance(request.WorkspaceID)
		}
		closeCLI = closeLease
	}
	var once sync.Once
	closeGrants := func() {
		once.Do(func() {
			stop()
			closeCLI()
			closeCapabilities()
			closeLocalTools()
			closeSmart()
			closeModel()
		})
	}
	cleanup := func() { closeGrants(); closeTransport() }
	q.Native = &request
	retained = true
	// Acceptance may succeed even if its RPC response is lost. Keep the grant
	// while the owner-scoped monitor reconciles the durable local turn.
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	response, callErr := call(callCtx, q)
	cancel()
	if callErr == nil && response.Error != "" {
		cleanup()
		return response, nil
	}
	var accepted api.Acceptance
	invalidSuccess := false
	if callErr == nil {
		if json.Unmarshal(response.Data, &accepted) != nil || accepted.Turn.ID == "" {
			// The accept may have committed before its response was lost or
			// corrupted. Reconcile it like a transport failure, but never expose an
			// undecodable response as a successful acceptance.
			invalidSuccess = true
		} else if accepted.Turn.ID != request.TurnID || (q.Operation == api.OperationMainInputAccept && accepted.MainInput != nil) {
			// 持久补充输入复用原执行，本次为候选 Turn 准备的授权不会被 Runner 使用。
			cleanup()
			return response, nil
		}
	}
	monitor := &conversationTurnMonitor{client: c, owner: user,
		workspaceID: request.WorkspaceID, conversationID: request.ConversationID, turnID: request.TurnID, actionMode: request.ActionMode,
		call: call, lifetime: lifetime, closeGrants: closeGrants, confirmActive: confirmActive}
	go monitor.run(WithoutRequestScope(context.WithoutCancel(ctx)), closeTransport)
	if callErr != nil || invalidSuccess {
		return empty, ErrUnavailable
	}
	return response, nil
}

func capabilityPreparationError(request native.RunRequest, err error) error {
	if errors.Is(err, agentruntime.ErrInvalidRuntimeTool) {
		slog.Error("agent conversation capabilities assembly invalid",
			"workspace_id", request.WorkspaceID,
			"conversation_id", request.ConversationID,
			"turn_id", request.TurnID,
			"error", err,
		)
		return err
	}
	slog.Warn("agent conversation capabilities preparation failed",
		"workspace_id", request.WorkspaceID,
		"conversation_id", request.ConversationID,
		"turn_id", request.TurnID,
		"error", err,
	)
	return ErrUnavailable
}

func shouldEvictGRPCConn(conn *grpc.ClientConn, err error) bool {
	if status.Code(err) == codes.Unavailable {
		return true
	}
	if conn == nil {
		return false
	}
	state := conn.GetState()
	return state == connectivity.TransientFailure || state == connectivity.Shutdown
}
