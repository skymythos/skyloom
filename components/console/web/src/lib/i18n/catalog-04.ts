import type { MessageCatalog } from "../i18n-types";

export const catalog04Messages = {
  "agent.agentInlineEditor.basicInformation": {"zh-CN":"基本信息","en":"Basic information"},
  "agent.agentInlineEditor.executionConfiguration": {"zh-CN":"执行配置","en":"Execution configuration"},
  "agent.agentInlineEditor.boundCapabilities": {"zh-CN":"绑定能力","en":"Bound capabilities"},
  "agent.agentInlineEditor.noUnsavedChanges": {"zh-CN":"尚无未保存的修改","en":"No unsaved changes"},
  "agent.agentInlineEditor.unsavedChanges": {"zh-CN":"有未保存的修改","en":"Unsaved changes"},
  "agent.agentInlineEditor.cancel": {"zh-CN":"取消","en":"Cancel"},
  "agent.agentInlineEditor.saving": {"zh-CN":"正在保存…","en":"Saving…"},
  "agent.agentInlineEditor.editContent": {"zh-CN":"编辑内容","en":"Edit content"},
} as const satisfies MessageCatalog;
