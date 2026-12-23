import type { MessageCatalog } from "../i18n-types";

export const onboardingGatewayMessages = {
  "onboarding.gateway.protocol.responses": { "zh-CN": "OpenAI Responses", en: "OpenAI Responses" },
  "onboarding.gateway.protocol.chatCompletions": { "zh-CN": "OpenAI Chat Completions", en: "OpenAI Chat Completions" },
  "onboarding.gateway.protocol.anthropicMessages": { "zh-CN": "Anthropic Messages", en: "Anthropic Messages" },
  "onboarding.gateway.cliSummary": { "zh-CN": "按模型协议自动选择可用模型；需要时可手动绑定或禁用。个人凭据另行授权。", en: "Selects available models automatically by protocol. Bind a model manually or disable the CLI when needed. Personal credentials are authorized separately." },
  "onboarding.gateway.cliManagementDescription": { "zh-CN": "可覆盖自动选择，为 CLI 指定兼容模型或关闭 CLI。", en: "Override automatic selection by assigning a compatible model to a CLI or disabling it." },
} as const satisfies MessageCatalog;
