package integrations

import (
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/google/uuid"
)

func OfficialMCPID(name string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("fusion://builtin-mcp/"+name)).String()
}

// officialMCPs 在既有只读市场目录中注册官方远端预配置；发布定义变化须追加版本。
func OfficialMCPs() []assetlibrary.BuiltinMCPDefinition {
	return []assetlibrary.BuiltinMCPDefinition{{
		ID: OfficialMCPID("context7"), Name: "context7", DisplayName: "Context7",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "检索开源库与框架的最新文档和代码示例。使用 Context7 官方免密钥服务，受其公共额度限制；查询内容会发送至 Context7。",
			AllowedTools: []string{"resolve-library-id", "query-docs"},
			Source:       &api.Source{Type: "remote_mcp", URL: "https://mcp.context7.com/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}},
		}},
	}, {
		ID: OfficialMCPID("github"), Name: "github", DisplayName: "GitHub",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "通过 GitHub 官方只读 MCP 查询仓库、Issue 与 Pull Request；先配置当前部署的 OAuth App，再在连接页完成个人 OAuth 授权。",
			Source: &api.Source{Type: "remote_mcp", URL: "https://api.githubcopilot.com/mcp/readonly", Transport: "streamable-http", Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: MCPArtifactParameter("GITHUB_CLIENT_ID"), ClientSecret: MCPArtifactParameter("GITHUB_CLIENT_SECRET"), Scopes: []string{"repo", "read:org"}}}},
		}},
	}, {
		ID: OfficialMCPID("linear"), Name: "linear", DisplayName: "Linear",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "通过 Linear 官方只读 MCP 查询团队、项目与 Issue；在连接页使用个人 OAuth 授权，保留 Linear 权限与工具策略。",
			Source: &api.Source{Type: "remote_mcp", URL: "https://mcp.linear.app/mcp/readonly", Transport: "streamable-http", Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{Scopes: []string{"read"}}}},
		}},
	}, {
		ID: OfficialMCPID("jira"), Name: "jira", DisplayName: "Jira",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "通过 Atlassian 官方 MCP v2 查询可访问站点与 Jira Issue；在连接页使用个人 OAuth 授权，仅请求读取与搜索权限。",
			AllowedTools: []string{"atlassianUserInfo", "getAccessibleAtlassianResources", "getJiraIssue", "searchJiraIssuesUsingJql"},
			Source:       &api.Source{Type: "remote_mcp", URL: "https://mcp.atlassian.com/v2/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{Scopes: []string{"read:me", "read:account", "offline_access", "read:jira:agent-interface", "search:jira:agent-interface"}}}},
		}},
	}, {
		ID: OfficialMCPID("lark"), Name: "lark", DisplayName: "Lark",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "通过平台内置 Lark/Feishu MCP 按需访问当前工作区已授权的企业 Lark/Feishu 个人连接、云文档、表格、多维表格、日历、任务与消息工具。",
			Source: &api.Source{Type: "remote_mcp", URL: "https://open.larksuite.com/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: api.AuthTypeEnterpriseConnector}},
		}},
	}, {
		ID: OfficialMCPID("slack"), Name: "slack", DisplayName: "Slack",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "通过平台内置 Slack MCP 按需列出和读取已授权的 Slack 文件/Canvas 文档，并通过企业机器人发送单次私聊消息。",
			AllowedTools: []string{api.ToolSlackListFiles, api.ToolSlackReadDocument, api.ToolSlackSendDirectMessage},
			Source:       &api.Source{Type: "remote_mcp", URL: api.BuiltinEnterpriseIMURL("slack"), Transport: "streamable-http", Auth: api.Authentication{Type: api.AuthTypeBuiltinEnterpriseIM}},
		}},
	}, {
		ID: OfficialMCPID("dingtalk"), Name: "dingtalk", DisplayName: "DingTalk",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "通过平台内置钉钉 MCP 按需列出和读取已授权的钉钉知识库文档，并通过企业机器人发送单次私聊消息。",
			AllowedTools: []string{api.ToolDingTalkListWorkspaces, api.ToolDingTalkReadDocument, api.ToolDingTalkSendDirectMsg},
			Source:       &api.Source{Type: "remote_mcp", URL: api.BuiltinEnterpriseIMURL("dingtalk"), Transport: "streamable-http", Auth: api.Authentication{Type: api.AuthTypeBuiltinEnterpriseIM}},
		}},
	}, {
		ID: OfficialMCPID("wecom"), Name: "wecom", DisplayName: "WeCom",
		Releases: []assetlibrary.BuiltinMCPRelease{{
			Version: "1.0.0", Description: "通过平台内置企业微信 MCP 按需列出和读取已授权的微盘/微文档，并通过企业自建应用发送单次私聊消息。",
			AllowedTools: []string{api.ToolWeComListSpaces, api.ToolWeComReadDocument, api.ToolWeComSendDirectMessage},
			Source:       &api.Source{Type: "remote_mcp", URL: api.BuiltinEnterpriseIMURL("wecom"), Transport: "streamable-http", Auth: api.Authentication{Type: api.AuthTypeBuiltinEnterpriseIM}},
		}},
	}}
}

func MCPArtifactParameter(key string) string { return "{{artifact." + key + "}}" }
