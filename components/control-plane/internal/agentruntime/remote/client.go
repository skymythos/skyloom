package remote

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	platformmcp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/grpcpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var (
	ErrInvalidConfig = errors.New("agent bot remote configuration is invalid")
	ErrUnavailable   = errors.New("agent bot remote runtime is unavailable")
	ErrProtocol      = errors.New("agent bot remote protocol failed")
	ErrInvocation    = errors.New("agent bot remote invocation failed")
)

var defaultClientPool = grpcpool.New(grpcpool.Config{})

type ClientConfig struct {
	Endpoint      string
	Token         string
	CAFile        string
	AllowInsecure bool
	DialOptions   []grpc.DialOption
	Pool          *grpcpool.Pool
}

type Client struct {
	connection *grpc.ClientConn
	client     agentbotv1.AgentBotServiceClient
	token      string
	pool       *grpcpool.Pool
	host       string
	release    func()
}

func NewClient(config ClientConfig) (*Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(config.Endpoint))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" {
		return nil, ErrInvalidConfig
	}
	token := strings.TrimSpace(config.Token)
	if len(token) < 32 || len(token) > 4096 {
		return nil, ErrInvalidConfig
	}
	var transport credentials.TransportCredentials
	if parsed.Scheme == "https" {
		tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: parsed.Hostname()}
		if caFile := strings.TrimSpace(config.CAFile); caFile != "" {
			contents, readErr := os.ReadFile(caFile)
			if readErr != nil {
				return nil, ErrInvalidConfig
			}
			roots, poolErr := x509.SystemCertPool()
			if poolErr != nil || roots == nil {
				roots = x509.NewCertPool()
			}
			if !roots.AppendCertsFromPEM(contents) {
				return nil, ErrInvalidConfig
			}
			tlsConfig.RootCAs = roots
		}
		transport = credentials.NewTLS(tlsConfig)
	} else {
		if !config.AllowInsecure && !isLoopbackHost(parsed.Hostname()) {
			return nil, ErrInvalidConfig
		}
		transport = insecure.NewCredentials()
	}
	return newClientFromTransport(parsed, token, config, transport)
}

func newClientFromTransport(parsed *url.URL, token string, config ClientConfig, transport credentials.TransportCredentials) (*Client, error) {
	dialOptions := append([]grpc.DialOption{grpc.WithTransportCredentials(transport)}, config.DialOptions...)
	pool := config.Pool
	if pool == nil && len(config.DialOptions) == 0 {
		pool = defaultClientPool
	}
	target := "passthrough:///" + parsed.Host
	if pool != nil {
		connection, release, acquireErr := pool.Acquire(parsed.Scheme, parsed.Host, target, dialOptions...)
		if acquireErr != nil {
			return nil, ErrUnavailable
		}
		return &Client{
			connection: connection,
			client:     agentbotv1.NewAgentBotServiceClient(connection),
			token:      token,
			pool:       pool,
			host:       parsed.Host,
			release:    release,
		}, nil
	}
	connection, err := grpc.NewClient(target, dialOptions...)
	if err != nil {
		return nil, ErrUnavailable
	}
	return &Client{connection: connection, client: agentbotv1.NewAgentBotServiceClient(connection), token: token, host: parsed.Host}, nil
}

func (client *Client) Close() error {
	if client == nil {
		return nil
	}
	if client.release != nil {
		client.release()
		return nil
	}
	if client.connection == nil {
		return nil
	}
	return client.connection.Close()
}

func (client *Client) evictIfUnhealthy(err error) {
	if client == nil || client.pool == nil || err == nil {
		return
	}
	if status.Code(err) == codes.Unavailable {
		client.pool.Evict(client.host)
		return
	}
	if client.connection == nil {
		return
	}
	state := client.connection.GetState()
	if state == connectivity.TransientFailure || state == connectivity.Shutdown {
		client.pool.Evict(client.host)
	}
}

