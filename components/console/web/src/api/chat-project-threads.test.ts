// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { purgeChatProject, updateChatProject, captureChatProjectDelivery, listChatProjectDispatches, decideChatProjectDispatch, bindChatProjectMain, cleanupChatProjectThread, createChatProject, createChatProjectThread, getChatProjectThread, listChatProjectThreads, reviewChatProjectThread, setProjectRepositoryAssociation } from "./chat-projects";

const fetcher = vi.fn();
const thread = { id: "t", workspaceId: "w", projectId: "p", parentConversationId: "main", state: "active", activeTurnCount: 1, lastTurnStatus: "running", revision: 3 };
const ok = (data: unknown, total?: number) => new Response(JSON.stringify({ code: "ok", info: "", data, ...(total === undefined ? {} : { total }) }), { headers: { "Content-Type": "application/json" } });
const lastCall = () => {
  const [url, init] = fetcher.mock.calls.at(-1) as [string, RequestInit];
  return { url, init, headers: new Headers(init.headers), body: typeof init.body === "string" ? JSON.parse(init.body) : undefined };
};

beforeEach(() => { fetcher.mockReset(); vi.stubGlobal("fetch", fetcher); });
afterEach(() => { vi.unstubAllGlobals(); window.history.replaceState({}, "", "/"); });

