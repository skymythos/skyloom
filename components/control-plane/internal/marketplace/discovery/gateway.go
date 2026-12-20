package discovery

import (
	"context"
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// GatewayTools 使用内部管理合同读取绑定的工具声明，凭据不进入公开响应。
func GatewayTools(ctx context.Context, client *mcpgateway.Client, binding api.BindingRequest) ([]*mcp.Tool, api.Discovery, error) {
	result, err := client.Discover(ctx, binding)
	if err != nil {
		return nil, result, err
	}
	raw, err := json.Marshal(result.Tools)
	if err != nil {
		return nil, result, ErrDiscovery
	}
	var tools []*mcp.Tool
	if json.Unmarshal(raw, &tools) != nil {
		return nil, result, ErrDiscovery
	}
	if tools == nil {
		tools = []*mcp.Tool{}
	}
	return tools, result, nil
}

// GatewayCall 保持原来报表调用的 JSON 文本解包合同；标准 MCP 结果由 Gateway 保留。
func GatewayCall(ctx context.Context, client *mcpgateway.Client, binding api.BindingRequest, name string, args any) (json.RawMessage, error) {
	arguments, err := json.Marshal(args)
	if err != nil {
		return nil, ErrToolCall
	}
	raw, err := client.Call(ctx, api.CallRequest{Binding: binding, Name: name, Arguments: arguments})
	if err != nil {
		return nil, err
	}
	var result mcp.CallToolResult
	if json.Unmarshal(raw, &result) != nil || result.IsError {
		return nil, ErrToolCall
	}
	return toolJSON(&result)
}
