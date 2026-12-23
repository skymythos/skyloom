package mcpgateway

import (
	"context"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// OpenAPITools 从已保存的 OpenAPI 文档读取声明，不解析个人连接凭据。
func (c *Client) OpenAPITools(ctx context.Context, q api.PreviewRequest) (api.Preview, error) {
	var result api.Preview
	err := c.post(ctx, "/v1/openapi-tools", q, &result)
	return result, err
}

// Preview 在保存资产前读取声明，不创建连接或执行工具。
func (c *Client) Preview(ctx context.Context, q api.PreviewRequest) (api.Preview, error) {
	var result api.Preview
	err := c.post(ctx, "/v1/preview", q, &result)
	return result, err
}

// ToolCatalog 返回个人选择之外仍可选择的工具声明。
func (c *Client) ToolCatalog(ctx context.Context, q api.BindingRequest) (api.ToolCatalog, error) {
	var result api.ToolCatalog
	err := c.post(ctx, "/v1/tool-catalog", q, &result)
	return result, err
}

// SaveToolPolicy 只替换当前主体的工具范围，不修改管理员禁用状态。
func (c *Client) SaveToolPolicy(ctx context.Context, q api.ToolPolicyRequest) (api.ToolPolicy, error) {
	var result api.ToolPolicy
	err := c.post(ctx, "/v1/tool-policy", q, &result)
	return result, err
}
