import type { MessageCatalog } from "../i18n-types";

export const workflowStaticMessages = {
  "workflow.interface.capabilities": { "zh-CN": "能力", en: "Capabilities" },
  "workflow.interface.files": { "zh-CN": "文件", en: "Files" },
  "workflow.interface.cache": { "zh-CN": "缓存", en: "Cache" },
  "workflow.interface.providerModel": { "zh-CN": "Provider 模型", en: "Provider model" },
  "workflow.interface.modelProtocol": { "zh-CN": "模型协议", en: "Model protocol" },
  "workflow.interface.policyDigest": { "zh-CN": "策略摘要", en: "Policy digest" },
  "workflow.interface.agentSessionPod": { "zh-CN": "Agent 会话 Pod", en: "Agent session Pod" },
  "task.createTaskPage.workspaceFlowOption": {"zh-CN": "{{title}} · 工作区", en: "{{title}} · Workspace"},
  "task.createTaskPage.privateSuffix": {"zh-CN": " · 私有", en: " · Private"},
  "task.createTaskPage.protectedSuffix": {"zh-CN": " · 受保护", en: " · Protected"},
  "task.creation.failure": {"zh-CN":"任务创建失败，请检查配置后重试。", en:"Task creation failed. Check the configuration and try again."},
  "observe.labels.input": {"zh-CN":"输入", en:"Input"},
  "observe.labels.output": {"zh-CN":"输出", en:"Output"},
  "observe.labels.outputReasoning": {"zh-CN":"输出 / 推理", en:"Output / Reasoning"},
  "workflow.interface.contextDocuments": {"zh-CN":"文档", en:"Documents"},
  "workflow.interface.runtimeTask": {"zh-CN":"运行时 / 任务", en:"Runtime / Task"},
  "workflow.interface.localFake": {"zh-CN":"本地模拟", en:"Local fake"},
  "workflow.interface.notResolved": {"zh-CN":"尚未解析", en:"Not resolved"},
  "workflow.flowDesignWorkbench.confirmationRequiredByMode": {"zh-CN":"当前模式要求确认", en:"Confirmation required by mode"},
  "workflow.flowDesignWorkbench.highRiskChange": {"zh-CN":"高风险变更", en:"High-risk change"},
} as const satisfies MessageCatalog;
