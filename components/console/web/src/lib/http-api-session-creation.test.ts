// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { createChatProject } from "../api/chat-projects";
import { stopProjectMainInput, getRoleIMIdentityStatus, prepareChatConversation, sendChatMessage } from "./http-api";

afterEach(() => vi.unstubAllGlobals());

function response(data: unknown, status = 200, code = "ok") {
  return new Response(JSON.stringify({ code, info: "", data }), { status, headers: { "Content-Type": "application/json" } });
}

describe("统一会话创建 HTTP 边界", () => {
  it.each([undefined, "main" as const, "discussion" as const])("员工协作在%s会话走普通发送端点并保留员工身份", async projectRole => {
    const fetch = vi.fn().mockResolvedValue(response({ conversation: { id: "existing" }, messages: [] }));
    vi.stubGlobal("fetch", fetch);
    await sendChatMessage("workspace", "员工协作", "existing", "employee-request", undefined, "smart_approval", "agent_session", undefined, undefined, undefined, undefined, "pi", undefined, undefined, "project", { kind: "cloud" }, "employee-a", undefined, undefined, projectRole);
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/chat/send");
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toMatchObject({ employeeId: "employee-a", conversationId: "existing", projectId: "project", text: "员工协作" });
    expect(JSON.parse(fetch.mock.calls[0][1].body)).not.toHaveProperty("projectRole");
    expect(fetch.mock.calls[0][1].headers["Idempotency-Key"]).toBe("employee-request");
  });
  it("新建员工会话仍保留用于创建目标的显式项目角色", async () => {
    const fetch = vi.fn().mockResolvedValue(response({ conversation: { id: "new" }, messages: [] }));
    vi.stubGlobal("fetch", fetch);
    await sendChatMessage("workspace", "新讨论", undefined, "employee-new", undefined, "smart_approval", "agent_session", undefined, undefined, undefined, undefined, "pi", undefined, undefined, "project", { kind: "cloud" }, "employee-a", undefined, undefined, "discussion");
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/chat/send");
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toMatchObject({ employeeId: "employee-a", projectId: "project", projectRole: "discussion" });
  });
  it.each(["retry", "question"])("main业务身份的%s仍走原发送端点并保留业务身份", async channel => {
    const fetch = vi.fn().mockResolvedValue(response({ conversation: { id: "main" }, messages: [] }));
    vi.stubGlobal("fetch", fetch);
    const question = channel === "question" ? { turnId: "turn", questionId: "question", action: "accept" as const, answer: "确认" } : undefined;
    const retryTurnId = channel === "retry" ? "failed-turn" : undefined;
    await sendChatMessage("workspace", "继续处理", "main", "same-request", undefined, "smart_approval", "agent_session", undefined, question, undefined, retryTurnId, "pi", undefined, undefined, "project", { kind: "cloud" }, undefined, undefined, undefined, "main");
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/chat/send");
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toMatchObject({ conversationId: "main", projectId: "project", projectRole: "main", ...(question ? { questionResponse: question } : { retryTurnId }) });
    expect(fetch.mock.calls[0][1].headers["Idempotency-Key"]).toBe("same-request");
  });
  it("主会话停止使用独立端点，不携带后台协作取消指令", async () => {
    const detail = { conversation: { id: "main" }, messages: [] };
    const fetch = vi.fn().mockResolvedValue(response(detail));
    vi.stubGlobal("fetch", fetch);
    await expect(stopProjectMainInput("workspace", "main", "turn", 7, { kind: "cloud" })).resolves.toEqual(detail);
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/chat/main-input-stop");
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ workspaceId: "workspace", conversationId: "main", turnId: "turn", expectedRevision: 7 });
  });
  it("只有显式项目主会话输入使用持久接收端点，保留幂等与完整快照", async () => {
    const detail = { conversation: { id: "main" }, messages: [] };
    const fetch = vi.fn().mockImplementation(async () => response(detail));
    vi.stubGlobal("fetch", fetch);
    await expect(sendChatMessage("workspace", "补充要求", "main", "input-request", undefined, "smart_approval", "agent_session", undefined, undefined, undefined, undefined, "pi", undefined, undefined, "project", { kind: "cloud" }, undefined, undefined, undefined, "main")).resolves.toEqual(detail);
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/chat/main-input-send");
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toMatchObject({ conversationId: "main", projectId: "project", projectRole: "main", text: "补充要求" });
    expect(fetch.mock.calls[0][1].headers["Idempotency-Key"]).toBe("input-request");
    await sendChatMessage("workspace", "普通输入", "quick", "quick-request");
    expect(fetch.mock.calls[1][0]).toBe("/api/v1/chat/send");
  });
  it("Single 仓库随 prepare 保存且不提交 Project 或凭据", async () => {
    const fetch = vi.fn().mockResolvedValue(response({ conversation: { id: "single" }, messages: [] }));
    vi.stubGlobal("fetch", fetch);
    const repositories = [{ connectorId: "company", repositoryUrl: "git@git.company.test:team/app.git" }];
    await prepareChatConversation("workspace", "single-request", "pi", undefined, { kind: "cloud" }, repositories);
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe("/api/v1/chat/conversation-prepare");
    expect(JSON.parse(init.body)).toEqual({ workspaceId: "workspace", runtimeId: "pi", repositories });
    expect(init.headers["Idempotency-Key"]).toBe("single-request");
  });

  it("普通讨论在准备和发送HTTP边界保留显式角色", async () => {
    const fetch = vi.fn().mockImplementation(async () => response({ conversation: { id: "discussion" }, messages: [] }));
    vi.stubGlobal("fetch", fetch);
    await prepareChatConversation("workspace", "discussion-request", "pi", "project", { kind: "cloud" }, undefined, "discussion");
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ workspaceId: "workspace", runtimeId: "pi", projectId: "project", projectRole: "discussion" });
    await sendChatMessage("workspace", "讨论需求", "discussion", "send-discussion", undefined, "smart_approval", "agent_session", undefined, undefined, undefined, undefined, "pi", undefined, undefined, "project", { kind: "cloud" }, undefined, undefined, undefined, "discussion");
    expect(JSON.parse(fetch.mock.calls[1][1].body)).toMatchObject({ conversationId: "discussion", projectId: "project", projectRole: "discussion" });
  });

  it("Project 提交多个 Connector 引用并由服务器分配目录", async () => {
    const fetch = vi.fn().mockResolvedValue(response({ id: "project" }));
    vi.stubGlobal("fetch", fetch);
    const repositories = [{ connectorId: "a", repositoryUrl: "https://github.com/team/app.git" }, { connectorId: "b", repositoryUrl: "ssh://git@git.company.test/platform/lib.git" }];
    await createChatProject({ workspaceId: "workspace", name: "Product", kind: "project", repositories, idempotencyKey: "project-request" });
    const [, init] = fetch.mock.calls[0];
    expect(JSON.parse(init.body)).toEqual({ workspaceId: "workspace", name: "Product", kind: "project", repositories });
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("project-request");
  });

  it("IM 状态使用真实身份端点和工作区范围", async () => {
    const fetch = vi.fn().mockResolvedValue(response({ bound: false }));
    vi.stubGlobal("fetch", fetch);
    await expect(getRoleIMIdentityStatus("workspace")).resolves.toEqual({ bound: false });
    expect(fetch.mock.calls[0][0]).toBe("/api/v1/role-im/identity/status?workspaceId=workspace");
  });
});
