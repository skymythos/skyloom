// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";
import { getUserGitCredentials, listGitBranches, listGitConnectors, listGitRepositories } from "./http-api";

function success(data: unknown[], total: number) {
  return { ok: true, json: async () => ({ code: "ok", info: "", data, total }) };
}

afterEach(() => vi.unstubAllGlobals());

describe("Git 目录 HTTP 分页", () => {
  it("以显式分页参数读取超过默认 20 条的连接器目录", async () => {
    const connectors = Array.from({ length: 21 }, (_, index) => ({ id: `connector-${index + 1}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      expect(url.searchParams.get("page")).toBe("1");
      expect(url.searchParams.get("size")).toBe("100");
      return success(connectors, connectors.length);
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(listGitConnectors()).resolves.toEqual(connectors);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("合并超过 100 条的仓库目录后页", async () => {
    const repositories = Array.from({ length: 101 }, (_, index) => ({ fullName: `org/repository-${index + 1}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      expect(url.searchParams.get("connectorId")).toBe("github");
      expect(url.searchParams.get("size")).toBe("100");
      const page = Number(url.searchParams.get("page"));
      return success(repositories.slice((page - 1) * 100, page * 100), repositories.length);
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(listGitRepositories("github")).resolves.toEqual(repositories);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("分支目录后页失败时拒绝整个请求而不返回部分结果", async () => {
    const branches = Array.from({ length: 101 }, (_, index) => ({ name: `branch-${index + 1}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      expect(url.searchParams.get("connectorId")).toBe("github");
      expect(url.searchParams.get("repository")).toBe("org/repository");
      const page = Number(url.searchParams.get("page"));
      if (page === 1) return success(branches.slice(0, 100), branches.length);
      return { ok: false, status: 502, json: async () => ({ code: "git.unavailable", info: "provider unavailable", data: null }) };
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(listGitBranches("github", "org/repository")).rejects.toMatchObject({ status: 502, code: "git.unavailable" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("空目录在第一页终止", async () => {
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      expect(url.searchParams.get("page")).toBe("1");
      expect(url.searchParams.get("size")).toBe("100");
      return success([], 0);
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(listGitConnectors()).resolves.toEqual([]);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("目录缩减至已累计条数时正常结束", async () => {
    const connectors = Array.from({ length: 100 }, (_, index) => ({ id: `connector-${index + 1}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const page = Number(new URL(input, "http://console.test").searchParams.get("page"));
      return success(page === 1 ? connectors : [], page === 1 ? 200 : 100);
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(listGitConnectors()).resolves.toEqual(connectors);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("后续空页在 total 尚未收敛时拒绝部分目录", async () => {
    const connectors = Array.from({ length: 100 }, (_, index) => ({ id: `connector-${index + 1}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const page = Number(new URL(input, "http://console.test").searchParams.get("page"));
      return success(page === 1 ? connectors : [], 200);
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(listGitConnectors()).rejects.toMatchObject({ code: "response.pagination_incomplete" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("凭据状态合并全部页面，避免授权连接器过滤遗漏", async () => {
    const credentials = Array.from({ length: 101 }, (_, index) => ({ connectorId: `connector-${index + 1}`, configured: true, revision: 1 }));
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      const page = Number(url.searchParams.get("page"));
      expect(url.searchParams.get("size")).toBe("100");
      return success(credentials.slice((page - 1) * 100, page * 100), credentials.length);
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(getUserGitCredentials()).resolves.toEqual(credentials);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it.each([
    { total: undefined, code: "response.pagination_incomplete" },
    { total: -1, code: "response.invalid" },
    { total: 1.5, code: "response.invalid" },
  ])("total 为 $total 时拒绝不完整分页", async ({ total, code }) => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "ok", info: "", data: [], total }))));

    await expect(listGitConnectors()).rejects.toMatchObject({ code });
  });

  it("初始 total 设定页数上限，避免服务端 total 持续增长时循环", async () => {
    const connectors = Array.from({ length: 100 }, (_, index) => ({ id: `connector-${index + 1}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const page = Number(new URL(input, "http://console.test").searchParams.get("page"));
      return success(connectors, page === 1 ? 101 : 201);
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(listGitConnectors()).rejects.toMatchObject({ code: "response.pagination_incomplete" });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
