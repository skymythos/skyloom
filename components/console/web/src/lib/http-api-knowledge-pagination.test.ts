// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { getKnowledgeBaseMetadata, getManagedKnowledgeBase, listAccessibleKnowledgeBases, listWorkspaceKnowledgeBases, listKnowledgeDocuments, listKnowledgeFolders, listKnowledgeDocumentHistory } from "./http-api";
afterEach(() => vi.unstubAllGlobals());
it("知识库基本信息显式跳过全库索引核验，统计请求保留默认核验语义", async () => {
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.pathname).toBe("/api/v1/knowledge-base/get");
    expect(url.searchParams.get("knowledgeBaseId")).toBe("base-a");
    return { ok: true, json: async () => ({ code: "ok", data: { knowledgeBase: { id: "base-a" }, canManage: true } }) };
  });
  vi.stubGlobal("fetch", fetch);
  await getKnowledgeBaseMetadata("base-a");
  expect(new URL(fetch.mock.calls[0][0], "http://console.test").searchParams.get("includeIndexProgress")).toBe("false");
  await getManagedKnowledgeBase("base-a");
  expect(new URL(fetch.mock.calls[1][0], "http://console.test").searchParams.has("includeIndexProgress")).toBe(false);
});
it.each([
  { path: "list-workspace", workspaceId: "workspace-a", list: () => listWorkspaceKnowledgeBases("workspace-a") },
  { path: "list-accessible", workspaceId: "workspace-a", list: () => listAccessibleKnowledgeBases("workspace-a") },
  { path: "list-accessible", workspaceId: null, list: () => listAccessibleKnowledgeBases() },
])("知识库 $path 保留工作区参数并读取超过20项的全部分页 ($workspaceId)", async ({ path, workspaceId, list }) => {
  const items = Array.from({ length: 161 }, (_, i) => ({ id: `base-${i}`, name: `知识库 ${i}` }));
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.pathname).toBe(`/api/v1/knowledge-base/${path}`);
    expect(url.searchParams.get("workspaceId")).toBe(workspaceId);
    const size = Number(url.searchParams.get("size") || 20), page = Number(url.searchParams.get("page") || 1);
    return { ok: true, json: async () => ({ code: "ok", data: items.slice((page - 1) * size, page * size), total: items.length }) };
  });
  vi.stubGlobal("fetch", fetch);
  await expect(list()).resolves.toEqual(items);
  expect(fetch).toHaveBeenCalledTimes(2);
});
it("知识库后页失败时拒绝部分目录", async () => {
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.searchParams.get("workspaceId")).toBe("workspace-a");
    if (url.searchParams.get("page") === "1") return { ok: true, json: async () => ({ code: "ok", data: Array.from({ length: 100 }, (_, i) => ({ id: `base-${i}` })), total: 101 }) };
    return { ok: false, status: 503, json: async () => ({ code: "knowledge.unavailable", info: "Unavailable", data: {} }) };
  });
  vi.stubGlobal("fetch", fetch);
  await expect(listAccessibleKnowledgeBases("workspace-a")).rejects.toMatchObject({ status: 503 });
});
it.each([listKnowledgeDocuments, listKnowledgeFolders])("知识目录读取全部分页，保留超过默认20条的数据", async (list) => {
  const items = Array.from({ length: 161 }, (_, i) => ({ id: `item-${i}` }));
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.searchParams.get("knowledgeBaseId")).toBe("base-a");
    const size = Number(url.searchParams.get("size") || 20), page = Number(url.searchParams.get("page") || 1);
    return { ok: true, json: async () => ({ code: "ok", data: items.slice((page - 1) * size, page * size), total: items.length }) };
  });
  vi.stubGlobal("fetch", fetch);
  await expect(list("base-a")).resolves.toEqual(items);
  expect(fetch).toHaveBeenCalledTimes(2);
});
it("知识版本后页失败时不返回误导的部分历史", async () => {
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.searchParams.get("documentId")).toBe("doc-a");
    if (Number(url.searchParams.get("page") || 1) === 1) return { ok: true, json: async () => ({ code: "ok", data: Array.from({ length: 100 }, (_, i) => ({ id: `revision-${i}` })), total: 101 }) };
    return { ok: false, status: 503, json: async () => ({ code: "knowledge.unavailable", info: "Unavailable", data: {} }) };
  });
  vi.stubGlobal("fetch", fetch);
  await expect(listKnowledgeDocumentHistory("base-a", "doc-a")).rejects.toMatchObject({ status: 503 });
});
