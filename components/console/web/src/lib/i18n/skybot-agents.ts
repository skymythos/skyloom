import type { MessageCatalog } from "../i18n-types";

export const skybotAgentsMessages = {
  "skybot.agents.title": { "zh-CN": "AGENTS.md", en: "AGENTS.md" },
  "skybot.agents.description": { "zh-CN": "你的全局指令，保存后从下一轮对话生效", en: "Your global instructions take effect in the next conversation turn after saving." },
  "skybot.agents.revision": { "zh-CN": "版本 {{value1}}", en: "Revision {{value1}}" },
  "skybot.agents.saved": { "zh-CN": "已保存", en: "Saved" },
  "skybot.agents.unsaved": { "zh-CN": "未保存", en: "Unsaved" },
  "skybot.agents.hint": { "zh-CN": "Ctrl / ⌘ + S 保存", en: "Ctrl / ⌘ + S to save" },
  "skybot.agents.limit": { "zh-CN": "正文不能超过 6000 个字符，请修改后保存。", en: "The text cannot exceed 6,000 characters. Edit it before saving." },
  "skybot.agents.conflict": { "zh-CN": "服务端版本已更新。读取最新版本后，你的草稿会保留；再次保存才会覆盖。", en: "The server version has changed. Load the latest version to keep your draft, then save again to overwrite it." },
  "skybot.agents.reload": { "zh-CN": "读取最新版本", en: "Load latest version" },
  "skybot.agents.disabled": { "zh-CN": "当前指令尚未启用，保存后启用。", en: "These instructions are not enabled. Save to enable them." },
  "skybot.agents.saveFailed": { "zh-CN": "保存失败，请重试。", en: "Save failed. Try again." },
  "skybot.agents.count": { "zh-CN": "{{value1}} / 6000 字符", en: "{{value1}} / 6,000 characters" },
} satisfies MessageCatalog;
