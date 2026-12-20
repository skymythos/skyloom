package remote

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	platformmcp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Server struct {
	agentbotv1.UnimplementedAgentBotServiceServer
	runtime  agentruntime.Runtime
	capacity chan struct{}
	active   atomic.Int64
}

func NewServer(runtime agentruntime.Runtime, maxConcurrent int) (*Server, error) {
	if runtime == nil || maxConcurrent < 1 || maxConcurrent > 1024 {
		return nil, ErrInvalidConfig
	}
	return &Server{runtime: runtime, capacity: make(chan struct{}, maxConcurrent)}, nil
}

func (server *Server) Active() int64 {
	if server == nil {
		return 0
	}
	return server.active.Load()
}

func (server *Server) Execute(stream grpc.BidiStreamingServer[agentbotv1.ExecuteRequest, agentbotv1.ExecuteResponse]) error {
	if server == nil || server.runtime == nil {
		return status.Error(codes.Unavailable, "agent bot is unavailable")
	}
	select {
	case server.capacity <- struct{}{}:
		server.active.Add(1)
		defer func() { server.active.Add(-1); <-server.capacity }()
	default:
		return status.Error(codes.ResourceExhausted, "agent bot capacity exhausted")
	}
	first, err := stream.Recv()
	if err != nil {
		return status.Error(codes.InvalidArgument, "agent bot start frame is required")
	}
	start := first.GetStart()
	if start == nil {
		return status.Error(codes.InvalidArgument, "agent bot start frame is required")
	}
	var sendMu sync.Mutex
	send := func(response *agentbotv1.ExecuteResponse) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return stream.Send(response)
	}
	request, bridge, err := decodeStart(stream, start, send)
	if err != nil {
		return status.Error(codes.InvalidArgument, "agent bot start frame is invalid")
	}
	result, runErr := server.runtime.Run(stream.Context(), request)
	bridge.close()
	if runErr != nil {
		if stream.Context().Err() != nil {
			return stream.Context().Err()
		}
		return send(&agentbotv1.ExecuteResponse{Payload: &agentbotv1.ExecuteResponse_Failed{Failed: &agentbotv1.ExecuteFailed{Code: "runtime_failed", Presentation: encodePresentation(result.Presentation), Usage: encodeUsage(result)}}})
	}
	return send(&agentbotv1.ExecuteResponse{Payload: &agentbotv1.ExecuteResponse_Completed{Completed: &agentbotv1.ExecuteCompleted{Text: result.Text, Presentation: encodePresentation(result.Presentation), Usage: encodeUsage(result)}}})
}

func encodeUsage(result agentruntime.RuntimeResult) *agentbotv1.Usage {
	return encodeUsageValue(result.Usage, result.LastInputTokens)
}

func encodeUsageValue(usage agentruntime.Usage, lastInput int) *agentbotv1.Usage {
	return &agentbotv1.Usage{InputTokens: int32(usage.InputTokens), OutputTokens: int32(usage.OutputTokens), TotalTokens: int32(usage.TotalTokens), ModelCalls: int32(usage.ModelCalls), ToolCalls: int32(usage.ToolCalls), LastInputTokens: int32(lastInput), ReasoningTokens: int32(usage.ReasoningTokens), CacheReadTokens: int32(usage.CacheReadTokens), CacheWriteTokens: int32(usage.CacheWriteTokens)}
}

type mcpClientBridge struct {
	session   *mcp.ClientSession
	transport *platformmcp.ChannelTransport
	receive   chan error
	once      sync.Once
}

func (bridge *mcpClientBridge) close() {
	if bridge == nil {
		return
	}
	bridge.once.Do(func() {
		if bridge.session != nil {
			_ = bridge.session.Close()
		}
		if bridge.transport != nil {
			_ = bridge.transport.Close()
		}
	})
}

