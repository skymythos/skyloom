import { afterEach, expect, it, vi } from "vitest";
import { marketplaceDefinitionMaxBytes, readMarketplaceDefinitionURL } from "./marketplace-definition-source";

afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); });
it("读取 HTTPS 定义不携带凭据，并保留分块 UTF-8 内容", async () => {
  const bytes = new TextEncoder().encode("用途：代码审查");
  const fetcher = vi.fn().mockResolvedValue(new Response(new ReadableStream({ start(controller) { controller.enqueue(bytes.slice(0, 2)); controller.enqueue(bytes.slice(2)); controller.close(); } })));
  vi.stubGlobal("fetch", fetcher);
  expect(await readMarketplaceDefinitionURL("https://example.invalid/node.yaml")).toBe("用途：代码审查");
  expect(fetcher).toHaveBeenCalledWith("https://example.invalid/node.yaml", expect.objectContaining({ credentials: "omit", redirect: "error", referrerPolicy: "no-referrer", signal: expect.any(AbortSignal) }));
});
it.each(["http://example.invalid/a", "https://user:secret@example.invalid/a", "https://example.invalid/a#b", "not a url"])("无效来源 %s 不发请求", async url => {
  const fetcher = vi.fn(); vi.stubGlobal("fetch", fetcher);
  await expect(readMarketplaceDefinitionURL(url)).rejects.toThrow();
  expect(fetcher).not.toHaveBeenCalled();
});
it("服务端错误与 CORS 失败不伪装成定义内容", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(new Response("oops", { status: 403 })).mockRejectedValueOnce(new TypeError("Failed to fetch")));
  await expect(readMarketplaceDefinitionURL("https://example.invalid/a")).rejects.toMatchObject({ messageKey: "catalog.marketplaceDefinitionSource.unableToLoadTheDefinitionHttpYouCanImport", values: { value0: 403 } });
  await expect(readMarketplaceDefinitionURL("https://example.invalid/a")).rejects.toMatchObject({ messageKey: "catalog.marketplaceDefinitionSource.unableToLoadTheDefinitionUrlCheckCrossOrigin" });
});
it("响应未声明长度时仍拒绝超过 2 MB 的内容", async () => {
  const cancel = vi.fn();
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(new ReadableStream({ start(controller) { controller.enqueue(new Uint8Array(marketplaceDefinitionMaxBytes + 1)); }, cancel }))));
  await expect(readMarketplaceDefinitionURL("https://example.invalid/a")).rejects.toMatchObject({ messageKey: "catalog.marketplaceDefinitionSource.definitionFilesMustNotExceed2Mb" });
  expect(cancel).toHaveBeenCalledOnce();
});
