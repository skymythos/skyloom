import { afterEach, expect, it, vi } from "vitest";
import { httpClient } from "./client";
import { ApiClientError, isResourceAccessError } from "./errors";
import { HTTPClientError } from "../lib/http-error";
import { formatConsoleError } from "../lib/i18n-errors";
import { describeError } from "../lib/query-feedback";

afterEach(() => vi.unstubAllGlobals());

it("keeps server diagnostics and codes while the UI follows the selected language", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "workspace_access.last_admin", info: "必须保留管理员", data: { revision: 4 } }), { status: 409 })));
  const error = await httpClient("/api/v1/example", { method: "GET" }).catch(error => error);
  expect(error).toBeInstanceOf(ApiClientError);
  expect(error).toMatchObject({ status: 409, code: "workspace_access.last_admin", message: "必须保留管理员", data: { revision: 4 } });
  expect(formatConsoleError("en", error)).toContain("Assign another administrator first");
  expect(formatConsoleError("zh-CN", error)).toContain("指定其他管理员");
});

it.each([401, 403, 503])("keeps HTTP %d when a proxy returns non-JSON content", async status => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("upstream diagnostic", { status })));
  const error = await httpClient("/api/v1/example", { method: "GET" }).catch(error => error);
  expect(error).toMatchObject({ status, code: `http.${status}`, cause: expect.any(SyntaxError) });
  expect(formatConsoleError("en", error)).not.toContain("upstream diagnostic");
});

it.each(["not-json", "null", "{}"])("classifies malformed successful response %s without losing its cause", async body => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(body)));
  const error = await httpClient("/api/v1/example", { method: "GET" }).catch(error => error);
  expect(error).toMatchObject({ status: 200, code: "response.invalid", cause: expect.any(Error) });
  expect(formatConsoleError("en", error)).toBe("The service returned an invalid response. Try again later.");
});

it("carries the X-Trace-Id response header like HTTPClientError", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "flow.unavailable", info: "down", data: null }), { status: 503, headers: { "X-Trace-Id": "trace-orval" } })));
  const error = await httpClient("/api/v1/example", { method: "GET" }).catch(error => error);
  expect(error).toBeInstanceOf(ApiClientError);
  expect(error).toMatchObject({ traceId: "trace-orval" });
  expect(describeError(error).traceId).toBe("trace-orval");
});

it("keeps the envelope traceId first and the header when the body is not JSON", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "x.failed", info: "x", data: { traceId: "trace-body" } }), { status: 500, headers: { "X-Trace-Id": "trace-header" } })));
  const enveloped = await httpClient("/api/v1/example", { method: "GET" }).catch(error => error);
  expect(describeError(enveloped).traceId).toBe("trace-body");
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("bad gateway", { status: 502, headers: { "X-Trace-Id": "trace-proxy" } })));
  const proxied = await httpClient("/api/v1/example", { method: "GET" }).catch(error => error);
  expect(proxied).toMatchObject({ status: 502, traceId: "trace-proxy" });
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "x.failed", info: "x", data: null }), { status: 500 })));
  const plain: unknown = await httpClient("/api/v1/example", { method: "GET" }).catch(error => error);
  expect(plain).toBeInstanceOf(ApiClientError);
  expect((plain as ApiClientError).traceId).toBeUndefined();
});

it.each([null, [], true, {}, { code: 1 }, { code: "ok" }, { code: "ok", data: [], info: {} }, { code: "ok", data: [], total: -1 }, { code: "ok", data: [], nextCursor: 1 }])("拒绝畸形信封 %j，防止进入渲染和分页", async body => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { headers: { "X-Trace-Id": "invalid-envelope" } })));
  await expect(httpClient("/api/v1/example", { method: "GET" })).rejects.toMatchObject({ code: "response.invalid", traceId: "invalid-envelope", cause: expect.any(TypeError) });
});

it("preserves cancellation during body decoding", async () => {
  const error = new DOMException("Canceled", "AbortError");
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ json: () => Promise.reject(error) }));
  await expect(httpClient("/api/v1/example", { method: "GET" })).rejects.toBe(error);
});

it("unifies HTTPClientError and ApiClientError for instanceof and isResourceAccessError", () => {
  const legacy = new HTTPClientError(401, "auth.unauthorized", "expired");
  const orval = new ApiClientError(403, "workspace.forbidden", "denied", null);
  expect(legacy).toBeInstanceOf(ApiClientError);
  expect(orval).toBeInstanceOf(HTTPClientError);
  expect(isResourceAccessError(legacy)).toBe(true);
  expect(isResourceAccessError(orval)).toBe(true);
});

it("auto-injects Idempotency-Key on idempotent POSTs, preserves explicit keys, and skips GET/query POSTs", async () => {
  const fetchMock = vi.fn().mockImplementation(async () => new Response(JSON.stringify({ code: "ok", info: "", data: {} })));
  vi.stubGlobal("fetch", fetchMock);

  await httpClient("/api/v1/tracker-connectors/credential-set", { method: "POST", body: "{}" });
  const autoHeaders = fetchMock.mock.calls[0]?.[1]?.headers as Headers;
  expect(autoHeaders.get("Idempotency-Key")).toBeTruthy();

  await httpClient("/api/v1/tracker-connectors/credential-set", { method: "POST", headers: { "Idempotency-Key": "explicit-key" }, body: "{}" });
  const explicitHeaders = fetchMock.mock.calls[1]?.[1]?.headers as Headers;
  expect(explicitHeaders.get("Idempotency-Key")).toBe("explicit-key");

  await httpClient("/api/v1/knowledge-base/search", { method: "POST", body: "{}" });
  const queryPostHeaders = fetchMock.mock.calls[2]?.[1]?.headers as Headers;
  expect(queryPostHeaders.has("Idempotency-Key")).toBe(false);

  await httpClient("/api/v1/tracker-connectors/available", { method: "GET" });
  const getHeaders = fetchMock.mock.calls[3]?.[1]?.headers as Headers;
  expect(getHeaders.has("Idempotency-Key")).toBe(false);
});

it("skips X-Fusion-Machine-ID on assistant_chat requests while attaching it on normal chat requests", async () => {
  const fetchMock = vi.fn().mockImplementation(async () => new Response(JSON.stringify({ code: "ok", info: "", data: {} })));
  vi.stubGlobal("fetch", fetchMock);
  vi.stubGlobal("window", { location: { search: "?environment=machine:mac-1" } });

  await httpClient("/api/v1/chat/conversations?conversationType=assistant_chat", { method: "GET" });
  expect((fetchMock.mock.calls[0]?.[1]?.headers as Headers).has("X-Fusion-Machine-ID")).toBe(false);

  await httpClient("/api/v1/chat/send", { method: "POST", body: JSON.stringify({ conversationType: "assistant_chat" }) });
  expect((fetchMock.mock.calls[1]?.[1]?.headers as Headers).has("X-Fusion-Machine-ID")).toBe(false);

  await httpClient("/api/v1/chat/send", { method: "POST", body: JSON.stringify({ conversationType: "workspace_chat" }) });
  expect((fetchMock.mock.calls[2]?.[1]?.headers as Headers).get("X-Fusion-Machine-ID")).toBe("mac-1");
});