func decodeStart(stream grpc.BidiStreamingServer[agentbotv1.ExecuteRequest, agentbotv1.ExecuteResponse], start *agentbotv1.ExecuteStart, send func(*agentbotv1.ExecuteResponse) error) (agentruntime.RuntimeRequest, *mcpClientBridge, error) {
	if start.GetBudget() == nil || start.GetBudget().GetTimeoutMillis() < 0 || start.GetBudget().GetTimeoutMillis() > math.MaxInt64/int64(time.Millisecond) || start.GetMaxOutputTokens() < 0 || uint64(start.GetMaxOutputTokens()) > uint64(^uint(0)>>1) {
		return agentruntime.RuntimeRequest{}, &mcpClientBridge{}, ErrProtocol
	}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(start.GetTools()))
	for _, definition := range start.GetTools() {
		kind := definition.GetKind()
		if kind != agentbotv1.ToolKind_TOOL_KIND_QUERY && kind != agentbotv1.ToolKind_TOOL_KIND_PROPOSAL && kind != agentbotv1.ToolKind_TOOL_KIND_COMMAND {
			return agentruntime.RuntimeRequest{}, &mcpClientBridge{}, ErrProtocol
		}
		definitions = append(definitions, decodeToolDefinition(definition))
	}
	bridge := &mcpClientBridge{receive: make(chan error, 1)}
	request := agentruntime.RuntimeRequest{
		Protocol: modelconfig.ModelProtocol(start.GetProtocol()), BaseURL: start.GetBaseUrl(), APIKey: start.GetApiKey(), Model: start.GetModel(), MaxOutputTokens: int(start.GetMaxOutputTokens()), ProviderID: start.GetProviderId(),
		TurnID: start.GetTurnId(), WorkspaceID: start.GetWorkspaceId(), SystemPrompt: start.GetSystemPrompt(), TrustedContext: start.GetTrustedContext(), UserMessage: start.GetUserMessage(), PersonalContext: start.GetPersonalContext(),
		ToolDefinitions: definitions, Budget: agentruntime.RuntimeBudget{Timeout: time.Duration(start.GetBudget().GetTimeoutMillis()) * time.Millisecond, MaxModelCalls: int(start.GetBudget().GetMaxModelCalls()), MaxToolCalls: int(start.GetBudget().GetMaxToolCalls())},
	}
	if policy := start.GetPlannerToolPolicy(); policy != nil {
		request.PlannerToolPolicy = &agentruntime.PlannerToolPolicy{ToolNames: append([]string(nil), policy.GetToolNames()...), FinalizeToolName: policy.GetFinalizeToolName()}
	}
	request.CaptureObservationContent = start.GetCaptureObservationContent()
	request.Observer = agentruntime.RuntimeObserverFunc(func(_ context.Context, call agentruntime.RuntimeCallObservation) {
		frame := &agentbotv1.RuntimeCall{
			Kind: string(call.Kind), Phase: string(call.Phase), CallId: call.CallID, ToolName: call.ToolName, Protocol: string(call.Protocol), ProviderId: call.ProviderID, ModelId: call.ModelID,
			StartedUnixNano: call.StartedAt.UnixNano(), EndedUnixNano: call.EndedAt.UnixNano(), Usage: encodeUsageValue(call.Usage, 0), Failed: call.Err != nil,
			ReasoningIncludedInOutput: call.ReasoningIncludedInOutput,
		}
		if request.CaptureObservationContent && call.Content != nil {
			frame.Input = encodeRuntimeContent(call.Content.Input)
			frame.Output = encodeRuntimeContent(call.Content.Output)
		}
		_ = send(&agentbotv1.ExecuteResponse{Payload: &agentbotv1.ExecuteResponse_RuntimeCall{RuntimeCall: frame}})
	})
	if start.GetStreamText() {
		request.OnTextDelta = func(ctx context.Context, text string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return send(&agentbotv1.ExecuteResponse{Payload: &agentbotv1.ExecuteResponse_TextDelta{TextDelta: &agentbotv1.TextDelta{Text: text}}})
		}
	}
	for _, item := range start.GetHistory() {
		request.History = append(request.History, agentruntime.RuntimeMessage{Role: item.GetRole(), Text: item.GetText()})
	}
	if output := start.GetStructuredOutput(); output != nil {
		request.StructuredOutput = &agentruntime.StructuredOutput{
			Name: output.GetName(), Description: output.GetDescription(),
			Schema: json.RawMessage(append([]byte(nil), output.GetSchemaJson()...)), Strict: output.GetStrict(),
		}
	}
	if len(definitions) > 0 {
		transport, err := platformmcp.NewChannelTransport(func(_ context.Context, message []byte) error {
			return send(&agentbotv1.ExecuteResponse{Payload: &agentbotv1.ExecuteResponse_McpMessage{McpMessage: &agentbotv1.MCPMessage{Json: message}}})
		})
		if err != nil {
			return agentruntime.RuntimeRequest{}, bridge, ErrProtocol
		}
		bridge.transport = transport
		go safego.Run("agentruntime.remote_mcp_recv", func() {
			for {
				frame, receiveErr := stream.Recv()
				if receiveErr != nil {
					bridge.receive <- receiveErr
					return
				}
				message := frame.GetMcpMessage()
				if message == nil || transport.Deliver(stream.Context(), message.GetJson()) != nil {
					bridge.receive <- ErrProtocol
					return
				}
			}
		})
		client := mcp.NewClient(&mcp.Implementation{Name: "fusion-agent-bot", Version: "v1"}, nil)
		session, err := client.Connect(stream.Context(), transport, nil)
		if err != nil {
			bridge.close()
			return agentruntime.RuntimeRequest{}, bridge, ErrProtocol
		}
		bridge.session = session
		listed, err := session.ListTools(stream.Context(), nil)
		if err != nil || !sameToolSet(definitions, listed.Tools) {
			bridge.close()
			return agentruntime.RuntimeRequest{}, bridge, ErrProtocol
		}
		request.ToolExecutor = agentruntime.RuntimeToolExecutorFunc(func(callContext context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			params, paramsErr := platformmcp.CallToolParamsWithSourceID(call.Name, call.Arguments, call.SourceCallID)
			if paramsErr != nil {
				return nil, ErrInvocation
			}
			result, callErr := session.CallTool(callContext, params)
			if callErr != nil || result == nil || result.IsError || result.StructuredContent == nil {
				return nil, ErrInvocation
			}
			return json.Marshal(result.StructuredContent)
		})
	}
	return request, bridge, nil
}

func encodeRuntimeContent(items []agentruntime.RuntimeContentItem) []*agentbotv1.RuntimeContentItem {
	result := make([]*agentbotv1.RuntimeContentItem, 0, len(items))
	for _, item := range items {
		result = append(result, &agentbotv1.RuntimeContentItem{Role: item.Role, Source: item.Source, MessageId: item.MessageID, ContentType: item.ContentType, Body: item.Body})
	}
	return result
}

func sameToolSet(definitions []agentruntime.RuntimeToolDefinition, tools []*mcp.Tool) bool {
	if len(definitions) != len(tools) {
		return false
	}
	seen := make(map[string]struct{}, len(tools))
	for _, tool := range tools {
		if tool == nil {
			return false
		}
		seen[tool.Name] = struct{}{}
	}
	for _, definition := range definitions {
		if _, ok := seen[definition.ProviderName()]; !ok {
			return false
		}
	}
	return true
}

var _ agentbotv1.AgentBotServiceServer = (*Server)(nil)
