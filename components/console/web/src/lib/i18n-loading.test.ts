// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { messages } from "./i18n/catalog-source";

const keys = Object.keys(messages) as (keyof typeof messages)[];
const keyIndex = Object.fromEntries(keys.map((key, index) => [key, index]));
const chinese = keys.map(key => messages[key]["zh-CN"]);
const english = keys.map(key => messages[key].en);

beforeEach(() => { vi.resetModules(); localStorage.clear(); });
afterEach(() => { vi.doUnmock("virtual:console-i18n"); vi.unstubAllGlobals(); localStorage.clear(); });

it("英语冷启动在模块求值前准备英语，默认中文纯函数保持同步有效", async () => {
  localStorage.setItem("fusion-language", "en");
  const load = vi.fn(async () => english);
  vi.doMock("virtual:console-i18n", () => ({ keyIndex, defaultCatalog: chinese, loadLocaleCatalog: load }));
  const runtime = await import("./i18n");
  const { agentConversationAvailability } = await import("./agent-conversation-availability");
  expect(load).toHaveBeenCalledExactlyOnceWith("en");
  expect(runtime.translate("en", "common.save")).toBe(messages["common.save"].en);
  expect(agentConversationAvailability({ code: "chat.not_found" })?.title).toBe(messages["chat.agentConversationAvailability.notFound"]["zh-CN"]);
  const { formatConsoleError, LocalizedError } = await import("./i18n-errors");
  expect(formatConsoleError("en", new LocalizedError("errors.forbidden"))).toBe(messages["errors.forbidden"].en);
});

it("中文冷启动不请求英语；跨标签英语偏好尚未载入时错误反馈可同步使用中文", async () => {
  const load = vi.fn(async () => english);
  vi.doMock("virtual:console-i18n", () => ({ keyIndex, defaultCatalog: chinese, loadLocaleCatalog: load }));
  const runtime = await import("./i18n");
  expect(load).not.toHaveBeenCalled();
  localStorage.setItem("fusion-language", "en");
  expect(runtime.readReadyLanguage()).toBe("zh-CN");
  expect(runtime.translate("zh-CN", "common.retry")).toBe(messages["common.retry"]["zh-CN"]);
  await runtime.prepareLocale("en");
  expect(runtime.readReadyLanguage()).toBe("en");
});

it("合并同时的语言加载，失败清除请求并允许重试", async () => {
  const load = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(english);
  vi.doMock("virtual:console-i18n", () => ({ keyIndex, defaultCatalog: chinese, loadLocaleCatalog: load }));
  const runtime = await import("./i18n");
  const one = runtime.prepareLocale("en"), two = runtime.prepareLocale("en");
  expect(one).toBe(two);
  await expect(one).rejects.toThrow("offline");
  expect(runtime.isLocaleReady("en")).toBe(false);
  await runtime.prepareLocale("en");
  expect(load).toHaveBeenCalledTimes(2);
  expect(runtime.translate("en", "common.retry")).toBe(messages["common.retry"].en);
});

it("真实fetch加载器拒绝HTTP错误、损坏JSON及不完整目录，成功重试才发布英语", async () => {
  vi.doUnmock("virtual:console-i18n");
  const fetch = vi.fn()
    .mockResolvedValueOnce({ ok: false, json: async () => english })
    .mockResolvedValueOnce({ ok: true, json: async () => { throw new SyntaxError("invalid JSON"); } })
    .mockResolvedValueOnce({ ok: true, json: async () => ["partial"] })
    .mockResolvedValueOnce({ ok: true, json: async () => english });
  vi.stubGlobal("fetch", fetch);
  const runtime = await import("./i18n");
  await expect(runtime.prepareLocale("en")).rejects.toThrow("language_catalog_unavailable");
  await expect(runtime.prepareLocale("en")).rejects.toThrow("invalid JSON");
  await expect(runtime.prepareLocale("en")).rejects.toThrow("Incomplete translation catalog");
  expect(runtime.isLocaleReady("en")).toBe(false);
  expect(runtime.translate("zh-CN", "common.save")).toBe(messages["common.save"]["zh-CN"]);
  await runtime.prepareLocale("en");
  expect(runtime.translate("en", "common.save")).toBe(messages["common.save"].en);
  expect(fetch).toHaveBeenCalledTimes(4);
});

