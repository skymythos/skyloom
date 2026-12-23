package application

import (
	"context"
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/marketplace/discovery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reportMCPConfiguration struct {
	Content             json.RawMessage
	CredentialRevisions map[string]uint64
}

// 个人飞书参数先经过既有身份/区域校验，再送入独立 Gateway；禁止故障后改为直连。
func (c reportMCPCaller) gatewayBinding(configuration reportMCPConfiguration) (api.BindingRequest, error) {
	_, source, err := mcpgateway.ParseSource(configuration.Content)
	if err != nil {
		return api.BindingRequest{}, err
	}
	purpose, err := reportGatewayPurpose(c.scope.APIDomain)
	if err != nil {
		return api.BindingRequest{}, err
	}
	return api.BindingRequest{CredentialRevisions: configuration.CredentialRevisions, Purpose: purpose, OwnerUserID: c.scope.OwnerID, WorkspaceID: c.scope.WorkspaceID, EnvironmentID: c.connection.EnvironmentID, AssetID: c.connection.AssetID, Version: c.connection.Version, Source: source}, nil
}
func (c reportMCPCaller) tools(ctx context.Context, configuration reportMCPConfiguration) ([]*mcp.Tool, error) {
	if c.reports.gateway == nil {
		if mcpgateway.RequiresGateway(configuration.Content) {
			return nil, mcpgateway.ErrUnavailable
		}
		return discovery.MCPTools(ctx, c.reports.policy, configuration.Content)
	}
	binding, err := c.gatewayBinding(configuration)
	if err != nil {
		return nil, err
	}
	tools, _, err := discovery.GatewayTools(ctx, c.reports.gateway, binding)
	return tools, err
}

// 区域变换是报表执行定义，与市场原定义共用资产身份，但不能共用不可变连接。
func reportGatewayPurpose(domain string) (string, error) {
	switch domain {
	case "", "https://open.larksuite.com":
		return "work-report:lark", nil
	case "https://open.feishu.cn":
		return "work-report:feishu", nil
	default:
		return "", nativereport.ErrInvalid
	}
}

func (c reportMCPCaller) call(ctx context.Context, configuration reportMCPConfiguration, name string, args any) (json.RawMessage, error) {
	if c.reports.gateway == nil {
		if mcpgateway.RequiresGateway(configuration.Content) {
			return nil, mcpgateway.ErrUnavailable
		}
		return discovery.MCPCall(ctx, c.reports.policy, configuration.Content, name, args)
	}
	binding, err := c.gatewayBinding(configuration)
	if err != nil {
		return nil, err
	}
	return discovery.GatewayCall(ctx, c.reports.gateway, binding, name, args)
}
