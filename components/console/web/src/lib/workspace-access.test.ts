import { afterEach, describe, expect, it, vi } from "vitest";
import { createWorkspaceAccount } from "./workspace-access";

afterEach(() => vi.unstubAllGlobals());

describe("管理员创建账户传输", () => {
  it("发送创建命令并返回初始凭据", async () => {
    const result = { member: { email: "new@example.com" }, initialPassword: "fixture-password" };
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", data: result }), { status: 201 }));
    vi.stubGlobal("fetch", fetchMock);
    expect(await createWorkspaceAccount("target", "new@example.com", "新成员", "workspace_viewer")).toEqual(result);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/workspace-access/member-create");
    expect(init.method).toBe("POST");
    expect(JSON.parse(init.body)).toEqual({ workspaceId: "target", email: "new@example.com", displayName: "新成员", role: "workspace_viewer" });
  });

  it("重复账户不自动重试并保留错误原因", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "conflict", info: "该邮箱已存在" }), { status: 409 }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(createWorkspaceAccount("target", "existing@example.com", "已有成员", "workspace_member")).rejects.toThrow("该邮箱已存在");
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});