func (client *Client) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if client == nil || client.client == nil {
		return runtimeTransportFailure(nil), ErrUnavailable
	}
	if request.OutputTokenLimit != 0 {
		return remoteFailure("runtime_setup", "unsupported_output_token_limit", "远程运行时不支持输出 token 上限"), ErrInvocation
	}
	if request.Budget.Timeout < 0 {
		return remoteFailure("runtime_setup", "invalid_runtime_budget", "运行请求时间预算无效"), ErrInvocation
	}
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		return remoteFailure("runtime_setup", "tool_runtime_setup_failed", "工具运行环境初始化失败"), ErrInvocation
	}
	toolIndex := make(map[string]agentruntime.RuntimeTool, len(tools))
	definitions := make([]*agentbotv1.ToolDefinition, 0, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		encoded := encodeToolDefinition(definition)
		if encoded == nil {
			return remoteFailure("runtime_setup", "invalid_tool_definition", "工具定义超出远程协议范围"), ErrInvocation
		}
		toolIndex[definition.ProviderName()] = tool
		definitions = append(definitions, encoded)
	}
	streamContext, cancelStream := context.WithCancel(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+client.token))
	defer cancelStream()
	stream, err := client.client.Execute(streamContext)
	if err != nil {
		client.evictIfUnhealthy(err)
		return runtimeTransportFailure(err), ErrUnavailable
	}
	start := &agentbotv1.ExecuteStart{
		Protocol: string(request.Protocol), BaseUrl: request.BaseURL, ApiKey: request.APIKey, Model: request.Model, MaxOutputTokens: int64(request.MaxOutputTokens), ProviderId: request.ProviderID,
		TurnId: request.TurnID, WorkspaceId: request.WorkspaceID, SystemPrompt: request.SystemPrompt,
		TrustedContext: request.TrustedContext, UserMessage: request.UserMessage, PersonalContext: request.PersonalContext, Tools: definitions,
		Budget: &agentbotv1.RuntimeBudget{TimeoutMillis: request.Budget.Timeout.Milliseconds(), MaxModelCalls: int32(request.Budget.MaxModelCalls), MaxToolCalls: int32(request.Budget.MaxToolCalls)},
	}
	start.CaptureObservationContent = request.CaptureObservationContent
	start.StreamText = request.OnTextDelta != nil
	if policy := request.PlannerToolPolicy; policy != nil {
		if len(policy.ToolNames) == 0 || policy.FinalizeToolName == "" {
			return remoteFailure("runtime_setup", "invalid_planner_tool_policy", "规划工具策略无效"), ErrInvocation
		}
		for _, name := range policy.ToolNames {
			if _, ok := toolIndex[name]; !ok {
				return remoteFailure("runtime_setup", "invalid_planner_tool_policy", "规划工具策略无效"), ErrInvocation
			}
		}
		start.PlannerToolPolicy = &agentbotv1.PlannerToolPolicy{ToolNames: append([]string(nil), policy.ToolNames...), FinalizeToolName: policy.FinalizeToolName}
	}
	for _, item := range request.History {
		start.History = append(start.History, &agentbotv1.RuntimeMessage{Role: item.Role, Text: item.Text})
	}
	if request.StructuredOutput != nil {
		start.StructuredOutput = &agentbotv1.StructuredOutput{
			Name: request.StructuredOutput.Name, Description: request.StructuredOutput.Description,
			SchemaJson: append([]byte(nil), request.StructuredOutput.Schema...), Strict: request.StructuredOutput.Strict,
		}
	}
	if err = stream.Send(&agentbotv1.ExecuteRequest{Payload: &agentbotv1.ExecuteRequest_Start{Start: start}}); err != nil {
		client.evictIfUnhealthy(err)
		return runtimeTransportFailure(err), ErrUnavailable
	}
	var mcpTransport *platformmcp.ChannelTransport
	var mcpSession interface{ Close() error }
	if len(tools) > 0 {
		var sendMu sync.Mutex
		mcpTransport, err = platformmcp.NewChannelTransport(func(_ context.Context, message []byte) error {
			sendMu.Lock()
			defer sendMu.Unlock()
			return stream.Send(&agentbotv1.ExecuteRequest{Payload: &agentbotv1.ExecuteRequest_McpMessage{McpMessage: &agentbotv1.MCPMessage{Json: message}}})
		})
		if err != nil {
			return remoteFailure("runtime_setup", "tool_runtime_setup_failed", "工具运行环境初始化失败"), ErrProtocol
		}
		mcpServer, serverErr := platformmcp.NewServer(request.TurnID, request.WorkspaceID, tools)
		if serverErr != nil {
			return remoteFailure("runtime_setup", "tool_runtime_setup_failed", "工具运行环境初始化失败"), ErrProtocol
		}
		mcpSession, err = mcpServer.Connect(ctx, mcpTransport, nil)
		if err != nil {
			return remoteFailure("runtime_setup", "tool_runtime_setup_failed", "工具运行环境初始化失败"), ErrProtocol
		}
		defer mcpSession.Close()
		defer mcpTransport.Close()
	}
	for {
		response, receiveErr := stream.Recv()
		if receiveErr != nil {
			if ctx.Err() != nil {
				return runtimeTransportFailure(ctx.Err()), ctx.Err()
			}
			client.evictIfUnhealthy(receiveErr)
			return runtimeTransportFailure(receiveErr), ErrUnavailable
		}
		switch payload := response.Payload.(type) {
		case *agentbotv1.ExecuteResponse_TextDelta:
			if request.OnTextDelta == nil || payload.TextDelta == nil {
				cancelStream()
				return remoteFailure("runtime_transport", "protocol_failed", "远程运行协议处理失败"), ErrProtocol
			}
			if callbackErr := request.OnTextDelta(ctx, payload.TextDelta.GetText()); callbackErr != nil {
				cancelStream()
				_ = stream.CloseSend()
				return runtimeTransportFailure(callbackErr), callbackErr
			}
		case *agentbotv1.ExecuteResponse_McpMessage:
			if mcpTransport == nil || payload.McpMessage == nil || mcpTransport.Deliver(ctx, payload.McpMessage.GetJson()) != nil {
				return remoteFailure("runtime_transport", "protocol_failed", "远程运行协议处理失败"), ErrProtocol
			}
		case *agentbotv1.ExecuteResponse_ToolCall:
			result := client.executeTool(ctx, request, toolIndex, payload.ToolCall)
			if sendErr := stream.Send(&agentbotv1.ExecuteRequest{Payload: &agentbotv1.ExecuteRequest_ToolResult{ToolResult: result}}); sendErr != nil {
				return runtimeTransportFailure(sendErr), ErrUnavailable
			}
		case *agentbotv1.ExecuteResponse_Completed:
			_ = stream.CloseSend()
			usage := payload.Completed.GetUsage()
			return agentruntime.RuntimeResult{Text: payload.Completed.GetText(), Presentation: decodePresentation(payload.Completed.GetPresentation()), Usage: decodeUsage(usage), LastInputTokens: int(usage.GetLastInputTokens())}, nil
		case *agentbotv1.ExecuteResponse_Failed:
			_ = stream.CloseSend()
			usage := payload.Failed.GetUsage()
			return agentruntime.RuntimeResult{Presentation: decodePresentation(payload.Failed.GetPresentation()), Usage: decodeUsage(usage), LastInputTokens: int(usage.GetLastInputTokens())}, ErrInvocation
		case *agentbotv1.ExecuteResponse_RuntimeCall:
			call := payload.RuntimeCall
			if call == nil {
				return remoteFailure("runtime_transport", "protocol_failed", "远程运行协议处理失败"), ErrProtocol
			}
			if request.Observer != nil {
				observation := agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallKind(call.GetKind()), Phase: agentruntime.RuntimeCallPhase(call.GetPhase()), CallID: call.GetCallId(), ToolName: call.GetToolName(), Protocol: modelconfig.ModelProtocol(call.GetProtocol()), ProviderID: call.GetProviderId(), ModelID: call.GetModelId(), Usage: decodeUsage(call.GetUsage()), ReasoningIncludedInOutput: call.GetReasoningIncludedInOutput()}
				if call.GetStartedUnixNano() > 0 {
					observation.StartedAt = time.Unix(0, call.GetStartedUnixNano()).UTC()
				}
				if call.GetEndedUnixNano() > 0 {
					observation.EndedAt = time.Unix(0, call.GetEndedUnixNano()).UTC()
				}
				if call.GetFailed() {
					observation.Err = ErrInvocation
				}
				if request.CaptureObservationContent {
					observation.Content = &agentruntime.RuntimeCallContent{Input: decodeRuntimeContent(call.GetInput()), Output: decodeRuntimeContent(call.GetOutput())}
				}
				request.Observer.ObserveRuntimeCall(ctx, observation)
			}
		default:
			return remoteFailure("runtime_transport", "protocol_failed", "远程运行协议处理失败"), ErrProtocol
		}
	}
}

