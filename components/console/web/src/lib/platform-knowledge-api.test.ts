import { afterEach, expect, it, vi } from "vitest";
import {
  getPlatformKnowledgeArticle,
  listPlatformKnowledgeBases,
} from "./platform-knowledge-api";
afterEach(() => vi.unstubAllGlobals());
it("平台列表保留服务端总数和完整查询快照，并允许取消读取", async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValue(
      new Response(
        JSON.stringify({ code: "ok", info: "", data: [], total: 31 }),
      ),
    );
  vi.stubGlobal("fetch", fetcher);
  const controller = new AbortController();
  const result = await listPlatformKnowledgeBases(
    {
      q: "知识 & 使用",
      workspaceId: "workspace",
      scope: "public",
      sort: "bytes",
      page: 2,
      size: 5,
    },
    controller.signal,
  );
  expect(result.total).toBe(31);
  const [url, init] = fetcher.mock.calls[0];
  expect(new URL(url, "http://localhost").searchParams.get("q")).toBe(
    "知识 & 使用",
  );
  expect(init.signal).toBe(controller.signal);
  expect(init.credentials).toBe("same-origin");
});
it("文章路径编码资源身份并保留平台拒绝访问错误", async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValue(
      new Response(
        JSON.stringify({
          code: "identity.forbidden",
          info: "Access denied",
          data: null,
        }),
        { status: 403 },
      ),
    );
  vi.stubGlobal("fetch", fetcher);
  await expect(
    getPlatformKnowledgeArticle("base/a", "doc?x=1"),
  ).rejects.toMatchObject({ status: 403, code: "identity.forbidden" });
  const url = new URL(fetcher.mock.calls[0][0], "http://localhost");
  expect(url.searchParams.get("knowledgeBaseId")).toBe("base/a");
  expect(url.searchParams.get("documentId")).toBe("doc?x=1");
});
