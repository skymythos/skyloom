import type { MessageCatalog } from "../i18n-types";

export const catalogLifecycleMessages = {
  "catalogLifecycle.inspectResource": { "zh-CN": "如何查看 {resource} 的配置与使用方式？", en: "How can I inspect the configuration and usage of {resource}?" },
  "catalogLifecycle.workspaceDescription": { "zh-CN": "仅当前工作区成员可见，需安装到 SkyBot 或绑定到员工后使用；维护权限由当前工作区管理。", en: "Visible only to members of this Workspace. Install to SkyBot or bind to an Employee before use." },
  "catalogLifecycle.publicDescription": { "zh-CN": "所有工作区均可发现和使用公开资源，维护权限由来源工作区管理。", en: "Public resources are available across Workspaces. Their source Workspace controls maintenance access." },
  "catalogLifecycle.noDefinition": { "zh-CN": "没有找到可配置的 MCP 定义。", en: "No configurable MCP definition was found." },
  "catalogLifecycle.mcpDefinitionHelp": { "zh-CN": "保存 MCP 定义后即可使用，个人凭据在连接与授权中单独配置。", en: "Use your MCP as soon as its definition is saved. Configure personal credentials separately in Connections and authorization." },
} as const satisfies MessageCatalog;
