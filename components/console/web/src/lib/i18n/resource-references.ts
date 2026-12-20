import type { MessageCatalog } from "../i18n-types";

export const resourceReferenceMessages = {
  "resourceReferences.agentRequiredParameters": { "zh-CN": "此 Agent 地址包含变量，请使用个人参数；缺少必需参数时无法加入。", en: "This Agent address contains variables. Use your personal parameters; required parameters must be configured before joining." },
  "resourceReferences.agentOptionalParameters": { "zh-CN": "可选。可为此次协作使用个人认证参数。", en: "Optional. Use your personal authentication parameters for this collaboration." },
  "resourceReferences.runtimeParameters": { "zh-CN": "运行参数", en: "Runtime parameters" },
  "resourceReferences.runtimeDescription": { "zh-CN": "使用当前已保存的资源和个人参数。", en: "Use the current saved resources and your personal parameters." },
  "resourceReferences.installDescription": { "zh-CN": "选择要安装的 Skill 和 MCP，直接使用已保存内容及个人参数。", en: "Select Skills and MCP servers to install using their saved content and your personal parameters." },
  "resourceReferences.usePersonalParameters": { "zh-CN": "使用个人参数", en: "Use personal parameters" },
  "resourceReferences.noAvailableResources": { "zh-CN": "暂无可用的资源。", en: "No resources are available." },
  "resourceReferences.loadingAgents": { "zh-CN": "正在读取可用 Agent…", en: "Loading available Agents…" },
  "resourceReferences.loadingSkills": { "zh-CN": "正在读取可用 Skill…", en: "Loading available Skills…" },
  "resourceReferences.noMatchingAgents": { "zh-CN": "没有匹配的可用 Agent。", en: "No matching available Agents." },
  "resourceReferences.noMatchingSkills": { "zh-CN": "没有匹配的可用 Skill，可前往能力市场点击「安装到 SkyBot」。", en: "No matching available Skills. Install one from Capabilities first." },
  "resourceReferences.noMatchingCommands": { "zh-CN": "没有匹配的命令或已安装 Skill，可前往能力市场点击「安装到 SkyBot」。", en: "No matching commands or installed Skills. Install Skills from Capabilities first." },
  "resourceReferences.searchSkills": { "zh-CN": "搜索 Skill", en: "Search Skills" },
} as const satisfies MessageCatalog;
