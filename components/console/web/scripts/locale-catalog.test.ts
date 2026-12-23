import { resolve } from "node:path";
import { runInNewContext } from "node:vm";
import { expect, it, vi } from "vitest";
import { readCatalog, localeCatalog } from "./locale-catalog";
import { messages } from "../src/lib/i18n/catalog-source";

it("静态构建投影与权威目录完全一致，保留动态键与复数模板", () => {
  const catalog = readCatalog(resolve("src/lib/i18n/catalog-source.ts"));
  expect(catalog).toEqual(messages);
});

it("生产构建将双语目录外置为独立 JSON，模块内仅保留索引并优先消费预取请求", async () => {
  const plugin = localeCatalog();
  (plugin.configResolved as Function)({ root: process.cwd(), command: "build" });
  const load = plugin.load as Function;
  const assets: { source: string; name: string }[] = [];
  const base = await load.call(
    { addWatchFile() {}, emitFile(asset: { source: string; name: string }) { assets.push(asset); return `ref_${assets.length}`; } },
    "\0virtual:console-i18n",
  ) as string;
  expect(base).toContain("export const keyIndex=");
  expect(base).toContain("export const defaultCatalog=null");
  expect(base).not.toContain(JSON.stringify(messages["language.loadFailed"].en));
  expect(base).not.toContain(JSON.stringify(messages["language.loadFailed"]["zh-CN"]));
  expect(base).toContain("response.ok");

  const zhAsset = assets.find((item) => item.name === "console-locale-zh-CN.json");
  const enAsset = assets.find((item) => item.name === "console-locale-en.json");
  expect(zhAsset).toBeTruthy();
  expect(enAsset).toBeTruthy();
  expect(zhAsset!.source).not.toContain("language.loadFailed");
  expect(enAsset!.source).not.toContain("language.loadFailed");
  expect(JSON.parse(zhAsset!.source)).toEqual(Object.values(messages).map(message => message["zh-CN"]));
  expect(JSON.parse(enAsset!.source)).toEqual(Object.values(messages).map(message => message.en));

  const chinese = Object.values(messages).map(message => message["zh-CN"]);
  const english = Object.values(messages).map(message => message.en);
  const fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => english });
  const prefetchedResponse = { ok: true, json: async () => chinese };
  const store: Record<string, Promise<unknown>> = { "zh-CN": Promise.resolve(prefetchedResponse) };
  const runnable = base
    .replace("import.meta.ROLLUP_FILE_URL_ref_1", JSON.stringify("/assets/console-locale-zh-CN-hash.json"))
    .replace("import.meta.ROLLUP_FILE_URL_ref_2", JSON.stringify("/assets/console-locale-en-hash.json"))
    .replaceAll("export const ", "const ");
  const runtime = runInNewContext(`${runnable};({keyIndex,defaultCatalog,loadLocaleCatalog})`, {
    fetch,
    globalThis: { __FUSION_LOCALE_FETCH__: store },
  });
  expect(runtime.defaultCatalog).toBeNull();
  expect(await runtime.loadLocaleCatalog("zh-CN")).toEqual(chinese);
  expect(fetch).not.toHaveBeenCalled();
  expect(store["zh-CN"]).toBeUndefined();
  expect(await runtime.loadLocaleCatalog("en")).toEqual(english);
  expect(fetch).toHaveBeenCalledWith("/assets/console-locale-en-hash.json", { credentials: "same-origin" });

  const hook = plugin.transformIndexHtml as { handler: (html: string, ctx: unknown) => string };
  const html = hook.handler("<html>\n  <head>\n  </head>\n</html>", {
    bundle: {
      zh: { type: "asset", fileName: "assets/console-locale-zh-CN-hash.json" },
      en: { type: "asset", fileName: "assets/console-locale-en-hash.json" },
    },
  });
  expect(html).toContain("__FUSION_LOCALE_FETCH__");
  expect(html).toContain("/assets/console-locale-zh-CN-hash.json");
  expect(html).toContain("/assets/console-locale-en-hash.json");
});

it("生成模块冷初始化后保留完整同步索引和中文，英语仍仅在显式加载时请求", async () => {
  const plugin = localeCatalog();
  (plugin.configResolved as Function)({ root: process.cwd(), command: "serve" });
  const source = (plugin.load as Function).call({ addWatchFile() {} }, "\0virtual:console-i18n") as string;
  const english = Object.values(messages).map(message => message.en);
  const fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => english });
  const runtime = runInNewContext(`${source.replaceAll("export const ", "const ")};({keyIndex,defaultCatalog,loadLocaleCatalog})`, { fetch });
  const keys = Object.keys(messages);
  expect(Object.entries(runtime.keyIndex)).toEqual(keys.map((key, index) => [key, index]));
  expect(runtime.defaultCatalog).toEqual(Object.values(messages).map(message => message["zh-CN"]));
  expect(fetch).not.toHaveBeenCalled();
  expect(await runtime.loadLocaleCatalog("zh-CN")).toBe(runtime.defaultCatalog);
  expect(fetch).not.toHaveBeenCalled();
  expect(await runtime.loadLocaleCatalog("en")).toEqual(english);
  expect(fetch).toHaveBeenCalledWith("/__fusion_locales/en.json", { credentials: "same-origin" });
});

it("测试虚拟模块一次性预构建双语数组且与权威目录一致", async () => {
  const plugin = localeCatalog();
  (plugin.configResolved as Function)({ root: process.cwd(), command: "serve" });
  const source = (plugin.load as Function).call({ addWatchFile() {} }, "\0virtual:console-test-locales") as string;
  const runtime = runInNewContext(`${source.replaceAll("export const ", "const ")};testCatalogs`);
  expect(runtime["zh-CN"]).toEqual(Object.values(messages).map(message => message["zh-CN"]));
  expect(runtime.en).toEqual(Object.values(messages).map(message => message.en));
});
