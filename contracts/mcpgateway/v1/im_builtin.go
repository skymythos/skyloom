package mcpgateway

import "strings"

const (
	AuthTypeBuiltinEnterpriseIM = "builtin_enterprise_im"
	BuiltinEnterpriseIMPath     = "/internal/v1/builtin-mcp-im"

	ToolSlackListFiles           = "slack_list_files"
	ToolSlackReadDocument        = "slack_read_document"
	ToolSlackSendDirectMessage   = "slack_send_direct_message"
	ToolDingTalkListWorkspaces   = "dingtalk_list_workspaces"
	ToolDingTalkReadDocument     = "dingtalk_read_document"
	ToolDingTalkSendDirectMsg    = "dingtalk_send_direct_message"
	ToolWeComListSpaces          = "wecom_list_spaces"
	ToolWeComReadDocument        = "wecom_read_document"
	ToolWeComSendDirectMessage   = "wecom_send_direct_message"
	builtinEnterpriseIMURLPrefix = "https://builtin.skymythos.internal/im/"
)

// BuiltinEnterpriseIMURL 返回指定企业 IM 内置 MCP 的内部逻辑 URL。
func BuiltinEnterpriseIMURL(provider string) string {
	return builtinEnterpriseIMURLPrefix + strings.ToLower(strings.TrimSpace(provider))
}

// BuiltinIMProviderFromURL 解析内置企业 IM MCP 逻辑 URL 中的厂商标识。
func BuiltinIMProviderFromURL(rawURL string) (string, bool) {
	provider, ok := strings.CutPrefix(strings.TrimSpace(rawURL), builtinEnterpriseIMURLPrefix)
	if !ok {
		return "", false
	}
	switch provider {
	case "slack", "dingtalk", "wecom":
		return provider, true
	default:
		return "", false
	}
}

// BuiltinIMRequest 描述 mcp-gateway 发往控制面的内置企业 IM 工具调用请求。
type BuiltinIMRequest struct {
	Provider      string           `json:"provider"`
	AssetID       string           `json:"assetId"`
	OwnerUserID   string           `json:"ownerUserId"`
	WorkspaceID   string           `json:"workspaceId"`
	EnvironmentID string           `json:"environmentId,omitempty"`
	ToolName      string           `json:"toolName"`
	Arguments     string           `json:"arguments,omitempty"`
	ManagedCall   *ManagedToolCall `json:"managedCall,omitempty"`
}

// BuiltinIMResponse 描述控制面执行内置企业 IM 工具后的结构化响应。
type BuiltinIMResponse struct {
	OK      bool   `json:"ok"`
	IsError bool   `json:"isError,omitempty"`
	Text    string `json:"text"`
}
