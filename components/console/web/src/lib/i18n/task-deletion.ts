import type { MessageCatalog } from "../i18n-types";

export const taskDeletionMessages = {
  "taskQueue.description": { "zh-CN": "查看正式 Task 的进度、执行过程与交付结果。", en: "View progress, execution, and results for formal Tasks." },
  "taskQueue.execution": { "zh-CN": "执行", en: "Execution" },
  "taskQueue.version": { "zh-CN": "v{{version}}", en: "v{{version}}" },
} as const satisfies MessageCatalog;
