import { webcrypto } from "node:crypto";
import { afterEach, expect, it, vi } from "vitest";
import { getMaaSAccountStatus, getMaaSPlatformStatus, retryMaaSAccount, selectBuiltinMaaS } from "./maas-integration-api";

const status = { deploymentAvailable: true, selected: true, ready: false, consoleUrl: "https://maas.example.test", gatewayId: "builtin-maas", revision: 1 };
const account = { selected: true, state: "pending", consoleUrl: status.consoleUrl, gatewayId: status.gatewayId };
afterEach(() => vi.unstubAllGlobals());

it.each([
  ["选择内置 MaaS", () => selectBuiltinMaaS(0)],
  ["重试个人凭据", retryMaaSAccount],
] as const)("%s 在没有 randomUUID 的 HTTP 环境仍能发送请求", async (_, action) => {
  vi.stubGlobal("crypto", { getRandomValues: webcrypto.getRandomValues.bind(webcrypto) });
  const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", info: "", data: status })));
  vi.stubGlobal("fetch", fetcher);
  await action();
  expect(fetcher).toHaveBeenCalledOnce();
  const headers = new Headers(fetcher.mock.calls[0][1].headers);
  expect(headers.get("Idempotency-Key")).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
});

it("生成客户端仅发送部署版本和幂等header，不将管理token或个人Key交给浏览器", async () => {
  const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", info: "", data: status })));
  vi.stubGlobal("fetch", fetcher);
  expect(await selectBuiltinMaaS(0)).toEqual(status);
  const [url, init] = fetcher.mock.calls[0];
  expect(url).toBe("/api/v1/platform/maas-select");
  expect(init.method).toBe("POST");
  expect(init.credentials).toBe("same-origin");
  expect(init.body).toBe(JSON.stringify({ expectedRevision: 0 }));
  const headers = new Headers(init.headers);
  expect(headers.get("Idempotency-Key")).toMatch(/^[\da-f-]{36}$/);
  expect(headers.has("X-Platform-Authorization")).toBe(false);
  expect(headers.has("Authorization")).toBe(false);
});

it("本人重试没有userId或密钥body，保留共享客户端错误语义", async () => {
  const fetcher = vi.fn().mockResolvedValueOnce(new Response(JSON.stringify({ code: "ok", info: "", data: account })))
    .mockResolvedValueOnce(new Response(JSON.stringify({ code: "identity.forbidden", info: "Access denied", data: null }), { status: 403 }));
  vi.stubGlobal("fetch", fetcher);
  expect(await retryMaaSAccount()).toEqual(account);
  const [url, init] = fetcher.mock.calls[0];
  expect(url).toBe("/api/v1/account/maas-retry");
  expect(init.body).toBeUndefined();
  expect(new Headers(init.headers).get("Idempotency-Key")).toBeTruthy();
  await expect(getMaaSPlatformStatus()).rejects.toMatchObject({ status: 403, code: "identity.forbidden" });
});

it("读取状态保留AbortSignal，退出或切换身份后可取消读取", async () => {
  const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", info: "", data: account })));
  vi.stubGlobal("fetch", fetcher);
  const controller = new AbortController();
  expect(await getMaaSAccountStatus(controller.signal)).toEqual(account);
  expect(fetcher.mock.calls[0][1].signal).toBe(controller.signal);
});
