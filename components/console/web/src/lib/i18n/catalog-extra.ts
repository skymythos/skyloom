import type { MessageCatalog } from "../i18n-types";
import { agentCreateMessages } from "./agent-create";
import { modelRuntimeMessages } from "./model-runtime";

export const catalogExtraMessages = {
  ...agentCreateMessages,
  ...modelRuntimeMessages,
  "catalog.pagination.summary": { "zh-CN": "共 {{count}} 条 · {{start}}–{{end}} 条", en: { one: "{{count}} item · {{start}}–{{end}}", other: "{{count}} items · {{start}}–{{end}}" } },
  "catalog.file.editable": { "zh-CN": "{{path}} 内容", en: "{{path}} content" },
  "catalog.file.readonly": { "zh-CN": "{{path}} 只读文件内容", en: "{{path}} read-only file content" },
  "catalog.repository.defaultBranch": { "zh-CN": "仓库默认分支", en: "Repository default branch" },
  "settings.model.unselected": { "zh-CN": "未选择模型", en: "No model selected" },
  "settings.status.enabled": { "zh-CN": "已启用", en: "Enabled" },
  "settings.status.archived": { "zh-CN": "已归档", en: "Archived" },
  "catalog.resource.new": { "zh-CN": "新建 {{resource}}", en: "New {{resource}}" },
  "catalog.correction.optional": { "zh-CN": "纠正说明 可选", en: "Correction notes (optional)" },
  "settings.embedding.detectedDimensions": { "zh-CN": "已检测 {{count}} 个模型的实际向量维度", en: { one: "Detected the vector dimensions for {{count}} model", other: "Detected the vector dimensions for {{count}} models" } },
  "agent.validation.name": { "zh-CN": "请填写名称，且不要在首尾添加空格。", en: "Enter the name without leading or trailing spaces." },
  "agent.validation.version": { "zh-CN": "请填写版本，且不要在首尾添加空格。", en: "Enter the version without leading or trailing spaces." },
  "agent.validation.instructions": { "zh-CN": "请填写 Prompt，且不要在首尾添加空格。", en: "Enter the Prompt without leading or trailing spaces." },
  "catalog.metadata.revision": {"zh-CN": "revision {{revision}}", "en": "revision {{revision}}"},
  "shell.navigation.chatContext": {"zh-CN": "Chat 上下文导航", "en": "Chat context navigation"},
  "agent.validation.invalidYaml": { "zh-CN": "Agent 定义的 YAML 或 JSON 无效，请检查语法。", en: "The Agent definition contains invalid YAML or JSON. Check the syntax." },
  "catalog.table.task": { "zh-CN": "任务", en: "Task" },
  "shell.accessibility.switchWorkspaceNamed": { "zh-CN": "切换工作区：{{name}}", en: "Switch workspace: {{name}}" },
  "shell.accessibility.userMenuNamed": { "zh-CN": "{{name}}，打开用户配置", en: "{{name}}, open user settings" },
} as const satisfies MessageCatalog;
