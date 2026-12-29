import type { MessageCatalog } from "../../i18n-types";

export const managedChannelMessages = {
  "managedChannels.intakeTitle": { "zh-CN": "接入通道", en: "Channels" },
  "managedChannels.memoryTitle": { "zh-CN": "团队共享记忆", en: "Team shared memory" },
  "managedChannels.configure": { "zh-CN": "配置", en: "Configure" },
  "managedChannels.configureNamed": { "zh-CN": "配置 {{name}}", en: "Configure {{name}}" },
  "managedChannels.dialogTitle": { "zh-CN": "{{name}} 配置", en: "{{name}} configuration" },
  "managedChannels.runtimeTitle": { "zh-CN": "运行设置", en: "Runtime settings" },
  "managedChannels.memoryDescription": { "zh-CN": "提取团队经验，会话上下文保持独立。", en: "Extract shared insights while keeping conversation context separate." },
  "managedChannels.dirtyImmediate": { "zh-CN": "请先保存草稿，再绑定、解绑或更改通道状态。", en: "Save the draft before binding, unbinding, or changing the channel state." },
  "managedChannels.orgUnavailable": { "zh-CN": "组织通道未启用或尚未确认，无法绑定或启用；已启用的通道仍可停用或解绑。", en: "The organization channel is disabled or unconfirmed, so it cannot be bound or enabled. An enabled channel can still be disabled or unbound." },
  "managedChannels.imImmediate": { "zh-CN": "绑定、解绑和通道开关会立即生效。", en: "Binding, unbinding, and channel state changes take effect immediately." },
  "managedChannels.enableOrgImAction": { "zh-CN": "前往启用组织 IM 通道", en: "Enable organization IM channel" },
  "managedChannels.selfCheckTitle": { "zh-CN": "连通性自检", en: "Connectivity check" },
  "managedChannels.selfCheckStep1": { "zh-CN": "1. 应用凭据已校验", en: "1. App credentials verified" },
  "managedChannels.selfCheckStep1Pending": { "zh-CN": "1. 待校验应用凭据", en: "1. Verify app credentials" },
  "managedChannels.selfCheckStep2": { "zh-CN": "2. 事件连接已就绪", en: "2. Event connection ready" },
  "managedChannels.selfCheckStep2Pending": { "zh-CN": "2. 绑定后自动建立连接", en: "2. Connects after binding" },
  "managedChannels.selfCheckStep3": { "zh-CN": "3. 群消息与身份权限", en: "3. Group & identity scopes" },
  "managedChannels.unbindTitle": { "zh-CN": "解绑 {{name}}", en: "Unbind {{name}}" },
  "managedChannels.unbindDescription": { "zh-CN": "确认解绑 {{name}}？解绑后此通道将无法接收新消息。", en: "Unbind {{name}}? This channel will no longer receive new messages." },
  "managedChannels.unbindConfirm": { "zh-CN": "确认解绑", en: "Confirm unbind" },
  "managedChannels.imNonLarkOboHint": {
    "zh-CN": "当前智能体包含「调用方委托令牌 (OBO)」模式的 MCP 工具；使用此渠道时，需在「设置 → 企业连接」开启对应渠道的企业登录并由用户完成账号绑定，或切换为「工作区共享凭据」模式。",
    en: "This agent includes OBO MCP tools. Enable enterprise login for this channel under Settings → Enterprise Connections and have users link their accounts, or switch those tools to Workspace credentials.",
  },
} as const satisfies MessageCatalog;