describe("项目 Thread HTTP 客户端合同", () => {
  it("归档固定云端环境，携带归档状态、版本和幂等键", async () => {
    window.history.replaceState({}, "", "/w/w/chat?environment=machine%3Alater");
    const project = { id: "p", workspaceId: "w", archived: true, revision: 4 };
    fetcher.mockResolvedValue(ok(project));
    const input = { workspaceId: "w", projectId: "p", name: "项目", instructions: "保留", archived: true, expectedRevision: 3, idempotencyKey: "archive-intent" };
    expect(await updateChatProject(input, { kind: "cloud" })).toEqual(project);
    expect(lastCall()).toMatchObject({ url: "/api/v1/chat/projects/update", body: { workspaceId: "w", projectId: "p", name: "项目", instructions: "保留", archived: true, expectedRevision: 3 } });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("archive-intent");
    expect(lastCall().headers.get("X-Fusion-Machine-ID")).toBe("");
  });

  it("永久删除调用独立接口，保留确认范围与稳定身份并固定云环境", async () => {
    window.history.replaceState({}, "", "/w/w/chat?environment=machine%3Aother");
    fetcher.mockResolvedValue(ok({ projectId: "p", purged: true }));
    const input = { workspaceId: "w", projectId: "p", confirmName: "项目", expectedRevision: 3, idempotencyKey: "project-purge:p:3" };
    expect(await purgeChatProject(input)).toEqual({ projectId: "p", purged: true });
    expect(lastCall()).toMatchObject({ url: "/api/v1/chat/projects/purge", body: { workspaceId: "w", projectId: "p", confirmName: "项目", expectedRevision: 3 } });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("project-purge:p:3");
    expect(lastCall().headers.get("X-Fusion-Machine-ID")).toBe("");
    fetcher.mockResolvedValue(ok({ projectId: "another", purged: true }));
    await expect(purgeChatProject(input)).rejects.toMatchObject({ code: "chat.project_scope_mismatch" });
    fetcher.mockResolvedValue(ok({ projectId: "p", purged: false }));
    await expect(purgeChatProject(input)).rejects.toMatchObject({ code: "chat.project_scope_mismatch" });
  });

  it("列表与详情按工作区、项目及线程查询，不丢失真实执行投影", async () => {
    fetcher.mockResolvedValueOnce(ok([thread], 1)).mockResolvedValueOnce(ok(thread));
    const result = await listChatProjectThreads("w", "p");
    expect(result).toEqual({ items: [thread], total: 1 });
    expect(lastCall().url).toBe("/api/v1/chat/project-threads?workspaceId=w&projectId=p");
    expect(lastCall().init.method).toBe("GET");
    expect(lastCall().init.credentials).toBe("same-origin");
    expect(await getChatProjectThread("w", "p", "t")).toEqual(thread);
    expect(lastCall().url).toBe("/api/v1/chat/project-thread?workspaceId=w&projectId=p&conversationId=t");
  });

  it("创建传零仓库、目标与稳定幂等键，不传客户端工作目录", async () => {
    window.history.replaceState({}, "", "/w/w/chat?environment=machine%3Am-1");
    fetcher.mockResolvedValue(ok(thread));
    const input = { workspaceId: "w", projectId: "p", parentConversationId: "main", title: "调研", objective: "核对需求", repositories: [], idempotencyKey: "intent" };
    expect(await createChatProjectThread(input)).toEqual(thread);
    expect(lastCall().url).toBe("/api/v1/chat/project-thread-create");
    expect(lastCall().body).toEqual({ workspaceId: "w", projectId: "p", parentConversationId: "main", title: "调研", objective: "核对需求", repositories: [] });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("intent");
    expect(lastCall().headers.get("X-Fusion-Machine-ID")).toBe("m-1");
    expect(lastCall().init.method).toBe("POST");
  });

  it("创建保留独立运行时与初始模型，不从父会话推断", async () => {
    fetcher.mockResolvedValue(ok({ ...thread, runtimeId: "claude", modelRef: { gatewayId: "g", model: "m" } }));
    await createChatProjectThread({ workspaceId: "w", projectId: "p", parentConversationId: "main", title: "审查", objective: "核验", repositories: [], runtimeId: "claude", modelRef: { gatewayId: "g", model: "m" } });
    expect(lastCall().body).toMatchObject({ runtimeId: "claude", modelRef: { gatewayId: "g", model: "m" } });
  });

  it.each([
    { runtimeId: "pi", modelRef: { gatewayId: "g", model: "m" } },
    { runtimeId: "claude", modelRef: { gatewayId: "g", model: "other" } },
    { runtimeId: "claude", modelRef: { gatewayId: "other", model: "m" } },
  ])("创建回执不能静默换执行器或模型 %j", async execution => {
    fetcher.mockResolvedValue(ok({ ...thread, ...execution }));
    await expect(createChatProjectThread({ workspaceId: "w", projectId: "p", parentConversationId: "main", title: "审查", objective: "核验", repositories: [], runtimeId: "claude", modelRef: { gatewayId: "g", model: "m" } })).rejects.toMatchObject({ status: 502, code: "chat.thread_execution_mismatch" });
  });

  it("验收与清理分别携带版本，清理不隐式丢弃修改", async () => {
    fetcher.mockImplementation(async () => ok(thread));
    const target = { workspaceId: "w", projectId: "p", conversationId: "t" };
    await reviewChatProjectThread({ ...target, status: "accepted", note: "已检查产物", expectedRevision: 3, idempotencyKey: "review" });
    expect(lastCall()).toMatchObject({ url: "/api/v1/chat/project-thread-review", body: { ...target, status: "accepted", note: "已检查产物", expectedRevision: 3 } });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("review");
    await cleanupChatProjectThread({ ...target, discardChanges: false, expectedRevision: 4, idempotencyKey: "cleanup" });
    expect(lastCall()).toMatchObject({ url: "/api/v1/chat/project-thread-cleanup", body: { ...target, discardChanges: false, expectedRevision: 4 } });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("cleanup");
    await cleanupChatProjectThread({ ...target, discardChanges: true, expectedRevision: 4, idempotencyKey: "confirmed-cleanup" });
    expect(lastCall().body.discardChanges).toBe(true);
  });

  it("主会话绑定与项目类型使用正式命令，省略幂等键时生成新意图身份", async () => {
    fetcher.mockResolvedValueOnce(ok({ id: "p", workspaceId: "w", mainConversationId: "main" })).mockResolvedValueOnce(ok({ id: "group", kind: "repository" }));
    await bindChatProjectMain({ workspaceId: "w", projectId: "p", conversationId: "main" });
    expect(lastCall()).toMatchObject({ url: "/api/v1/chat/project-main-bind", body: { workspaceId: "w", projectId: "p", conversationId: "main" } });
    expect(lastCall().headers.get("Idempotency-Key")).toBeTruthy();
    await createChatProject({ workspaceId: "w", name: "研发范围", kind: "repository", idempotencyKey: "group" });
    expect(lastCall().body).toEqual({ workspaceId: "w", name: "研发范围", kind: "repository" });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("group");
  });

  it("显式查询环境覆盖后来改变的浏览器环境", async () => {
    window.history.replaceState({}, "", "/w/w/chat?environment=machine%3Alater");
    fetcher.mockResolvedValueOnce(ok([thread], 1)).mockResolvedValueOnce(ok(thread));
    await listChatProjectThreads("w", "p", { kind: "machine", machineId: "original" });
    expect(lastCall().headers.get("X-Fusion-Machine-ID")).toBe("original");
    await getChatProjectThread("w", "p", "t", { kind: "cloud" });
    expect(lastCall().headers.get("X-Fusion-Machine-ID")).toBe("");
  });

  it.each([
    { ...thread, workspaceId: "other" },
    { ...thread, projectId: "other" },
    { ...thread, id: "other" },
    null,
  ])("拒绝与详情请求范围不同的响应 %j", async invalid => {
    fetcher.mockResolvedValueOnce(ok(invalid));
    await expect(getChatProjectThread("w", "p", "t")).rejects.toMatchObject({ status: 502, code: "chat.thread_scope_mismatch" });
  });

  it("列表逐项核验归属，创建回执核验主会话，mutation回执核验线程", async () => {
    fetcher.mockResolvedValueOnce(ok([thread, { ...thread, projectId: "other" }], 2));
    await expect(listChatProjectThreads("w", "p")).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
    fetcher.mockResolvedValueOnce(ok({ ...thread, parentConversationId: "other" }));
    await expect(createChatProjectThread({ workspaceId: "w", projectId: "p", parentConversationId: "main", title: "调研", objective: "核对", repositories: [] })).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
    fetcher.mockResolvedValueOnce(ok({ ...thread, id: "other" })).mockResolvedValueOnce(ok({ ...thread, workspaceId: "other" }));
    const target = { workspaceId: "w", projectId: "p", conversationId: "t", expectedRevision: 3 };
    await expect(reviewChatProjectThread({ ...target, status: "rejected", note: "待补验收" })).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
    await expect(cleanupChatProjectThread({ ...target, discardChanges: false })).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
  });

  it("主会话响应不能静默换项目或主会话", async () => {
    fetcher.mockResolvedValueOnce(ok({ id: "other", workspaceId: "w", mainConversationId: "main" }));
    await expect(bindChatProjectMain({ workspaceId: "w", projectId: "p", conversationId: "main" })).rejects.toMatchObject({ code: "chat.project_scope_mismatch" });
  });

  it("仓库取消与恢复保留明确选择和版本，只接受原项目响应", async () => {
    const project = { id: "p", workspaceId: "w", detachedRepositories: ["frontend"] };
    fetcher.mockResolvedValueOnce(ok(project)).mockResolvedValueOnce(ok({ ...project, id: "other" }));
    const input = { workspaceId: "w", projectId: "p", repositoryPath: "frontend", associated: false, expectedRevision: 3, idempotencyKey: "detach" };
    expect(await setProjectRepositoryAssociation(input)).toEqual(project);
    expect(lastCall()).toMatchObject({ url: "/api/v1/chat/project-repository-association", body: { workspaceId: "w", projectId: "p", repositoryPath: "frontend", associated: false, expectedRevision: 3 } });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("detach");
    await expect(setProjectRepositoryAssociation({ ...input, associated: true, idempotencyKey: "attach" })).rejects.toMatchObject({ code: "chat.project_scope_mismatch" });
  });

  it("服务失败保留真实错误，不将其变为空列表或成功清理", async () => {
    fetcher.mockResolvedValueOnce(new Response(JSON.stringify({ code: "chat.forbidden", info: "forbidden", data: null }), { status: 403 }));
    await expect(listChatProjectThreads("w", "p")).rejects.toMatchObject({ status: 403, code: "chat.forbidden" });
    fetcher.mockResolvedValueOnce(new Response(JSON.stringify({ code: "chat.conflict", info: "changed", data: null }), { status: 409 }));
    await expect(cleanupChatProjectThread({ workspaceId: "w", projectId: "p", conversationId: "t", expectedRevision: 3, discardChanges: false })).rejects.toMatchObject({ status: 409, code: "chat.conflict" });
  });
});

