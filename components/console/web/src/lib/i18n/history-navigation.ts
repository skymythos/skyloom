import type { MessageCatalog } from "../i18n-types";

export const historyNavigationMessages = {
  "chat.history.loadOlder": { "zh-CN": "加载更早消息", en: "Load earlier messages" },
  "chat.history.loadingMessages": { "zh-CN": "正在加载历史消息…", en: "Loading message history…" },
  "chat.history.loadFailed": { "zh-CN": "历史消息加载失败，当前内容已保留。", en: "Unable to load message history. Your current content is retained." },
  "chat.history.returnLatest": { "zh-CN": "返回最新消息", en: "Return to latest messages" },
  "chat.history.newMessagesAvailable": { "zh-CN": "有新消息", en: "New messages available" },
  "chat.history.syncingEvents": { "zh-CN": "正在同步本页的执行记录…", en: "Synchronizing execution records for this page…" },
  "chat.history.eventsSyncFailed": { "zh-CN": "执行记录同步失败，完整状态暂不可用。", en: "Unable to synchronize execution records. Complete status is temporarily unavailable." },
  "chat.history.activeContext": { "zh-CN": "当前执行上下文", en: "Current execution context" },
} as const satisfies MessageCatalog;