func decodeRuntimeContent(items []*agentbotv1.RuntimeContentItem) []agentruntime.RuntimeContentItem {
	result := make([]agentruntime.RuntimeContentItem, 0, len(items))
	for _, item := range items {
		if item != nil {
			result = append(result, agentruntime.RuntimeContentItem{Role: item.GetRole(), Source: item.GetSource(), MessageID: item.GetMessageId(), ContentType: item.GetContentType(), Body: item.GetBody()})
		}
	}
	return result
}

func decodeUsage(usage *agentbotv1.Usage) agentruntime.Usage {
	if usage == nil {
		return agentruntime.Usage{}
	}
	return agentruntime.Usage{InputTokens: int(usage.GetInputTokens()), OutputTokens: int(usage.GetOutputTokens()), TotalTokens: int(usage.GetTotalTokens()), ModelCalls: int(usage.GetModelCalls()), ToolCalls: int(usage.GetToolCalls()), ReasoningTokens: int(usage.GetReasoningTokens()), CacheReadTokens: int(usage.GetCacheReadTokens()), CacheWriteTokens: int(usage.GetCacheWriteTokens())}
}

func runtimeTransportFailure(err error) agentruntime.RuntimeResult {
	code := codes.Unknown
	transportCode := ""
	message := "当前记录未包含具体原因，需根据本轮标识排查"
	reason := "runtime_unavailable"
	if err == nil {
		message = "远程运行服务暂时不可用"
	} else {
		switch {
		case errors.Is(err, context.Canceled):
			code = codes.Canceled
		case errors.Is(err, context.DeadlineExceeded):
			code = codes.DeadlineExceeded
		default:
			code = status.Code(err)
		}
	}
	if code != codes.Unknown {
		transportCode = code.String()
		switch code {
		case codes.Unavailable:
			message = "远程运行服务暂时不可用"
		case codes.DeadlineExceeded:
			message = "远程运行服务响应超时"
		case codes.ResourceExhausted:
			message = "远程运行服务当前容量不足"
		case codes.Unauthenticated, codes.PermissionDenied:
			message = "远程运行服务拒绝了当前访问"
		case codes.Canceled:
			reason, message = "request_cancelled", "远程运行请求已取消"
		}
	}
	result := remoteFailure("runtime_transport", reason, message)
	result.Presentation.FailureTransportCode = transportCode
	return result
}

