// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";
import { createTask, resolveCapabilities, listPlatformUsers, deletePlatformUser, setPlatformUserStatus, listChatModels, listManagedRoleModels, resolveChatSessionPermission, sendChatMessage, sendSidecarChat, renameChatConversation, deleteChatConversation, retryKnowledgeDocumentIndex, saveAccountProfile, saveSandboxRuntime } from "./http-api";
import { listSandboxProviderInstances, listSandboxProviderDefinitions, saveWorkspaceModelPolicy } from "./http-api";
import type { AccountProfile, SandboxRuntimeCatalog, ServerlessFunction, ServerlessTrigger } from "./types";

afterEach(() => vi.unstubAllGlobals());

describe("HTTP command DTO projection", () => {
  it.each([0, 3])("模型配额保存只提交命令字段，排除只读策略元数据（revision=%s）", async revision => {
    const policy = { workspaceId: "workspace-a", modelKey: "gateway:model", enabled: true, monthlyTokenLimit: 0, monthlyCostLimitUsd: 10, revision, updatedAt: "2026-11-09T00:00:00Z", updatedBy: "user-a" };
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: { ...policy, revision: revision + 1 } }) });
    vi.stubGlobal("fetch", fetchMock);
    await saveWorkspaceModelPolicy({ ...policy, expectedRevision: revision });
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/governance/model-policy-save");
    expect(init.method).toBe("POST");
    expect(init.headers["Idempotency-Key"]).toEqual(expect.any(String));
    expect(JSON.parse(init.body)).toEqual({ workspaceId: "workspace-a", modelKey: "gateway:model", enabled: true, monthlyTokenLimit: 0, monthlyCostLimitUsd: 10, expectedRevision: revision });
  });

  it("Provider 目录聚合全部服务端分页，后页集群仍可添加到运行时", async () => {
    const values = Array.from({ length: 136 }, (_, index) => ({ id: `cluster-${index}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      const page = Number(url.searchParams.get("page"));
      expect(url.searchParams.get("size")).toBe("100");
      return { ok: true, json: async () => ({ code: "ok", total: values.length, data: values.slice((page - 1) * 100, page * 100) }) };
    });
    vi.stubGlobal("fetch", fetchMock);
    await expect(listSandboxProviderInstances()).resolves.toEqual(values);
    await expect(listSandboxProviderDefinitions()).resolves.toEqual(values);
    expect(fetchMock).toHaveBeenCalledTimes(4);
  });
  it("成员目录读取所有分页，防止后页成员缺失或失去平台操作", async () => {
    const users = Array.from({ length: 101 }, (_, index) => ({ userId: `user-${index}` }));
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(input, "http://console.test");
      const page = Number(url.searchParams.get("page"));
      expect(url.searchParams.get("size")).toBe("100");
      return { ok: true, json: async () => ({ code: "ok", total: users.length, data: users.slice((page - 1) * 100, page * 100) }) };
    });
    vi.stubGlobal("fetch", fetchMock);
    await expect(listPlatformUsers()).resolves.toEqual(users);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("成员禁用、启用与删除使用正式接口和幂等键，并透传服务端拒绝", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ code: "ok", data: { deleted: true, updated: true } }) });
    vi.stubGlobal("fetch", fetchMock);
    await setPlatformUserStatus("member-1", "suspended");
    await setPlatformUserStatus("member-1", "active");
    await deletePlatformUser("member-1");
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual(["/api/v1/team/set-user-status", "/api/v1/team/set-user-status", "/api/v1/team/delete-user"]);
    expect(fetchMock.mock.calls.map(([, init]) => JSON.parse(init.body))).toEqual([{ userId: "member-1", status: "suspended" }, { userId: "member-1", status: "active" }, { userId: "member-1" }]);
    for (const [, init] of fetchMock.mock.calls) {
      expect(init.method).toBe("POST");
      expect(new Headers(init.headers).get("Idempotency-Key")).toEqual(expect.any(String));
    }
    fetchMock.mockResolvedValueOnce({ ok: false, status: 403, json: async () => ({ code: "forbidden", info: "无权删除账户" }) });
    await expect(deletePlatformUser("member-1")).rejects.toThrow("无权删除账户");
  });

  it("索引恢复仅提交当前活动版本身份并保留幂等键", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 202, json: async () => ({ code: "ok", data: { id: "revision-a", documentId: "doc-a", revisionNumber: 1, status: "queued", createdAt: "now" } }) });
    vi.stubGlobal("fetch", fetchMock);
    await retryKnowledgeDocumentIndex({ knowledgeBaseId: "base-a", documentId: "doc-a", expectedRevisionId: "revision-a" });
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/knowledge-document/retry-index");
    expect(JSON.parse(init.body)).toEqual({ knowledgeBaseId: "base-a", documentId: "doc-a", expectedRevisionId: "revision-a" });
    expect(init.headers["Idempotency-Key"]).toEqual(expect.any(String));
  });
  it("侧聊通过临时接口发送并传递取消信号，不携带持久请求幂等身份", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: { text: "回答" } }) });
    vi.stubGlobal("fetch", fetchMock);
    const controller = new AbortController();
    const request = { workspaceId: "w", parentConversationId: "main", parentMessageId: "m", messages: [], text: "临时问题" };
    await expect(sendSidecarChat(request, controller.signal)).resolves.toEqual({ text: "回答" });
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/chat/sidecar/send");
    expect(JSON.parse(init.body)).toEqual(request);
    expect(init.signal).toBe(controller.signal);
    expect(init.headers).not.toHaveProperty("Idempotency-Key");
    controller.abort();
    expect(init.signal.aborted).toBe(true);
  });

  it("模型列表和用户模型选择符合实际生成的 HTTP 合同", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    await listChatModels("workspace-a", "agent_session", "codex");
    await listChatModels("workspace-a", "assistant_chat");
    await sendChatMessage("workspace-a", "执行任务", "chat-a", "retry-a", undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway-a", model: "model-b" });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/chat/model-list-available?workspaceId=workspace-a&conversationType=agent_session&runtimeId=codex");
    expect(fetchMock.mock.calls[1][0]).toBe("/api/v1/chat/model-list-available?workspaceId=workspace-a&conversationType=assistant_chat");
    expect(JSON.parse(fetchMock.mock.calls[2][1].body)).toMatchObject({ conversationType: "agent_session", modelRef: { gatewayId: "gateway-a", model: "model-b" } });
    expect(fetchMock.mock.calls[2][1].headers["Idempotency-Key"]).toBe("retry-a");
  });

  it("执行重试携带原 Turn 标识，保留传输幂等键", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    await sendChatMessage("workspace-a", "原消息", "chat-a", "attempt-key", undefined, "smart_approval", "agent_session", undefined, undefined, undefined, "failed-turn");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toMatchObject({ text: "原消息", conversationId: "chat-a", retryTurnId: "failed-turn" });
    expect(fetchMock.mock.calls[0][1].headers["Idempotency-Key"]).toBe("attempt-key");
  });

  it.each([undefined, "main" as const])("引用通过普通发送与主会话接口只提交来源标识（%s）", async projectRole => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    await sendChatMessage("workspace-a", "继续这个方案", "chat-a", "reference-key", undefined, "smart_approval", "agent_session", undefined, undefined, undefined, undefined, "pi", undefined, undefined, undefined, undefined, undefined, undefined, undefined, projectRole, "source-message");
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe(projectRole === "main" ? "/api/v1/chat/main-input-send" : "/api/v1/chat/send");
    expect(JSON.parse(init.body)).toMatchObject({ text: "继续这个方案", conversationId: "chat-a", referencedMessageId: "source-message" });
    expect(JSON.parse(init.body)).not.toHaveProperty("messageReference");
    expect(init.headers["Idempotency-Key"]).toBe("reference-key");
  });

  it("ACP 权限选择只向会话审批端点提交当前请求和用户选项", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    await resolveChatSessionPermission({ workspaceId: "workspace-a", conversationId: "chat-a", turnId: "turn-a", requestId: "permission-a", optionId: "allow-once" });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/chat/session/permission");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ workspaceId: "workspace-a", conversationId: "chat-a", turnId: "turn-a", requestId: "permission-a", optionId: "allow-once" });
  });

  it("sends scoped conversation lifecycle requests through the generated contract", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: { deleted: true } }) });
    vi.stubGlobal("fetch", fetchMock);
    await renameChatConversation("workspace-a", "chat-a", "新名称");
    await deleteChatConversation("workspace-a", "chat-a");
    expect(fetchMock.mock.calls.map(([url, init]) => ({ url, method: init.method, body: JSON.parse(init.body) }))).toEqual([
      { url: "/api/v1/chat/conversation-rename", method: "POST", body: { workspaceId: "workspace-a", conversationId: "chat-a", title: "新名称" } },
      { url: "/api/v1/chat/conversation-delete", method: "POST", body: { workspaceId: "workspace-a", conversationId: "chat-a" } },
    ]);
  });

  it("removes server-managed Account Profile fields before sending the command", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    const profile: AccountProfile = {
      userId: "user-1", displayName: "Member", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light",
      taskNotifications: true, approvalNotifications: true, revision: 3, userRevision: 4, updatedAt: "2026-09-03T00:00:00Z",
    };

    await saveAccountProfile({ profile, expectedRevision: profile.revision, expectedUserRevision: profile.userRevision });

    const request = fetchMock.mock.calls[0]?.[1] as RequestInit;
    const body = JSON.parse(String(request.body));
    expect(body).toEqual({
      profile: {
        displayName: "Member", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light",
        taskNotifications: true, approvalNotifications: true,
      },
      expectedRevision: 3,
      expectedUserRevision: 4,
    });
    expect(new Headers(request.headers).get("Idempotency-Key")).toEqual(expect.any(String));
  });

  it("sends an explicitly configured Git clone timeout without server-managed profile fields", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    const profile: AccountProfile = {
      userId: "user-1", displayName: "Member", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light",
      gitCloneTimeoutMinutes: 45, taskNotifications: true, approvalNotifications: true, revision: 3, userRevision: 4, updatedAt: "2026-09-03T00:00:00Z",
    };

    await saveAccountProfile({ profile, expectedRevision: profile.revision, expectedUserRevision: profile.userRevision });

    const body = JSON.parse(String((fetchMock.mock.calls[0]?.[1] as RequestInit).body));
    expect(body).toEqual({
      profile: {
        displayName: "Member", timezone: "Asia/Shanghai", gitCloneTimeoutMinutes: 45, language: "zh-CN", theme: "light",
        taskNotifications: true, approvalNotifications: true,
      },
      expectedRevision: 3,
      expectedUserRevision: 4,
    });
    expect(body.profile).not.toHaveProperty("userId");
    expect(body.profile).not.toHaveProperty("revision");
    expect(body.profile).not.toHaveProperty("userRevision");
  });

  it("sends chatDetailMode when configured and omits it when undefined", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    const profile: AccountProfile = {
      userId: "user-1", displayName: "Member", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light",
      chatDetailMode: "verbose", taskNotifications: true, approvalNotifications: true, revision: 3, userRevision: 4, updatedAt: "2026-09-03T00:00:00Z",
    };

    await saveAccountProfile({ profile, expectedRevision: profile.revision, expectedUserRevision: profile.userRevision });

    const body = JSON.parse(String((fetchMock.mock.calls[0]?.[1] as RequestInit).body));
    expect(body.profile).toMatchObject({ chatDetailMode: "verbose" });
  });

  it("sends only the editable Sandbox Runtime catalog spec", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    const catalog = { revision: 7, development: { images: [], sizes: [], defaultImageId: "image", defaultSizeId: "small", clusterIds: ["bot-cluster"], clusterId: "bot-cluster" }, workflow: { image: "runner", resources: { id: "small", name: "Small", cpuRequestMillis: 100, memoryRequestMiB: 128, cpuLimitMillis: 200, memoryLimitMiB: 256 }, maxRetentionSeconds: 3600 }, agents: { clusterIds: ["agent-cluster"], clusterId: "agent-cluster", image: "agents:v2", resources: { id: "agent", name: "Agent", cpuRequestMillis: 300, memoryRequestMiB: 512, cpuLimitMillis: 600, memoryLimitMiB: 1024 }, maxRetentionSeconds: 7200 }, serverless: { image: "runner", sizes: [], defaultSizeId: "small", maxRetentionSeconds: 3600 }, updatedBy: "admin", updatedAt: "updated" } satisfies SandboxRuntimeCatalog;

    await saveSandboxRuntime({ catalog, expectedRevision: catalog.revision });

    const body = JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body));
    expect(body.catalog).not.toHaveProperty("revision");
    expect(body.catalog).not.toHaveProperty("updatedBy");
    expect(body.catalog).not.toHaveProperty("updatedAt");
    expect(body).toMatchObject({ expectedRevision: 7, catalog: { agents: catalog.agents, development: { clusterIds: ["bot-cluster"], clusterId: "bot-cluster" } } });
    expect(body).not.toHaveProperty("workspaceId");
  });

  it("resets a Workspace Sandbox Runtime override without sending a catalog", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);

    await saveSandboxRuntime({ workspaceId: "workspace-a", expectedRevision: 3, resetOverride: true });

    expect(JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body))).toEqual({
      expectedRevision: 3, workspaceId: "workspace-a", resetOverride: true,
    });
  });
});

describe("Agent 原生工作模式合同", () => {
  it("仅在用户选择规划时向 chat.send 序列化 workMode", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: {} }) });
    vi.stubGlobal("fetch", fetchMock);
    await sendChatMessage("workspace-a", "先规划", undefined, "work-mode-key", undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway-a", model: "model-b" }, undefined, "codex", "plan");
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toMatchObject({ runtimeId: "codex", workMode: "plan" });
  });
});


it("托管角色通用目录声明独立用途且不传 CLI", async () => {
  const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: { models: [] } }) });
  vi.stubGlobal("fetch", fetchMock);
  await listManagedRoleModels("workspace-a");
  expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/chat/model-list-available?workspaceId=workspace-a&conversationType=assistant_chat&purpose=managed_role");
});

it("task Connector selections survive HTTP projection without client credential revisions", async () => {
  const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", data: { taskId: "task", locks: [] } }) });
  vi.stubGlobal("fetch", fetchMock);
  const references = [{ kind: "mcp" as const, name: "issues", version: "^1.0.0", required: true }];
  await resolveCapabilities({ workspaceId: "ws", references });
  expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/capability/resolve");
  expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ workspaceId: "ws", references });
  const connectorSelections = [{ capabilityId: "public/issues", slot: "jira", connectorId: "work" }];
  await expect(createTask({ idempotencyKey: "selected-task", workspaceId: "ws", title: "Issues", flowId: "issues", flowVersion: "1.0.0", gitConnectorId: "git", repository: "org/repo", baseBranch: "main", flowInputs: {}, documents: [], workItems: [], modelRef: { gatewayId: "gateway", model: "coding" }, connectorSelections })).resolves.toBe("task");
  expect(JSON.parse(fetchMock.mock.calls[1][1].body).connectorSelections).toEqual(connectorSelections);
});