describe("项目派发与交付命令合同", () => {
  const operation = { id: "dispatch", workspaceId: "w", projectId: "p", parentConversationId: "main", workItemId: "work", operationRevision: 2, revision: 3, requestSha256: "a".repeat(64), phase: "awaiting_approval" };
  it("派发列表固定主会话作用域，批准保留冻结摘要与CAS版本", async () => {
    fetcher.mockResolvedValueOnce(ok([operation])).mockResolvedValueOnce(ok(operation));
    expect(await listChatProjectDispatches("w", "p", "main", { kind: "cloud" })).toEqual([operation]);
    expect(lastCall().url).toBe("/api/v1/chat/project-thread-dispatches?workspaceId=w&projectId=p&parentConversationId=main");
    await decideChatProjectDispatch({ workspaceId: "w", projectId: "p", parentConversationId: "main", workItemId: "work", operationRevision: 2, expectedRevision: 3, requestSha256: operation.requestSha256, decision: "approve", idempotencyKey: "decision-key" });
    expect(lastCall().body).toMatchObject({ operationRevision: 2, expectedRevision: 3, requestSha256: operation.requestSha256 });
    expect(lastCall().headers.get("Idempotency-Key")).toBe("decision-key");
  });
  it("派发列表或采集回包跨作用域时拒绝", async () => {
    fetcher.mockResolvedValueOnce(ok([{ ...operation, parentConversationId: "other" }])).mockResolvedValueOnce(ok({ id: "delivery", threadId: "other" }));
    await expect(listChatProjectDispatches("w", "p", "main")).rejects.toMatchObject({ status: 502, code: "chat.dispatch_scope_mismatch" });
    await expect(captureChatProjectDelivery({ workspaceId: "w", projectId: "p", conversationId: "t", deliveryId: "delivery", idempotencyKey: "capture-key" })).rejects.toMatchObject({ status: 502, code: "chat.delivery_scope_mismatch" });
  });
});
