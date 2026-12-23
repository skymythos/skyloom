import type { MessageCatalog } from "../i18n-types";

export const taskPrerequisiteMessages = {
  "errors.taskCredentialsRequired": {
    "zh-CN": "当前任务缺少个人模型凭据或 Git 连接授权。请到当前工作区的“连接器”页面完成配置后重试。",
    en: "This task needs your personal model credential or Git authorization. Open Connectors in the current workspace, complete the configuration, and try again.",
  },
} as const satisfies MessageCatalog;
