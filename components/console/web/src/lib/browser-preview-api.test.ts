import { afterEach, describe, expect, it, vi } from "vitest";
import { browserPreviewAPI, browserPreviewScope, browserPreviewViewURL, type BrowserPreviewStatus } from "./browser-preview-api";

const environment = { id: "environment", ownerId: "owner", generation: 7 };
const base = "/api/v1/browser-preview/environment/view/7/session/";
const state = (extra: Partial<BrowserPreviewStatus> = {}): BrowserPreviewStatus => ({ state: "running", revision: 2, generation: 7, installed: true, downloadedBytes: 0, totalBytes: 0, updatedAt: "2026-11-13T00:00:00Z", sessionId: "session", viewUrl: `${base}vnc.html?autoconnect=true&path=${encodeURIComponent(base.slice(1) + "websockify")}`, ...extra });
const response = (data: unknown, status = 200, code = "ok") => new Response(JSON.stringify({ code, info: "", data }), { status, headers: { "Content-Type": "application/json" } });
afterEach(() => vi.unstubAllGlobals());

describe("浏览器预览API传输与错误", () => {
  it("只请求固定状态入口，命令保留CAS和generation且带同源凭据", async () => {
    const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(response(state())); vi.stubGlobal("fetch", fetch);
    await browserPreviewAPI.status("environment");
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/browser-preview/environment/status");
    expect(fetch.mock.calls[0][1]).toMatchObject({ method: "GET", credentials: "same-origin" });
    const command = { action: "stop" as const, generation: 7, operationId: "stop", expectedRevision: 2, sessionId: "session" };
    fetch.mockResolvedValue(response(state({ state: "stopped", viewUrl: undefined })));
    await browserPreviewAPI.control("environment", command);
    expect(fetch.mock.calls[1][0]).toBe("/api/v1/browser-preview/environment/control");
    expect(JSON.parse(String(fetch.mock.calls[1][1]?.body))).toEqual(command);
  });
  it.each([401, 403, 409, 410, 502])("HTTP %s 转换为可解释错误且不透出服务端详情", async status => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response(null, status, "private_error")));
    await expect(browserPreviewAPI.status("environment")).rejects.toMatchObject({ message: status === 409 ? "browserPreview.changed" : [410, 502].includes(status) ? "browserPreview.unavailable" : "browserPreview.forbidden" });
  });
  it("旧Runner显式返回升级提示", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response(null, 503, "runtime_upgrade_required")));
    await expect(browserPreviewAPI.status("environment")).rejects.toMatchObject({ message: "browserPreview.unsupported" });
  });
  it.each([{ generation: 0 }, { revision: 0 }, { state: "unknown" }, { downloadedBytes: -1 }, { updatedAt: "invalid" }, { sessionId: "" }, { resizeSupported: "yes" }])("拒绝无效状态 %j", async extra => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response(state(extra as unknown as Partial<BrowserPreviewStatus>))));
    await expect(browserPreviewAPI.status("environment")).rejects.toMatchObject({ message: "browserPreview.invalidResponse" });
  });
  it("接受布尔与省略的 resizeSupported 字段", async () => {
    for (const resizeSupported of [undefined, true, false]) {
      vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response(state({ resizeSupported }))));
      const got = await browserPreviewAPI.status("environment");
      expect(got.state).toBe("running");
      expect(got.resizeSupported).toBe(resizeSupported);
    }
  });
  it("拒绝无JSON响应", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("<html>gateway error</html>")));
    await expect(browserPreviewAPI.status("environment")).rejects.toMatchObject({ message: "browserPreview.unavailable" });
  });
  it.each([{ code: "private_error", data: state() }, { code: "ok" }, { code: "ok", data: null }])("拒绝错误成功信封 %j", async envelope => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(envelope), { headers: { "Content-Type": "application/json" } })));
    await expect(browserPreviewAPI.status("environment")).rejects.toThrow();
  });
  it("环境ID只能成为固定API路径的单个编码段", async () => {
    const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(response(state())); vi.stubGlobal("fetch", fetch);
    await browserPreviewAPI.status("other/../environment?target=remote");
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/browser-preview/other%2F..%2Fenvironment%3Ftarget%3Dremote/status");
  });
});
describe("浏览器画面地址边界", () => {
  it("只接受当前环境、代际和session的同源固定客户端与WS路径", () => {
    expect(browserPreviewViewURL(state(), environment, "https://console.test")).toBe(state().viewUrl);
    for (const resize of ["remote", "scale"]) {
      const sized = `${base}vnc.html?autoconnect=true&resize=${resize}&path=${encodeURIComponent(base.slice(1) + "websockify")}`;
      expect(browserPreviewViewURL(state({ viewUrl: sized }), environment, "https://console.test")).toBe(sized);
    }
    const valid = state().viewUrl!;
    for (const viewUrl of ["https://evil.test" + valid, "/api/v1/auth/me", valid.replace("environment/view", "other/view"), valid.replace("/7/", "/8/"), valid.replaceAll("session", "other-session"), valid + "#fragment", valid.replace("websockify", "other"), "javascript:alert(1)", "https://user:secret@console.test" + valid]) {
      expect(browserPreviewViewURL(state({ viewUrl }), environment, "https://console.test")).toBeUndefined();
    }
    expect(browserPreviewViewURL(state({ generation: 8 }), environment, "https://console.test")).toBeUndefined();
    expect(browserPreviewViewURL(state({ state: "stopped" }), environment, "https://console.test")).toBeUndefined();
  });
  it("owner、环境ID及代际均参与缓存作用域", () => {
    const original = browserPreviewScope(environment);
    for (const next of [{ ...environment, ownerId: "other" }, { ...environment, id: "other" }, { ...environment, generation: 8 }]) expect(browserPreviewScope(next)).not.toBe(original);
  });
});