func remoteFailure(stage, reason, message string) agentruntime.RuntimeResult {
	return agentruntime.RuntimeResult{Presentation: agentruntime.RuntimePresentation{FailureStage: stage, FailureReason: reason, FailureMessage: message}}
}

func (client *Client) executeTool(ctx context.Context, request agentruntime.RuntimeRequest, tools map[string]agentruntime.RuntimeTool, call *agentbotv1.ToolCall) *agentbotv1.ToolResult {
	result := &agentbotv1.ToolResult{CallId: call.GetCallId(), Name: call.GetName()}
	tool, ok := tools[call.GetName()]
	if !ok || strings.TrimSpace(call.GetCallId()) == "" || !json.Valid(call.GetArgumentsJson()) {
		result.ErrorCode = "tool_unavailable"
		return result
	}
	boundArguments, _, bindErr := tool.BindArguments(request.WorkspaceID, call.GetArgumentsJson())
	if bindErr != nil {
		result.ErrorCode = "invalid_arguments"
		return result
	}
	definition := tool.Definition()
	toolContext, cancel := context.WithTimeout(ctx, definition.Timeout)
	defer cancel()
	output, err := tool.Execute(toolContext, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: call.GetName(), Arguments: boundArguments, SourceCallID: call.GetCallId()})
	if err != nil || toolContext.Err() != nil {
		result.ErrorCode = "tool_failed"
		return result
	}
	var outputValue any
	if len(output) > definition.MaxOutputBytes || json.Unmarshal(output, &outputValue) != nil || !tool.ValidateOutput(outputValue) {
		result.ErrorCode = "invalid_output"
		return result
	}
	result.OutputJson = output
	return result
}

