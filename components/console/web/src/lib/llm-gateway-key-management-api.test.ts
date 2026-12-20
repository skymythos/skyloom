import { afterEach, expect, it, vi } from "vitest";
import { getKeyManagement, saveKeyManagement } from "./llm-gateway-key-management-api";
afterEach(() => vi.unstubAllGlobals());
it("管理调用使用 same-origin 与标准错误", async () => {
  const fetcher = vi.fn().mockResolvedValueOnce(new Response(JSON.stringify({ code: "ok", info: "", data: { gatewayId: "a" } }))).mockResolvedValueOnce(new Response(JSON.stringify({ code: "permission.denied", info: "denied", data: null }), { status: 403 }));
  vi.stubGlobal("fetch", fetcher);
  expect(await getKeyManagement("a b")).toEqual({ gatewayId: "a" });
  expect(fetcher.mock.calls[0][0]).toContain("gatewayId=a+b");
  expect(fetcher.mock.calls[0][1].credentials).toBe("same-origin");
  await expect(saveKeyManagement({ gatewayId: "a", enabled: false, expectedRevision: 1 })).rejects.toMatchObject({ status: 403, code: "permission.denied" });
});
