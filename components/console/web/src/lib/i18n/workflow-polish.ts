import type { MessageCatalog } from "../i18n-types";

export const workflowPolishMessages = {
  "workflow.interface.task": { "zh-CN": "任务", en: "Task" },
  "workflow.interface.runtime": { "zh-CN": "运行时", en: "Runtime" },
  "workflow.worknodeFileBrowser.filesTemporarilyUnavailable": { "zh-CN": "WorkNode 文件暂不可用", en: "WorkNode files temporarily unavailable" },
  "workflow.interface.agentSession": { "zh-CN": "Agent 会话", en: "Agent session" },
  "workflow.interface.agentRun": { "zh-CN": "Agent 运行", en: "Agent run" },
  "workflow.interface.countedFiles": { "zh-CN": "{{count}} 个文件", en: { one: "{{count}} file", other: "{{count}} files" } },
  "workflow.interface.countedDocuments": { "zh-CN": "{{count}} 份文档", en: { one: "{{count}} document", other: "{{count}} documents" } },
  "workflow.interface.countedWorkItems": { "zh-CN": "{{count}} 个工作项", en: { one: "{{count}} work item", other: "{{count}} work items" } },
  "workflow.interface.countedConversationMessages": { "zh-CN": "{{count}} 条对话消息", en: { one: "{{count}} conversation message", other: "{{count}} conversation messages" } },
  "workflow.interface.countedSpans": { "zh-CN": "{{count}} 个 Span", en: { one: "{{count}} Span", other: "{{count}} Spans" } },
} as const satisfies MessageCatalog;
