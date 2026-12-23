import type { Translator } from "../i18n";

/** 服务端内容保持原值；仅重算客户端生成的标签，不重新请求或重置草稿。 */
export function localizeColleague<T extends { localized?: (t: Translator) => Partial<T> }>(value: T, t: Translator): T {
  return { ...value, ...value.localized?.(t) };
}
