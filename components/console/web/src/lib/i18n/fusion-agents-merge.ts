import type { MessageCatalog } from "../i18n-types";

/** Fusion Agents merge 相关文案。 */
export const fusionAgentsMergeMessages = {
  "mcp.mcpAssetsApi.endpointRejected": { "zh-CN": "平台不允许这个地址，改用 HTTPS 公网地址", en: "This URL is not allowed. Use a public HTTPS URL." },
  "mcp.mcpAssetsApi.discoveryFailed": { "zh-CN": "没找到工具，检查地址和个人密钥后再试", en: "Could not find tools. Check the URL and your secrets, then try again." },
  "mcp.mcpAssetsApi.invalidDefinition": { "zh-CN": "MCP 设置有误，可能要用 HTTPS 公网地址", en: "Check the MCP settings. It may need a public HTTPS URL." },
  "mcp.mcpCreateDrawer.remoteUrlMustBeHttpOrHttps": { "zh-CN": "用 HTTP 或 HTTPS 地址，不带密码", en: "Use an HTTP or HTTPS URL without a password." },
  "catalog.fusionManagedRoleForm.noMcpToLink": { "zh-CN": "还没有可关联的 MCP", en: "No MCP services to link yet" },
  "cowork.coworkSubscriptionEditor.runsAsYouHint": { "zh-CN": "用你的账号运行所选版本，运行环境由任务决定", en: "Runs the selected version as you. The task sets the environment." },
} as const satisfies MessageCatalog;
