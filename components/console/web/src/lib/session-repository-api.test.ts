// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { getSessionRepositoryChanges, getSessionRepositoryDiff, listSessionRepositories } from "./http-api";
afterEach(() => vi.unstubAllGlobals());
it("仓库审查使用三个真实 GET 路由并原样编码路径", async () => {
 const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ code: "ok", data: {} }) });
 vi.stubGlobal("fetch", fetchMock);
 await listSessionRepositories("w", "c");
 await getSessionRepositoryChanges("w", "c", "group/my repo");
 await getSessionRepositoryDiff("w", "c", "group/my repo", "src/a & b\n.ts");
 expect(fetchMock.mock.calls.map(([url]) => new URL(url, "http://test").pathname)).toEqual(["/api/v1/chat/session-repositories-list", "/api/v1/chat/session-repository-changes", "/api/v1/chat/session-repository-diff"]);
 const query = new URL(fetchMock.mock.calls[2][0], "http://test").searchParams;
 expect(query.get("workspaceId")).toBe("w"); expect(query.get("conversationId")).toBe("c");
 expect(query.get("repository")).toBe("group/my repo"); expect(query.get("path")).toBe("src/a & b\n.ts");
 for (const [, init] of fetchMock.mock.calls) { expect(init.method).toBe("GET"); expect(init.body).toBeUndefined(); }
});

it("仓库读取绑定显式执行环境，不沿用另一页面的机器", async () => {
 const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ code: "ok", data: {} }) });
 vi.stubGlobal("fetch", fetchMock);
 await listSessionRepositories("w", "c", { kind: "machine", machineId: "machine-1" });
 expect(fetchMock.mock.calls[0][1].headers["X-Fusion-Machine-ID"]).toBe("machine-1");
});
