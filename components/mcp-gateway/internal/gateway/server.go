package gateway

import (
	"context"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Service) mcpServerScoped(ctx context.Context, id string, scopedTools leaseToolScope) (*mcp.Server, error) {
	c, _, loadErr := s.load(ctx, id)
	tools, err := s.toolsScoped(ctx, id, scopedTools)
	if err != nil {
		return nil, err
	}
	srv, err := s.serverWithToolsForTransportScoped(id, tools, mcpskills.TransportStreamableHTTP, scopedTools)
	if err != nil {
		return nil, err
	}
	if loadErr == nil && isLarkEnterpriseSource(c.Binding.Source) {
		attachLarkResourceProxy(s.config, c, srv)
	}
	return srv, nil
}

func (s *Service) serverWithToolsScoped(id string, tools []*mcp.Tool, scopedTools leaseToolScope) (*mcp.Server, error) {
	return s.serverWithToolsForTransportScoped(id, tools, mcpskills.TransportLegacySSE, scopedTools)
}

func (s *Service) serverWithToolsForTransportScoped(id string, tools []*mcp.Tool, transport mcpskills.Transport, scopedTools leaseToolScope) (*mcp.Server, error) {
	// 目录由请求主动刷新，不承诺推送变更；否则 SDK AddTool 会通知客户端再次列举，形成循环。
	options := &mcp.ServerOptions{Capabilities: serverCapabilitiesForTransport(transport, s.skillsPolicyForConnection())}
	server := mcp.NewServer(&mcp.Implementation{Name: "fusion-mcp-gateway", Version: "1"}, options)
	if err := s.registerToolsScoped(server, id, tools, scopedTools); err != nil {
		return nil, err
	}
	return server, nil
}

func (s *Service) registerToolsScoped(server *mcp.Server, id string, tools []*mcp.Tool, scopedTools leaseToolScope) error {
	for _, tool := range tools {
		err := addTool(server, tool, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result, err := s.callScoped(ctx, id, request.Params.Name, request.Params.Arguments, scopedTools)
			if err != nil {
				return toolFailure(err)
			}
			return runtimeOutputResult(result)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// legacyCatalogScoped 不复用 SSE 握手时的目录快照；每次列举重新检查策略和个人授权。
// tools/call 仍经过 SDK 的参数校验及 call 的实时鉴权；列举失败不泄露依赖错误。
// SSE 不提供新协议的 server/discover，使新版客户端正确回落到旧版 initialize。
func (s *Service) legacyCatalogScoped(server *mcp.Server, id string, initial []*mcp.Tool, scopedTools leaseToolScope) mcp.Middleware {
	var mu sync.Mutex
	previous := catalogNames(initial)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method == "server/discover" {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "SSE requires initialize"}
			}
			if method != "tools/list" {
				return next(ctx, method, request)
			}
			mu.Lock()
			defer mu.Unlock()
			tools, err := s.toolsScoped(ctx, id, scopedTools)
			if err != nil {
				return nil, ErrUpstream
			}
			previous, err = s.refreshCatalogScoped(server, id, previous, tools, scopedTools)
			if err != nil {
				return nil, ErrUpstream
			}
			return &mcp.ListToolsResult{Tools: tools}, nil
		}
	}
}

// refreshCatalogScoped 清理消失的声明，避免长连接累积每次上游工具目录的历史版本。
// 即使 SDK 拒绝某个新声明，也记录本轮名称集合，下一次列举仍能回收已写入的声明。
func (s *Service) refreshCatalogScoped(server *mcp.Server, id string, previous map[string]bool, tools []*mcp.Tool, scopedTools leaseToolScope) (map[string]bool, error) {
	current := catalogNames(tools)
	removed := []string{}
	for name := range previous {
		if !current[name] {
			removed = append(removed, name)
		}
	}
	server.RemoveTools(removed...)
	return current, s.registerToolsScoped(server, id, tools, scopedTools)
}

func catalogNames(tools []*mcp.Tool) map[string]bool {
	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		names[tool.Name] = true
	}
	return names
}
