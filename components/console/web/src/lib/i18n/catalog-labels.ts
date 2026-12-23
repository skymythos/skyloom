import type { MessageCatalog } from "../i18n-types";

export const catalogLabelMessages = {
  "catalog.labels.member": {"zh-CN":"成员","en":"Member"},
  "catalog.labels.resizeSidebar": {"zh-CN":"调整侧边栏宽度","en":"Resize sidebar"},
  "catalog.labels.resizeAssistant": {"zh-CN":"调整助手宽度","en":"Resize assistant"},
  "catalog.labels.dragToResizeDoubleClickToReset": {"zh-CN":"拖拽调整宽度，双击恢复默认","en":"Drag to resize; double-click to reset"},
  "catalog.labels.workspace": {"zh-CN":"工作区","en":"Workspace"},
  "catalog.labels.public": {"zh-CN":"公开","en":"Public"},
  "catalog.labels.gitServices": {"zh-CN":"Git 链接器","en":"Git connectors"},
  "catalog.labels.status": {"zh-CN":"状态","en":"Status"},
  "catalog.labels.workspaceOrganization": {"zh-CN":"工作区所属组织","en":"Workspace organization"},
  "catalog.labels.workspaceLlmGatewayCredentials": {"zh-CN":"工作区 LLM 网关凭据","en":"Workspace LLM gateway credentials"},
  "catalog.labels.workspaceLlmGatewayApiKey": {"zh-CN":"工作区 LLM 网关 API Key","en":"Workspace LLM gateway API Key"},
  "catalog.labels.gitRef": {"zh-CN":"Git ref","en":"Git ref"},
  "catalog.labels.skillName": {"zh-CN":"Skill 名称","en":"Skill name"},
  "catalog.labels.workspaceAdministrator": {"zh-CN":"工作区管理员","en":"Workspace administrator"},
  "catalog.labels.viewer": {"zh-CN":"只读成员","en":"Viewer"},
} as const satisfies MessageCatalog;
