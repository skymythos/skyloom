import type { MessageCatalog } from "../../i18n-types";

export const managedReleaseMessages = {
  "managedReleases.recent": { "zh-CN": "最近发布", en: "Recent releases" },
  "managedReleases.viewAll": { "zh-CN": "查看全部", en: "View all" },
  "managedReleases.current": { "zh-CN": "当前", en: "Current" },
  "managedReleases.details": { "zh-CN": "查看详情", en: "View details" },
  "managedReleases.detailsVersion": { "zh-CN": "查看 v{{version}} 详情", en: "View v{{version}} details" },
  "managedReleases.name": { "zh-CN": "发布时名称", en: "Published name" },
  "managedReleases.environment": { "zh-CN": "环境 ID", en: "Environment ID" },
  "managedReleases.reason": { "zh-CN": "不可用原因", en: "Unavailable reason" },
  "managedReleases.manageAvailability": { "zh-CN": "可用性管理", en: "Manage availability" },
  "managedReleases.available": { "zh-CN": "可供 Automation 使用", en: "Available for Automation" },
  "managedReleases.unavailable": { "zh-CN": "暂不可供 Automation 使用", en: "Unavailable for Automation" },
  "managedReleases.closed": { "zh-CN": "已关闭新绑定", en: "Closed to new bindings" },
  "managedReleases.revoked": { "zh-CN": "执行授权已撤销", en: "Execution authorization revoked" },
  "managedReleases.specUnavailable": { "zh-CN": "执行配置不可用或不支持 Automation", en: "Execution configuration unavailable or unsupported in Automation" },
  "managedReleases.dependencyUnavailable": { "zh-CN": "执行依赖不可用", en: "Execution dependency unavailable" },
  "managedReleases.stale": { "zh-CN": "正在显示上次读取的结果。", en: "Showing the last loaded results." },
} as const satisfies MessageCatalog;
