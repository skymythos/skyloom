import type { MessageCatalog } from "../i18n-types";

export const chatInterfaceMessages = {
  "chat.interface.conversationScopeHint": { "zh-CN": "对话与项目协作；子 Thread 在项目内查看", en: "Conversations and project collaboration; find child threads within projects" },
  "chat.interface.taskScopeHint": { "zh-CN": "查看工作流任务与执行记录", en: "View workflow tasks and execution history" },
  "chat.interface.waitingForFrozenContext": { "zh-CN": "正在等待冻结上下文准备完成。", en: "Waiting for the frozen context to become available." },
  "chat.interface.taskPreparationFailed": { "zh-CN": "任务准备失败，请查看任务详情。", en: "Task preparation failed. Open the task details." },
  "chat.interface.precision": { "zh-CN": "精确率", en: "Precision" },
  "chat.interface.workspaceId": { "zh-CN": "工作区 {{id}}", en: "Workspace {{id}}" },
  "chat.interface.fusionBot": { "zh-CN": "SkyBot", en: "SkyBot" },
  "chat.interface.fusionAgents": { "zh-CN": "Automations", en: "Automations" },
  "chat.interface.knowledgeModels": { "zh-CN": "知识模型", en: "Knowledge models" },
  "chat.interface.aiGateway": { "zh-CN": "AI 网关", en: "AI Gateway" },
  "chat.interface.agentRuntime": { "zh-CN": "Agent 运行时", en: "Agent runtime" },
  "chat.interface.taskId": { "zh-CN": "任务 {{id}}", en: "Task {{id}}" },
  "chat.interface.namedTask": { "zh-CN": "任务：{{name}}", en: "Task: {{name}}" },
  "chat.interface.task": { "zh-CN": "任务", en: "Task" },
  "chat.interface.notDelivered": { "zh-CN": "未投递", en: "Not delivered" },
  "chat.interface.pending": { "zh-CN": "待处理", en: "Pending" },
  "chat.interface.workspace": { "zh-CN": "工作区", en: "Workspace" },
  "chat.interface.knowledge": { "zh-CN": "知识库", en: "Knowledge" },
  "chat.interface.tasks": { "zh-CN": "任务", en: "Tasks" },
  "chat.interface.marketplace": { "zh-CN": "市场", en: "Capabilities" },
} as const satisfies MessageCatalog;
