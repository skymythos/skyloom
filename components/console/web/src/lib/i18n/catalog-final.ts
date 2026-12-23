import type { MessageCatalog } from "../i18n-types";

export const catalogFinalMessages = {
  "catalog.final.chat": {"zh-CN":"对话","en":"Chat"},
  "catalog.final.tasks": {"zh-CN":"任务","en":"Tasks"},
  "catalog.final.team": {"zh-CN":"团队","en":"Team"},
  "catalog.final.myAccount": {"zh-CN":"我的账号","en":"My account"},
  "catalog.final.embeddingGateway": {"zh-CN":"Embedding 网关","en":"Embedding Gateway"},
  "catalog.final.slackWorkspaceId": {"zh-CN":"Slack 工作区 ID","en":"Slack workspace ID"},
  "catalog.final.imTenantId": {"zh-CN":"IM 租户 ID","en":"IM tenant ID"},
  "catalog.final.administrationSettings": {"zh-CN":"管理 / 设置","en":"Administration / Settings"},
  "catalog.final.admin": {"zh-CN":"管理员","en":"Admin"},
  "catalog.final.provider": {"zh-CN":"服务提供方","en":"Provider"},
  "catalog.final.appId": {"zh-CN":"App ID","en":"App ID"},
  "catalog.final.appSecret": {"zh-CN":"App Secret","en":"App Secret"},
  "catalog.final.llmGateway": {"zh-CN":"LLM 网关","en":"LLM Gateway"},
  "catalog.final.llmGatewayKey": {"zh-CN":"LLM Gateway Key","en":"LLM Gateway Key"},
  "catalog.final.marketplace": {"zh-CN":"能力市场","en":"Capabilities"},
  "catalog.final.clientId": {"zh-CN":"Client ID","en":"Client ID"},
  "catalog.final.clientSecret": {"zh-CN":"Client Secret","en":"Client Secret"},
  "catalog.final.platform": {"zh-CN":"平台","en":"Platform"},
  "catalog.final.administration": {"zh-CN":"管理","en":"Administration"},
  "catalog.final.slug": {"zh-CN":"标识名","en":"Slug"},

  "catalog.final.staticKnowledgeModels": {"zh-CN": "知识模型", "en": "Knowledge models"},
  "catalog.final.staticAiGateway": {"zh-CN": "AI 网关", "en": "AI gateway"},
  "catalog.final.staticAgentRuntime": {"zh-CN": "Agent 运行时", "en": "Agent runtime"},
} as const satisfies MessageCatalog;
