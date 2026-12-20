import { afterEach, describe, expect, it, vi } from "vitest";
import { projectIDEApi, ProjectIDERequestError } from "./project-ide-api";

const context = { workspaceId: "workspace-1", conversationId: "conversation-1" };

describe("projectIDEApi previews", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("登记时发送路径模式，并保留服务端生成的基础路径", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({
      data: {
        id: "preview-1",
        port: 5173,
        url: "/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/",
        basePath: "/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/",
        pathMode: "strip-base",
        expiresAt: "2030-01-01T00:00:00Z",
      },
    }), { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);

    const preview = await projectIDEApi.registerPreview(context, 5173, "strip-base");

    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ port: 5173, pathMode: "strip-base" });
    expect(fetchMock.mock.calls[0][1].credentials).toBe("same-origin");
    expect(preview.pathMode).toBe("strip-base");
    expect(preview.basePath).toBe("/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/");
  });

  it("冲突错误保留 HTTP 状态与机器可读 code", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(
      JSON.stringify({ code: "preview_base_conflict", info: "端口已经绑定另一会话" }),
      { status: 409 },
    )));
    await expect(projectIDEApi.registerPreview(context, 5173)).rejects.toMatchObject({
      name: "ProjectIDERequestError",
      status: 409,
      code: "preview_base_conflict",
      message: "端口已经绑定另一会话",
    } satisfies Partial<ProjectIDERequestError>);
  });

  it("未指定路径模式时仅发送旧接口支持的 port", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({
      id: "legacy",
      port: 5173,
      url: "https://preview.example/app/?__fusion_launch=ticket",
      expiresAt: "2030-01-01T00:00:00Z",
    }), { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);

    await projectIDEApi.registerPreview(context, 5173);

    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ port: 5173 });
  });
});
