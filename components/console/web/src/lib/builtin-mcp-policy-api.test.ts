import { afterEach, describe, expect, it, vi } from "vitest";
import { listBuiltinMCPPolicies, saveBuiltinMCPPolicy } from "./builtin-mcp-policy-api";
afterEach(() => vi.unstubAllGlobals());
describe("内置 MCP 企业策略传输", () => {
  it("读取独立管理目录，不混入 workspace 或发布 scope", async () => {
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", data: { items: [] } })));
    vi.stubGlobal("fetch", fetch);
    expect(await listBuiltinMCPPolicies()).toEqual([]);
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/marketplace/builtin-mcp-policy-list");
    expect(fetch.mock.calls[0][1]).toMatchObject({ method: "GET", credentials: "same-origin" });
  });
  it.each([null, []])("保存完整保留工具范围 %s、CAS 与幂等键", async allowedTools => {
    const input = { assetId: "asset", enabled: true, allowedTools, expectedRevision: 3 };
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", data: { ...input, revision: 4 } })));
    vi.stubGlobal("fetch", fetch);
    expect(await saveBuiltinMCPPolicy(input)).toMatchObject({ revision: 4 });
    const options = fetch.mock.calls[0][1];
    expect(JSON.parse(options.body)).toEqual(input);
    expect(options.headers.get("Idempotency-Key")).toBeTruthy();
    expect(options.credentials).toBe("same-origin");
  });
  it("服务器拒绝授权时保持失败", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "forbidden", info: "access denied" }), { status: 403 })));
    await expect(listBuiltinMCPPolicies()).rejects.toMatchObject({ status: 403 });
  });
});
