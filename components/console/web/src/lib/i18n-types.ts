export type ConsoleLocale = "zh-CN" | "en";
/** 数量按当前 locale 格式化；ID、revision、代码及用户内容传字符串，保留原值。 */
export type MessageValues = Readonly<Record<string, string | number>>;
type PluralMessage = Readonly<{ one: string; other: string }>;
export type MessageTemplate = string | PluralMessage;
export type MessageCatalog = Readonly<Record<string, Readonly<Record<ConsoleLocale, MessageTemplate>>>>;