// encodeToolDefinition 返回 nil 表示输出上限不能由远程协议的 int32 字段表示。
func encodeToolDefinition(definition agentruntime.RuntimeToolDefinition) *agentbotv1.ToolDefinition {
	const maxInt32 = 1<<31 - 1
	if definition.MaxOutputBytes < 0 || definition.MaxOutputBytes > maxInt32 {
		return nil
	}
	kind := agentbotv1.ToolKind_TOOL_KIND_QUERY
	if definition.Kind == agentruntime.RuntimeToolProposal {
		kind = agentbotv1.ToolKind_TOOL_KIND_PROPOSAL
	} else if definition.Kind == agentruntime.RuntimeToolCommand {
		kind = agentbotv1.ToolKind_TOOL_KIND_COMMAND
	}
	return &agentbotv1.ToolDefinition{Kind: kind, Name: definition.Name, Version: definition.Version, Description: definition.Description, InputSchemaJson: definition.InputSchema, OutputSchemaJson: definition.OutputSchema, TimeoutMillis: definition.Timeout.Milliseconds(), MaxOutputBytes: int32(definition.MaxOutputBytes), Scope: string(definition.Scope)}
}

func decodeToolDefinition(definition *agentbotv1.ToolDefinition) agentruntime.RuntimeToolDefinition {
	kind := agentruntime.RuntimeToolQuery
	if definition.GetKind() == agentbotv1.ToolKind_TOOL_KIND_PROPOSAL {
		kind = agentruntime.RuntimeToolProposal
	} else if definition.GetKind() == agentbotv1.ToolKind_TOOL_KIND_COMMAND {
		kind = agentruntime.RuntimeToolCommand
	}
	return agentruntime.RuntimeToolDefinition{Kind: kind, Scope: agentruntime.RuntimeToolScope(definition.GetScope()), Name: definition.GetName(), Version: definition.GetVersion(), Description: definition.GetDescription(), InputSchema: definition.GetInputSchemaJson(), OutputSchema: definition.GetOutputSchemaJson(), Timeout: time.Duration(definition.GetTimeoutMillis()) * time.Millisecond, MaxOutputBytes: int(definition.GetMaxOutputBytes())}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (client *Client) String() string {
	return fmt.Sprintf("AgentBotRemoteRuntime(%t)", client != nil && client.connection != nil)
}

var _ agentruntime.Runtime = (*Client)(nil)
