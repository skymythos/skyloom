// @vitest-environment jsdom

import { afterEach, expect, it, vi } from "vitest";
import { discoverLLMGatewayModels, HTTPClientError } from "./http-api";
import { describeError } from "./query-feedback";

it.each([null, [], false, { code: 3 }, { code: "ok" }, { code: "ok", data: [], total: "10" }, { code: "ok", data: [], info: { reason: "failed" } }])("旧传输入口拒绝畸形信封 %j 并保留诊断编号", async body => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { headers: { "X-Trace-Id": "invalid-envelope" } })));
  const error = await failure();
  expect(error).toBeInstanceOf(HTTPClientError);
  expect(error).toMatchObject({ status: 200, code: "response.invalid", traceId: "invalid-envelope", cause: expect.any(TypeError) });
});

afterEach(() => vi.unstubAllGlobals());

async function failure() {
  return discoverLLMGatewayModels({ baseUrl: "https://gateway.example" }).then(() => undefined, (error: unknown) => error);
}

it("失败响应把 X-Trace-Id 响应头带进 HTTPClientError", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => ({
    ok: false, status: 503, headers: new Headers({ "X-Trace-Id": "trace-header" }),
    json: async () => ({ code: "gateway.unavailable", info: "down", data: null }),
  })));
  const error = await failure();
  expect(error).toBeInstanceOf(HTTPClientError);
  expect((error as HTTPClientError).traceId).toBe("trace-header");
  expect(describeError(error).traceId).toBe("trace-header");
});

it("信封里的 data.traceId 仍可读取，响应头缺失时不报错", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => ({
    ok: false, status: 500,
    json: async () => ({ code: "internal.failed", info: "x", data: { traceId: "trace-body" } }),
  })));
  const error = await failure() as HTTPClientError;
  expect(error.traceId).toBeUndefined();
  expect(describeError(error).traceId).toBe("trace-body");
});

it("响应体不是 JSON 时也带上响应头编号", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => ({
    ok: false, status: 502, headers: new Headers({ "X-Trace-Id": "trace-proxy" }),
    json: async () => { throw new SyntaxError("bad json"); },
  })));
  expect(((await failure()) as HTTPClientError).traceId).toBe("trace-proxy");
});
