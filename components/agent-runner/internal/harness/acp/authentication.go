package acpharness

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
	acp "github.com/coder/acp-go-sdk"
)

// AuthenticateGateway 对需要 ACP gateway 认证的 Harness 配置已冻结路由。
// localCLI 沿用个人登录；Claude/DSH/Qwen 从自己的受管配置读取凭据，不发送额外认证。
func AuthenticateGateway(ctx context.Context, client *acp.ClientSideConnection, runtimeID string, localCLI bool, baseURL, provider string, headers map[string]string) error {
	if localCLI || runtimeID == "claude" || runtimeID == "deepseek" || runtimeID == "qwen" {
		return nil
	}
	if runtimeID == "pi" {
		provider = piconfig.ProviderID
	}
	_, err := client.Authenticate(ctx, acp.AuthenticateRequest{MethodId: "gateway", Meta: map[string]any{"gateway": map[string]any{"baseUrl": baseURL, "headers": headers, "providerName": provider}}})
	return err
}

// SidecarSessionMeta 限制原生侧聊工具与设置来源；其他 Harness 不注入 Claude 字段。
func SidecarSessionMeta(runtimeID string, localCLI bool) map[string]any {
	if runtimeID != "claude" {
		return nil
	}
	sources := []string{}
	if localCLI {
		sources = []string{"user"}
	}
	return map[string]any{"claudeCode": map[string]any{"options": map[string]any{
		"tools": []string{"Read", "Grep", "Glob"}, "settingSources": sources, "persistSession": false,
	}}}
}
