import type { Translator } from "../i18n";

/** 反馈保留显式翻译函数；语言切换只重算展示，不修改请求、草稿或编辑器状态。 */
export type ChatFeedback = string | { readonly render: (t: Translator) => string };

export function renderChatFeedback(t: Translator, value: ChatFeedback | undefined): string {
  return typeof value === "string" ? value : value?.render(t) ?? "";
}
