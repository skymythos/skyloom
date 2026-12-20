import type { MessageCatalog } from "../i18n-types";
export const employeeChatMessages = {
  "employee.chat.employee": { "zh-CN": "本次协作员工", en: "Employee for this collaboration" },
  "employee.chat.remove": { "zh-CN": "移除协作员工", en: "Remove employee" },
  "employee.chat.sourceLocated": { "zh-CN": "已定位到来源消息", en: "Located the source message" },
  "employee.chat.sourceMissing": { "zh-CN": "来源消息当前不可用，未定位到其他消息。", en: "The source message is unavailable. No other message was selected." },
} satisfies MessageCatalog;
