// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { listWorkNodeDefinitions } from "./http-api";

const success = (data: unknown[], total: number) => ({ ok: true, json: async () => ({ code: "ok", info: "", data, total }) });
afterEach(() => vi.unstubAllGlobals());

it("WorkNode 目录显式分页并合并后页，引用解析不遗漏首屏以外的节点", async () => {
  const nodes = Array.from({ length: 101 }, (_, index) => ({ name: `node-${index + 1}`, releases: [], tags: {}, tagRevision: 0 }));
  const fetchMock = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.pathname).toBe("/api/v1/worknode/list");
    expect(url.searchParams.get("workspaceId")).toBe("workspace");
    expect(url.searchParams.get("size")).toBe("100");
    const page = Number(url.searchParams.get("page"));
    return success(nodes.slice((page - 1) * 100, page * 100), nodes.length);
  });
  vi.stubGlobal("fetch", fetchMock);
  await expect(listWorkNodeDefinitions("workspace")).resolves.toEqual(nodes);
  expect(fetchMock).toHaveBeenCalledTimes(2);
});

it("WorkNode 目录后页失败时拒绝部分结果，允许调用方显示错误并重试", async () => {
  const fetchMock = vi.fn(async (input: string) => {
    const page = Number(new URL(input, "http://console.test").searchParams.get("page"));
    return page === 1 ? success(Array.from({ length: 100 }, (_, index) => ({ name: `node-${index}` })), 101)
      : { ok: false, status: 503, json: async () => ({ code: "unavailable", info: "Unavailable", data: null }) };
  });
  vi.stubGlobal("fetch", fetchMock);
  await expect(listWorkNodeDefinitions("workspace")).rejects.toMatchObject({ status: 503 });
  expect(fetchMock).toHaveBeenCalledTimes(2);
});