it("复用相同语言与选项的 Intl 格式化器并保持无占位符/复数翻译语义一致", async () => {
  const RealIntl = globalThis.Intl;
  const pluralCalls: unknown[] = [];
  const dateCalls: unknown[] = [];
  const numberCalls: unknown[] = [];
  class SpyPluralRules extends RealIntl.PluralRules {
    constructor(locales?: Intl.LocalesArgument, options?: Intl.PluralRulesOptions) {
      super(locales, options);
      pluralCalls.push([locales, options]);
    }
  }
  class SpyDateTimeFormat extends RealIntl.DateTimeFormat {
    constructor(locales?: Intl.LocalesArgument, options?: Intl.DateTimeFormatOptions) {
      super(locales, options);
      dateCalls.push([locales, options]);
    }
  }
  class SpyNumberFormat extends RealIntl.NumberFormat {
    constructor(locales?: Intl.LocalesArgument, options?: Intl.NumberFormatOptions) {
      super(locales, options);
      numberCalls.push([locales, options]);
    }
  }
  vi.stubGlobal("Intl", {
    ...RealIntl,
    PluralRules: SpyPluralRules,
    DateTimeFormat: SpyDateTimeFormat,
    NumberFormat: SpyNumberFormat,
  });

  vi.doMock("virtual:console-i18n", () => ({ keyIndex, defaultCatalog: chinese, loadLocaleCatalog: vi.fn(async () => english) }));
  const runtime = await import("./i18n");
  await runtime.prepareLocale("en");

  expect(runtime.translate("zh-CN", "common.save")).toBe(messages["common.save"]["zh-CN"]);
  expect(runtime.translate("en", "knowledge.count", { count: 1 })).toBe("1 knowledge base");
  expect(runtime.translate("en", "knowledge.count", { count: 1200 })).toBe("1,200 knowledge bases");
  expect(pluralCalls).toHaveLength(1);

  expect(runtime.formatDateTime("zh-CN", "invalid-date")).toBe("—");
  const firstDate = runtime.formatDateTime("zh-CN", "2026-11-15T10:00:00Z");
  const secondDate = runtime.formatDateTime("zh-CN", "2026-11-15T11:00:00Z", { timeStyle: "short", dateStyle: "medium" });
  expect(firstDate).not.toBe("—");
  expect(secondDate).not.toBe("—");
  expect(dateCalls).toHaveLength(1);

  expect(runtime.formatNumber("en", Number.NaN)).toBe("—");
  expect(runtime.formatNumber("en", 1234)).toBe("1,234");
  expect(runtime.formatNumber("en", 5678)).toBe("5,678");
  expect(numberCalls).toHaveLength(1);

  expect(runtime.formatNumber("en", 0.5, { style: "percent" })).toBe("50%");
  expect(numberCalls).toHaveLength(2);
});

it("生产外置目录模式（defaultCatalog=null）仅按当前语言请求对应目录，并安全回退遗留默认中文调用", async () => {
  localStorage.setItem("fusion-language", "en");
  const load = vi.fn(async (locale: "zh-CN" | "en") => (locale === "en" ? english : chinese));
  vi.doMock("virtual:console-i18n", () => ({ keyIndex, defaultCatalog: null, loadLocaleCatalog: load }));
  const runtime = await import("./i18n");
  expect(load).toHaveBeenCalledExactlyOnceWith("en");
  expect(runtime.readReadyLanguage()).toBe("en");
  expect(runtime.translate("en", "common.save")).toBe(messages["common.save"].en);
  // 生产英语启动未加载中文目录时，纯函数默认 translate("zh-CN") 回退至已就绪英语，避免运行时抛错
  expect(runtime.translate("zh-CN", "common.save")).toBe(messages["common.save"].en);
});
