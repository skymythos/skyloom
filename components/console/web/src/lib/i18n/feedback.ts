import type { MessageCatalog } from "../i18n-types";

/** 接口提示、操作 toast 与查询状态组件的统一文案。 */
export const feedbackMessages = {
  "feedback.offlineTitle": { "zh-CN": "没有网络连接", en: "No network connection" },
  "feedback.offline": { "zh-CN": "网络已断开或无法连接服务，请检查网络后重试。", en: "You are offline or the service cannot be reached. Check your network and try again." },
  "feedback.traceId": { "zh-CN": "错误编号：{{id}}", en: "Error ID: {{id}}" },
  "feedback.copyTraceId": { "zh-CN": "复制错误编号", en: "Copy error ID" },
  "feedback.traceIdCopied": { "zh-CN": "已复制错误编号", en: "Error ID copied" },
  "feedback.actionFailed": { "zh-CN": "操作失败", en: "Action failed" },
  "feedback.settingsSaved": { "zh-CN": "配置已保存", en: "Configuration saved" },
  "feedback.backgroundFailed": { "zh-CN": "后台刷新失败", en: "Background refresh failed" },
  "feedback.toastClose": { "zh-CN": "关闭提示", en: "Close notification" },
  "feedback.toastRegion": { "zh-CN": "通知", en: "Notifications" },
  "feedback.loadFailed.title": { "zh-CN": "无法加载内容", en: "Could not load this content" },
  "feedback.refreshFailed.title": { "zh-CN": "刷新失败，下面显示的是之前的数据", en: "Refresh failed. Showing the previous data." },
  "feedback.filteredEmpty.title": { "zh-CN": "没有符合条件的结果", en: "No results match" },
  "feedback.filteredEmpty.description": { "zh-CN": "调整或清除筛选后再试。", en: "Change or clear the filters and try again." },
  "feedback.filteredEmpty.clear": { "zh-CN": "清除筛选", en: "Clear filters" },
  "feedback.loading": { "zh-CN": "正在加载…", en: "Loading…" },
} as const satisfies MessageCatalog;
