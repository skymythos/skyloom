package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var ErrToolCall = errors.New("remote MCP tool call failed")

// MCPCall 在当前个人配置内调用一个工具；凭据只在本次连接内存在。
// 网络失败可能发生在远端副作用之后，调用方必须保留 unknown，不能盲目重试写操作。
func MCPCall(ctx context.Context, policy mcpendpoint.Policy, content json.RawMessage, name string, arguments any) (json.RawMessage, error) {
	endpoint, client, closeClient, err := mcpHTTPClient(policy, content)
	if err != nil {
		return nil, err
	}
	defer closeClient()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "fusion-report", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		return nil, ErrToolCall
	}
	defer func() { _ = session.Close() }()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil || result == nil || result.IsError {
		return nil, ErrToolCall
	}
	return toolJSON(result)
}

func toolJSON(result *mcp.CallToolResult) (json.RawMessage, error) {
	if len(result.Content) != 1 {
		return nil, ErrToolCall
	}
	value, ok := result.Content[0].(*mcp.TextContent)
	if !ok || len(value.Text) > 2<<20 || !json.Valid([]byte(value.Text)) {
		return nil, ErrToolCall
	}
	return json.RawMessage(value.Text), nil
}
