package agentbotv1

import (
	"net/url"
	"strings"
)

// LarkCLIAuthorizationGuidance 在本轮无可用连接时给出当前工作区的恢复入口，
// 不从空集合推断具体原因，也不把历史授权或工具查询失败当作当前可用凭据。
func LarkCLIAuthorizationGuidance(workspaceID string) string {
	return LarkAuthorizationGuidanceWithBaseURL("", workspaceID)
}

// LarkAuthorizationGuidanceWithBaseURL 在本轮无可用连接时给出当前工作区的恢复入口；
// 当 consoleBaseURL 非空时生成完整可点击 URL，否则回退站内相对路径。
func LarkAuthorizationGuidanceWithBaseURL(consoleBaseURL, workspaceID string) string {
	link := "/w/" + url.PathEscape(workspaceID) + "/connectors?type=enterprise"
	if base := strings.TrimRight(strings.TrimSpace(consoleBaseURL), "/"); base != "" {
		link = base + link
	}
	return "本轮没有可用的 Lark/飞书授权连接，此状态覆盖此前会话中的连接摘要。" +
		"仅在用户当前任务需要访问飞书或 Lark 时，先在聊天回复中说明暂时无法访问，并直接提供可点击的 Markdown 链接：[前往授权](" + link + ")。" +
		"请用户在当前工作区的「连接器」检查或完成本人授权；若组织尚未开放个人内容授权或「允许 Agent 使用内置飞书/Lark 工具」，应联系管理员启用。" +
		"空连接不能证明用户未授权；若连接页已显示有效授权，应排查连接是否可用于本轮执行，不要反复要求授权。" +
		"无需再次运行 CLI 或查询平台工具来确认这个已知的空连接状态；工具查询失败也不代表用户未授权。" +
		"授权后请用户回到当前会话发送「继续」，下一轮会重新检查连接；不要声称授权已完成或飞书操作已成功，不得自动重放此前的创建、发送等写操作。" +
		"与飞书或 Lark 无关的任务正常处理，不主动插入授权提示。"
}
