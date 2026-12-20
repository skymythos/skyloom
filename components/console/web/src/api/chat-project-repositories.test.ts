// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { listProjectRepositories, listProjectRepositoryClones, startProjectRepositoryClone } from "./chat-project-repositories";

afterEach(() => { vi.unstubAllGlobals(); window.history.replaceState({}, "", "/"); });

describe("项目仓库传输合同", () => {
  it("项目操作不携带会话，保留请求身份与本机路由", async () => {
    window.history.replaceState({}, "", "/w/w/chat?environment=machine%3Am-1");
    const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", data: { id: "job-1", state: "queued", path: "repositories/repo" } })));
    vi.stubGlobal("fetch", fetcher);
    const input = { workspaceId: "w", projectId: "p", url: "https://example.test/repo.git", directory: "repo", requestId: "request-1" };
    const result = await startProjectRepositoryClone(input);
    expect(result.state).toBe("queued");
    const [url, init] = fetcher.mock.calls[0];
    expect(url).toBe("/api/v1/chat/project-repository-clone-start");
    expect(JSON.parse(init.body)).toEqual(input);
    expect(init.headers.get("X-Fusion-Machine-ID")).toBe("m-1");
    expect(init.credentials).toBe("same-origin");
  });

  it("仓库及后台状态均按项目查询，授权错误不转换为空列表", async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ code: "ok", data: { repositories: [], truncated: false } })))
      .mockResolvedValueOnce(new Response(JSON.stringify({ code: "ok", data: { jobs: [] } })))
      .mockResolvedValueOnce(new Response(JSON.stringify({ code: "forbidden", info: "无权访问项目", data: null }), { status: 403 }));
    vi.stubGlobal("fetch", fetcher);
    expect(await listProjectRepositories("w", "p")).toEqual({ repositories: [], truncated: false });
    expect(await listProjectRepositoryClones("w", "p")).toEqual({ jobs: [] });
    expect(fetcher.mock.calls.slice(0, 2).map(([url]) => url)).toEqual(["/api/v1/chat/project-repositories?workspaceId=w&projectId=p", "/api/v1/chat/project-repository-clone-list?workspaceId=w&projectId=p"]);
    await expect(listProjectRepositories("w", "p")).rejects.toMatchObject({ status: 403, code: "forbidden" });
  });
  it("批量请求固定原执行环境，不受后续导航切换影响", async () => {
    window.history.replaceState({}, "", "/w/w/chat?environment=machine%3Aother-machine");
    const fetcher = vi.fn().mockImplementation(async () => new Response(JSON.stringify({ code: "ok", data: { id: "job", state: "queued" } })));
    vi.stubGlobal("fetch", fetcher);
    const input = { workspaceId: "w", projectId: "p", url: "https://example.test/repo.git", directory: "repo", requestId: "same-intent" };
    await startProjectRepositoryClone(input, "machine:original-machine");
    await startProjectRepositoryClone(input, "cloud");
    expect(fetcher.mock.calls.map(([, init]) => init.headers.get("X-Fusion-Machine-ID"))).toEqual(["original-machine", ""]);
  });

});
