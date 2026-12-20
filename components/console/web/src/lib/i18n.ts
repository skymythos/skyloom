import type { ConsoleLocale, MessageValues, MessageTemplate } from "./i18n-types";
import { defaultCatalog, keyIndex, loadLocaleCatalog } from "virtual:console-i18n";
import { readBrowserStorage } from "./browser-storage";
export type { ConsoleLocale, MessageValues } from "./i18n-types";
export type { MessageKey } from "./i18n/catalog-source";
import type { MessageKey } from "./i18n/catalog-source";
export type Translator = (key: MessageKey, values?: MessageValues) => string;

type LocaleCatalog = readonly MessageTemplate[];
// 开发与测试环境下中文随主模块同步就绪；生产构建将双语包拆为独立 JSON，由入口预先按当前语言拉取。
const catalogs = new Map<ConsoleLocale, LocaleCatalog>(defaultCatalog ? [["zh-CN", defaultCatalog]] : []);
const pending = new Map<ConsoleLocale, Promise<void>>();
const defaultDateTimeOptions: Intl.DateTimeFormatOptions = { dateStyle: "medium", timeStyle: "short" };
const pluralRulesCache = new Map<string, Intl.PluralRules>();
const dateTimeFormatCache = new Map<string, Intl.DateTimeFormat>();
const numberFormatCache = new Map<string, Intl.NumberFormat>();

function formatCacheKey(resolvedLocale: string, options?: object): string {
  if (!options) return resolvedLocale;
  const parts = Object.entries(options as Record<string, unknown>)
    .filter((entry) => entry[1] !== undefined)
    .sort(([left], [right]) => left.localeCompare(right))
    .map(([key, value]) => `${key}=${String(value)}`);
  return parts.length === 0 ? resolvedLocale : `${resolvedLocale}:${parts.join("&")}`;
}

function cachedFormatter<T>(cache: Map<string, T>, key: string, create: () => T): T {
  let cached = cache.get(key);
  if (!cached) {
    cached = create();
    cache.set(key, cached);
  }
  return cached;
}

/** 当前语言同步读取；切换语言先等待完整目录，避免半页新语言和动态错误键缺失。 */
export function prepareLocale(locale: ConsoleLocale): Promise<void> {
  if (catalogs.has(locale)) return Promise.resolve();
  const existing = pending.get(locale);
  if (existing) return existing;
  const request = loadLocaleCatalog(locale).then(catalog => {
    if (!Array.isArray(catalog) || catalog.length !== Object.keys(keyIndex).length || !catalog.every(validTemplate)) throw new Error(`Incomplete translation catalog: ${locale}`);
    catalogs.set(locale, catalog);
  });
  pending.set(locale, request);
  void request.finally(() => pending.delete(locale)).catch(() => undefined);
  return request;
}

function validTemplate(value: unknown): value is MessageTemplate {
  if (typeof value === "string") return value.length > 0;
  return typeof value === "object" && value !== null && "one" in value && "other" in value
    && typeof value.one === "string" && value.one.length > 0 && typeof value.other === "string" && value.other.length > 0;
}

export function isLocaleReady(locale: ConsoleLocale): boolean { return catalogs.has(locale); }
export function readInitialLanguage(): ConsoleLocale {
  return readBrowserStorage("localStorage", "fusion-language") === "en" ? "en" : "zh-CN";
}
/** 跨标签偏好可能先于目标目录到达；全局错误反馈沿用已准备好的语言。 */
export function readReadyLanguage(): ConsoleLocale {
  const language = readInitialLanguage();
  if (isLocaleReady(language)) return language;
  if (isLocaleReady("zh-CN")) return "zh-CN";
  return isLocaleReady("en") ? "en" : "zh-CN";
}
export const fallbackTranslator: Translator = (key, values) => translate(readReadyLanguage(), key, values);

// 在消费者求值前准备所选语言，独立原型入口也遵守同一同步 translate 合同。
export const initialLanguage = readInitialLanguage();
await prepareLocale(initialLanguage);

function messageTemplate(locale: ConsoleLocale, template: MessageTemplate, values: MessageValues): string {
  if (typeof template === "string") return template;
  const count = typeof values.count === "number" ? values.count : 0;
  const resolvedLocale = localeFor(locale);
  const rules = cachedFormatter(pluralRulesCache, resolvedLocale, () => new Intl.PluralRules(resolvedLocale));
  return rules.select(count) === "one" ? template.one : template.other;
}

/** 同步翻译。当前语言在入口处已就绪；生产外置目录模式下默认中文纯函数安全回退到已就绪语言。 */
export function translate(locale: ConsoleLocale, key: MessageKey, values: MessageValues = {}): string {
  const catalog = catalogs.get(locale) ?? (defaultCatalog === null ? catalogs.get(readReadyLanguage()) : undefined);
  if (!catalog) throw new Error(`Translation catalog is not loaded: ${locale}`);
  const message = catalog[keyIndex[key]];
  if (!message) throw new Error(`Unknown translation key: ${key}`);
  const template = messageTemplate(locale, message, values);
  if (!template.includes("{{")) return template;
  return template.replace(/\{\{(\w+)\}\}/g, (_match, name: string) => {
    const value = values[name];
    return typeof value === "number" ? formatNumber(locale, value) : value ?? `{{${name}}}`;
  });
}

export function localeFor(language: ConsoleLocale): string {
  return language === "en" ? "en-US" : "zh-CN";
}

export function formatDateTime(language: ConsoleLocale, value: string | number | Date, options?: Intl.DateTimeFormatOptions): string {
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return "—";
  const resolvedLocale = localeFor(language);
  const resolvedOptions = options ?? defaultDateTimeOptions;
  const formatter = cachedFormatter(
    dateTimeFormatCache,
    formatCacheKey(resolvedLocale, resolvedOptions),
    () => new Intl.DateTimeFormat(resolvedLocale, resolvedOptions),
  );
  return formatter.format(date);
}

export function formatNumber(language: ConsoleLocale, value: number, options?: Intl.NumberFormatOptions): string {
  if (!Number.isFinite(value)) return "—";
  const resolvedLocale = localeFor(language);
  const formatter = cachedFormatter(
    numberFormatCache,
    formatCacheKey(resolvedLocale, options),
    () => new Intl.NumberFormat(resolvedLocale, options),
  );
  return formatter.format(value);
}
