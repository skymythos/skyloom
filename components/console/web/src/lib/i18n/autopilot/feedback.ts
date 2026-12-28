import type { MessageCatalog } from "../../i18n-types";

export const autopilotFeedbackMessages = {
  "autopilot.editor.conflictHint": {
    "zh-CN": "检测到后台版本已更新，请重新加载最新配置后再保存。",
    en: "The configuration was updated in the background. Reload the latest version before saving.",
  },
  "autopilot.editor.reloadLatest": { "zh-CN": "重新加载最新配置", en: "Reload latest configuration" },

  "autopilot.publish.interactionOnly": {
    "zh-CN": "可发布用于 IM / OpenAPI 对话；暂不可供 Automation 流程编排。",
    en: "Ready to publish for IM / OpenAPI chat; unavailable for Automation flows.",
  },
  "autopilot.publish.blocked": {
    "zh-CN": "存在阻断项，请先修复以下配置后再发布。",
    en: "Blocked from publishing. Resolve the following issues first.",
  },
  "autopilot.publish.blocker.employeeSourceImportRequired": {
    "zh-CN": "当前模式为从员工派生，请先在「智能体配置」（或新建时的「定义智能体」）点击「从员工导入」应用配置。",
    en: "Employee source mode requires importing configuration from an Employee in Configuration (or Define agent when creating) first.",
  },
  "autopilot.publish.blocker.knowledgeExecutionUnavailable": {
    "zh-CN": "当前版本暂不支持在发布态中挂载知识库，请先移除知识库配置后再发布。",
    en: "Knowledge attachments are not supported in published Managed Agents yet. Remove knowledge entries before publishing.",
  },
  "autopilot.publish.blocker.workspaceSkillUnavailable": {
    "zh-CN": "所选 Skill 不可用、已下架或无当前工作区访问权限，请检查「智能体配置」（或「定义智能体」）中的 Skill 列表。",
    en: "One or more selected skills are unavailable or not accessible in this workspace. Check the skill list in Configuration (or Define agent).",
  },
  "autopilot.publish.blocker.workspaceSkillUnavailableNamed": {
    "zh-CN": "所选 Skill「{{name}}」不可用、已下架或无当前工作区访问权限，请检查「智能体配置」（或「定义智能体」）中的 Skill 列表。",
    en: "Skill \"{{name}}\" is unavailable or not accessible in this workspace. Check the skill list in Configuration (or Define agent).",
  },
  "autopilot.publish.blocker.skillDownloadsUnavailable": {
    "zh-CN": "平台当前未配置 Skill 包下载签名服务，暂时无法发布包含 Skill 的版本。",
    en: "Skill package download signing is not configured on the server.",
  },
  "autopilot.publish.blocker.mcpAutomationUnavailable": {
    "zh-CN": "包含个人授权（OBO）模式的 MCP：支持发布后在 IM 与 OpenAPI 对话中使用，暂不支持绑定到 Automation 流程；如需在 Automation 中编排，请切换为「工作区共享凭据」并选择工作区运行环境。",
    en: "Includes OBO MCP tools: available for IM and OpenAPI chat, not supported in Automation flows. Switch to Workspace credentials with a workspace environment to use in Automation.",
  },
  "autopilot.publish.blocker.workspaceMcpConfigurationUnavailable": {
    "zh-CN": "MCP 工具配置校验未通过，请检查工作区运行环境、凭据模式及能力状态。",
    en: "MCP configuration validation failed. Check the workspace environment, credential mode, and MCP availability.",
  },
  "autopilot.publish.blocker.workspaceMcpUnavailableNamed": {
    "zh-CN": "MCP「{{name}}」工作区配置校验未通过，请检查运行环境与凭据。",
    en: "Workspace configuration validation failed for MCP \"{{name}}\". Check environment and credentials.",
  },
  "autopilot.publish.blocker.workspaceMcpMissingKeys": {
    "zh-CN": "MCP「{{name}}」缺少工作区环境变量：{{keys}}。",
    en: "MCP \"{{name}}\" is missing workspace environment keys: {{keys}}.",
  },
  "autopilot.publish.blocker.mcpOboCredentialModeRequired": {
    "zh-CN": "OAuth 或企业连接器类型的 MCP 必须使用「调用方委托令牌 (OBO)」凭据模式，不支持「工作区共享凭据」。",
    en: "OAuth and enterprise connector MCP bindings must use OBO credential mode instead of workspace credentials.",
  },
  "autopilot.publish.blocker.mcpRequiresWorkspaceEnvironment": {
    "zh-CN": "使用「工作区共享凭据」模式的 MCP 必须先在「概览 → 运行设置」（或新建时的「托管与接入」）中选择一个工作区运行环境（或将该 MCP 改为「调用方委托令牌 (obo)」模式）。",
    en: "MCP bindings using workspace credentials require selecting a workspace runtime environment in Overview → Runtime settings (or Hosting & channels when creating), or switching to OBO mode.",
  },
  "autopilot.publish.blocker.mcpDuplicateBinding": {
    "zh-CN": "存在重复绑定的 MCP 工具，请移除重复项后再发布。",
    en: "Duplicate MCP bindings found. Remove duplicate MCP entries before publishing.",
  },
  "autopilot.publish.blocker.mcpAssetDisabled": {
    "zh-CN": "绑定的 MCP 工具已在能力市场全局停用，请先启用或移除该 MCP。",
    en: "A bound MCP asset is disabled in the Capability Library. Re-enable or remove it.",
  },
  "autopilot.publish.blocker.mcpAssetDeprecated": {
    "zh-CN": "绑定的 MCP 工具版本已废弃，请升级或更换版本后再发布。",
    en: "A bound MCP asset version is deprecated. Select an active version before publishing.",
  },
  "autopilot.publish.blocker.mcpAssetUnavailable": {
    "zh-CN": "绑定的 MCP 工具不存在、引用格式无效或当前工作区无权访问，请重新选择。",
    en: "A bound MCP asset is missing, invalid, or inaccessible in this workspace.",
  },
  "autopilot.publish.blocker.exactWorkspaceModelRequired": {
    "zh-CN": "发布版本必须选择精确的模型（格式为「网关::模型」），请先在「智能体配置」（或「定义智能体」）中重新选择模型。",
    en: "Publishing requires an exact gateway and model selection in Configuration (or Define agent).",
  },
  "autopilot.publish.blocker.workspaceModelUnavailable": {
    "zh-CN": "所选模型在当前工作区不可用或网关未配置，请更换可用模型后再发布。",
    en: "The selected model is unavailable or not configured for this workspace.",
  },
  "autopilot.publish.blocker.workspaceEnvironmentUnavailable": {
    "zh-CN": "所选工作区运行环境不可用或无权访问，请在「概览 → 运行设置」（或新建时的「托管与接入」）中重新选择环境。",
    en: "The selected workspace runtime environment is unavailable or inaccessible in Overview → Runtime settings (or Hosting & channels when creating).",
  },

  "autopilot.publish.blocker.mcpBotCredentialModeRequired": {
    "zh-CN": "飞书/Lark MCP 必须使用绑定机器人身份 (bot)，请保存后重试。",
    en: "Feishu/Lark MCP must use the bound bot app identity (bot).",
  },
  "autopilot.publish.blocker.mcpBotImBindingRequired": {
    "zh-CN": "启用飞书/Lark MCP 前，请先为该数字员工绑定并启用专属飞书或 Lark 机器人。",
    en: "Bind and enable a dedicated Feishu or Lark bot on this agent before publishing with Feishu/Lark MCP.",
  },
  "autopilot.import.reason.credentialModeRequired": { "zh-CN": "需要确认 MCP 凭据模式", en: "MCP credential mode selection required" },
  "autopilot.import.reason.workspaceModelUnavailable": {
    "zh-CN": "员工默认模型在当前工作区不可用，导入后需手动重新选择模型",
    en: "Employee default model is unavailable in this workspace; select a model after import",
  },
  "autopilot.import.reason.workspaceModelSelectionRequired": {
    "zh-CN": "员工未配置默认模型，导入后请手动选择模型",
    en: "Employee has no default model; select a model after import",
  },
  "autopilot.import.reason.workspaceSkillUnavailable": {
    "zh-CN": "员工关联的部分 Skill 在当前工作区不可用或无访问权限",
    en: "Some employee skills are unavailable or inaccessible in this workspace",
  },
  "autopilot.import.reason.workspaceMcpUnavailable": {
    "zh-CN": "员工关联的部分 MCP 在当前工作区不可用、已停用或无访问权限",
    en: "Some employee MCP assets are unavailable, disabled, or inaccessible in this workspace",
  },
  "autopilot.import.reason.capabilityImportUnavailable": {
    "zh-CN": "暂不支持自动导入该类型能力",
    en: "Automatic import is unsupported for this capability kind",
  },

  "autopilot.sessionDetail.errorSandboxInfra": {
    "zh-CN": "云端运行环境调度异常（沙箱服务不可用或鉴权失败），请联系管理员检查沙箱集群配置。",
    en: "Cloud sandbox provisioning failed (control plane unavailable or unauthorized). Contact your administrator.",
  },
  "autopilot.sessionDetail.errorTimeout": {
    "zh-CN": "会话执行超时，请稍后重试或拆分任务复杂度。",
    en: "Session execution timed out. Try again or split the task.",
  },
  "autopilot.sessionDetail.errorMcpAuth": {
    "zh-CN": "工具调用或凭据授权失败，请检查相关 MCP 个人或工作区凭据配置。",
    en: "MCP tool execution or credential authorization failed. Check your personal or workspace MCP credentials.",
  },
  "autopilot.sessionDetail.errorModel": {
    "zh-CN": "模型网关调用异常或配额受限，请检查模型网关状态与配额。",
    en: "Model gateway request failed or hit rate/quota limits. Check gateway health and quotas.",
  },
  "autopilot.sessionDetail.errorGeneric": {
    "zh-CN": "会话执行未能完成，请查看下方技术详情或联系管理员排查。",
    en: "Session execution failed. Expand technical details below or contact your administrator.",
  },
  "autopilot.sessionDetail.errorTechnicalDetails": { "zh-CN": "查看技术详情", en: "Technical details" },

  "autopilot.error.imAppAlreadyBound": {
    "zh-CN": "该企业 IM 应用（App ID）已绑定到其他 Managed Agent 或平台全局机器人，请先解绑或更换新的应用凭据。",
    en: "This IM app (App ID) is already bound to another Managed Agent or the platform bot. Unbind it first or use a different app.",
  },
  "autopilot.error.imAppAlreadyBoundToAgent": {
    "zh-CN": "该企业 IM 应用（App ID）已被 Managed Agent「{{name}}」占用，请先解绑或更换新的应用凭据。",
    en: "This IM app (App ID) is already bound to Managed Agent \"{{name}}\". Unbind it first or use a different app.",
  },
  "autopilot.error.imAppAlreadyBoundToPlatform": {
    "zh-CN": "该企业 IM 应用（App ID）已被平台全局共享 IM 连接器占用，请更换新的应用凭据。",
    en: "This IM app (App ID) is already bound to the platform shared IM connector. Use a different app.",
  },
  "autopilot.error.imCredentialInvalid": {
    "zh-CN": "IM 机器人凭据被平台拒绝，请核对 App ID 与密钥是否正确。",
    en: "IM bot credentials were rejected by the provider. Check the App ID and secret.",
  },
  "autopilot.error.imProviderUnavailable": {
    "zh-CN": "IM 平台服务暂时不可用，请稍后重试。",
    en: "The IM provider is temporarily unavailable. Please try again later.",
  },
  "autopilot.error.publishPreviewChanged": {
    "zh-CN": "发布预览期间配置已发生变化，请关闭弹窗重新预览后再发布。",
    en: "The draft or configuration changed after previewing. Refresh the preview before publishing.",
  },
  "autopilot.error.publishKeyConflict": {
    "zh-CN": "发布请求幂等键冲突，请重新发起预览并发布。",
    en: "Publish idempotency key conflict. Re-open the publication preview and try again.",
  },
  "autopilot.error.agentInUse": {
    "zh-CN": "该 Managed Agent 仍被现有流程、会话或订阅引用，请先清理引用后再删除。",
    en: "This Managed Agent is still referenced by existing flows, sessions, or subscriptions.",
  },
  "autopilot.error.releaseUnavailable": {
    "zh-CN": "当前发布的 Agent 版本已不可用或所依赖资源已被停用。",
    en: "This published Managed Agent version or one of its dependencies is unavailable.",
  },
  "autopilot.error.mcpAuthRequired": {
    "zh-CN": "所选 MCP 需要完成个人凭据或 OAuth 授权后才可调用，请先在个人环境中完成配置。",
    en: "The bound MCP requires personal credentials or OAuth authorization in your personal environment.",
  },
  "autopilot.error.employeeSourceChanged": {
    "zh-CN": "来源员工配置已更新，请重新刷新导入预览后再应用。",
    en: "The source employee configuration changed. Refresh the import preview and try again.",
  },
} as const satisfies MessageCatalog;
