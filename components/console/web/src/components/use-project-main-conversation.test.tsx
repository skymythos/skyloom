// @vitest-environment jsdom
import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as projects from "../api/chat-projects";
import { ApiClientError } from "../api/errors";
import * as api from "../lib/http-api";
import type { ChatConversation, ChatConversationDetail } from "../lib/types";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import { prepareProjectMainConversation, readProjectMainId, useProjectMainConversation } from "./use-project-main-conversation";

vi.mock("../api/chat-projects", () => ({ bindChatProjectMain: vi.fn(), listChatProjects: vi.fn() }));
vi.mock("../lib/http-api", () => ({ getChatConversation: vi.fn(), listChatConversations: vi.fn(), prepareChatConversation: vi.fn() }));
const cloud: ExecutionEnvironment = { kind: "cloud" };
const machine: ExecutionEnvironment = { kind: "machine", machineId: "machine-2" };
const project: projects.ChatProject = { id: "project-1", workspaceId: "workspace-1", userId: "user-1", name: "持续项目", rootPath: "/projects/project-1", revision: 1, archived: false, createdAt: "2026-10-17T00:00:00Z", updatedAt: "2026-10-17T00:00:00Z" };
function conversation(id: string, extra: Partial<ChatConversation> = {}): ChatConversation {
  return { id, workspaceId: project.workspaceId, userId: project.userId, projectId: project.id, type: "agent_session", title: id, createdAt: project.createdAt, updatedAt: project.updatedAt, ...extra };
}
function detail(id: string): ChatConversationDetail { return { conversation: conversation(id), messages: [] }; }
const conflict = () => new ApiClientError(409, "chat.conflict", "conflict", null);
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(projects.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
  vi.mocked(projects.bindChatProjectMain).mockImplementation(async input => ({ ...project, mainConversationId: input.conversationId }));
  vi.mocked(api.listChatConversations).mockResolvedValue([]);
  vi.mocked(api.prepareChatConversation).mockResolvedValue(detail("prepared-main"));
  vi.mocked(api.getChatConversation).mockImplementation(async (_workspace, id) => detail(id));
});
afterEach(cleanup);

describe("readProjectMainId", () => {
  it("已有main直接返回，不查询会话或新建", async () => {
    await expect(readProjectMainId(project.workspaceId, { ...project, mainConversationId: "main-existing" }, cloud)).resolves.toBe("main-existing");
    expect(api.listChatConversations).not.toHaveBeenCalled();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
  });
  it("只绑定同项目最早主会话候选，排除无ThreadID讨论且不重写历史", async () => {
    const rows = [conversation("old-discussion", { projectRole: "discussion", createdAt: "2026-10-15T00:00:00Z" }), conversation("newer", { createdAt: "2026-10-17T00:02:00Z" }), conversation("old-fork", { parentConversationId: "other", createdAt: "2026-10-16T00:00:00Z" }), conversation("old-thread", { threadId: "thread", createdAt: "2026-10-16T00:00:00Z" }), conversation("foreign", { projectId: "project-2", createdAt: "2026-10-16T00:00:00Z" }), conversation("first", { title: "原来的名称", createdAt: "2026-10-17T00:01:00Z" })];
    const before = structuredClone(rows);
    vi.mocked(api.listChatConversations).mockResolvedValue(rows);
    await expect(readProjectMainId(project.workspaceId, project, machine)).resolves.toBe("first");
    expect(projects.bindChatProjectMain).toHaveBeenCalledWith({ workspaceId: project.workspaceId, projectId: project.id, conversationId: "first", idempotencyKey: "project-main:project-1:first" });
    expect(api.listChatConversations).toHaveBeenCalledWith(project.workspaceId, "agent_session");
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    expect(api.getChatConversation).not.toHaveBeenCalled();
    expect(rows).toEqual(before);
  });
  it("同创建时间以ID稳定选定，不用列表顺序选择", async () => {
    vi.mocked(api.listChatConversations).mockResolvedValue([conversation("b"), conversation("a")]);
    await expect(readProjectMainId(project.workspaceId, project, cloud)).resolves.toBe("a");
  });
  it("空项目仅返回null，不准备会话", async () => {
    await expect(readProjectMainId(project.workspaceId, project, cloud)).resolves.toBeNull();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
  });
  it("读取失败不退化为创建空会话", async () => {
    const error = new Error("list failed");
    vi.mocked(api.listChatConversations).mockRejectedValue(error);
    await expect(readProjectMainId(project.workspaceId, project, cloud)).rejects.toBe(error);
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
  });
  it("绑定409只跟随回读存在的main，保留执行环境", async () => {
    vi.mocked(api.listChatConversations).mockResolvedValue([conversation("legacy")]);
    vi.mocked(projects.bindChatProjectMain).mockRejectedValue(conflict());
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "winner" }], total: 1 });
    await expect(readProjectMainId(project.workspaceId, project, machine)).resolves.toBe("winner");
    expect(projects.listChatProjects).toHaveBeenCalledWith(project.workspaceId, machine);
    expect(projects.bindChatProjectMain).toHaveBeenCalledOnce();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it.each([{ items: [] }, { items: [project] }])("409回读没有main则抛原错，不fallback (%j)", async ({ items }) => {
    const error = conflict();
    vi.mocked(api.listChatConversations).mockResolvedValue([conversation("legacy")]);
    vi.mocked(projects.bindChatProjectMain).mockRejectedValue(error);
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items, total: items.length });
    await expect(readProjectMainId(project.workspaceId, project, cloud)).rejects.toBe(error);
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("相似409普通错误不是generated ApiClientError，不触发回读", async () => {
    const error = Object.assign(new Error("not generated"), { status: 409, code: "chat.conflict" });
    vi.mocked(api.listChatConversations).mockResolvedValue([conversation("legacy")]);
    vi.mocked(projects.bindChatProjectMain).mockRejectedValue(error);
    await expect(readProjectMainId(project.workspaceId, project, cloud)).rejects.toBe(error);
    expect(projects.listChatProjects).not.toHaveBeenCalled();
  });
});

describe("prepareProjectMainConversation", () => {
  it.each([undefined, { ...project, archived: true }, { ...project, id: "other" }])("准备前验证真实项目存在与归档状态 (%j)", async current => {
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items: current ? [current] : [], total: current ? 1 : 0 });
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, machine)).rejects.toMatchObject({ messageKey: "chat.threadWorkspace.mainFailed" });
    expect(projects.listChatProjects).toHaveBeenCalledWith(project.workspaceId, machine);
    expect(api.listChatConversations).not.toHaveBeenCalled();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
  });
  it("旧仓库分组使用统一项目主入口", async () => {
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items: [{ ...project, kind: "repository", mainConversationId: "main" }], total: 1 });
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, cloud)).resolves.toEqual(detail("main"));
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("已有main读取其详情，不准备新会话", async () => {
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "main" }], total: 1 });
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, machine)).resolves.toEqual(detail("main"));
    expect(api.getChatConversation).toHaveBeenCalledWith(project.workspaceId, "main", machine);
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("旧项目先绑定历史会话再读取，不另建", async () => {
    vi.mocked(api.listChatConversations).mockResolvedValue([conversation("legacy")]);
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, cloud)).resolves.toEqual(detail("legacy"));
    expect(projects.bindChatProjectMain).toHaveBeenCalledWith(expect.objectContaining({ conversationId: "legacy" }));
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("显式准备空项目使用稳定project-main键并绑定返回的会话", async () => {
    const prepared = detail("prepared-main");
    vi.mocked(api.prepareChatConversation).mockResolvedValue(prepared);
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, machine)).resolves.toBe(prepared);
    expect(api.prepareChatConversation).toHaveBeenCalledWith(project.workspaceId, "project-main:project-1", "pi", project.id, machine, undefined, "main");
    expect(projects.bindChatProjectMain).toHaveBeenCalledWith({ workspaceId: project.workspaceId, projectId: project.id, conversationId: "prepared-main", idempotencyKey: "project-main:project-1:prepared-main" });
    expect(api.getChatConversation).not.toHaveBeenCalled();
  });
  it("新主会话固定Pi，已有Codex绑定不被迁移", async () => {
    await prepareProjectMainConversation(project.workspaceId, project.id, cloud);
    expect(api.prepareChatConversation).toHaveBeenCalledWith(project.workspaceId, "project-main:project-1", "pi", project.id, cloud, undefined, "main");
    vi.mocked(api.prepareChatConversation).mockClear();
    const existing = { ...detail("legacy-codex"), conversation: conversation("legacy-codex", { runtimeId: "codex" }) };
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: existing.conversation.id }], total: 1 });
    vi.mocked(api.getChatConversation).mockResolvedValue(existing);
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, cloud)).resolves.toEqual(existing);
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("准备失败不绑定，下一次显式重试仍使用同幂等键", async () => {
    const error = new Error("prepare failed");
    vi.mocked(api.prepareChatConversation).mockRejectedValueOnce(error);
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, cloud)).rejects.toBe(error);
    expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
    await prepareProjectMainConversation(project.workspaceId, project.id, cloud);
    expect(api.prepareChatConversation).toHaveBeenCalledTimes(2);
    expect(vi.mocked(api.prepareChatConversation).mock.calls[1]).toEqual(vi.mocked(api.prepareChatConversation).mock.calls[0]);
  });
  it("准备后的绑定冲突跟随当前main，不重复准备或绑定", async () => {
    vi.mocked(projects.bindChatProjectMain).mockRejectedValue(conflict());
    vi.mocked(projects.listChatProjects).mockResolvedValueOnce({ items: [project], total: 1 }).mockResolvedValueOnce({ items: [{ ...project, mainConversationId: "winner" }], total: 1 });
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, machine)).resolves.toEqual(detail("winner"));
    expect(api.getChatConversation).toHaveBeenCalledWith(project.workspaceId, "winner", machine);
    expect(api.prepareChatConversation).toHaveBeenCalledOnce();
    expect(projects.bindChatProjectMain).toHaveBeenCalledOnce();
  });
  it.each([new ApiClientError(403, "chat.forbidden", "forbidden", null), new Error("network")])("非409绑定失败不fallback或重复创建 (%s)", async error => {
    vi.mocked(projects.bindChatProjectMain).mockRejectedValue(error);
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, cloud)).rejects.toBe(error);
    expect(api.prepareChatConversation).toHaveBeenCalledOnce();
    expect(api.getChatConversation).not.toHaveBeenCalled();
    expect(projects.listChatProjects).toHaveBeenCalledOnce();
  });
  it("读取main详情失败保持失败，不另建空会话", async () => {
    const error = new Error("detail failed");
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "main" }], total: 1 });
    vi.mocked(api.getChatConversation).mockRejectedValue(error);
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, cloud)).rejects.toBe(error);
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
});

describe("显式创建的作用域保护", () => {
  it.each(["project", "history", "prepare", "bind"])("%s阶段切换作用域后不再执行后续动作", async stage => {
    let active = true;
    const guard = () => { if (!active) throw new Error("scope changed"); };
    if (stage === "project") vi.mocked(projects.listChatProjects).mockImplementationOnce(async () => { active = false; return { items: [project], total: 1 }; });
    if (stage === "history") vi.mocked(api.listChatConversations).mockImplementationOnce(async () => { active = false; return [conversation("legacy")]; });
    if (stage === "prepare") vi.mocked(api.prepareChatConversation).mockImplementationOnce(async () => { active = false; return detail("prepared-main"); });
    if (stage === "bind") vi.mocked(projects.bindChatProjectMain).mockImplementationOnce(async () => { active = false; return { ...project, mainConversationId: "prepared-main" }; });
    await expect(prepareProjectMainConversation(project.workspaceId, project.id, cloud, guard)).rejects.toThrow("scope changed");
    expect(api.prepareChatConversation).toHaveBeenCalledTimes(stage === "project" || stage === "history" ? 0 : 1);
    expect(projects.bindChatProjectMain).toHaveBeenCalledTimes(stage === "bind" ? 1 : 0);
    expect(api.getChatConversation).not.toHaveBeenCalled();
  });
});

describe("useProjectMainConversation", () => {
  function wrapper(client: QueryClient) { return ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>; }
  it("查询键隔离workspace、environment和project，阅读空项目不准备", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const result = renderHook<ReturnType<typeof useProjectMainConversation>, { workspaceId: string; value: projects.ChatProject; environment: ExecutionEnvironment }>(({ workspaceId, value, environment }) => useProjectMainConversation(workspaceId, value, "", environment), { initialProps: { workspaceId: project.workspaceId, value: project, environment: cloud }, wrapper: wrapper(client) });
    await waitFor(() => expect(result.result.current.isSuccess).toBe(true));
    expect(result.result.current.data).toBeNull();
    result.rerender({ workspaceId: project.workspaceId, value: project, environment: machine });
    await waitFor(() => expect(result.result.current.isSuccess).toBe(true));
    result.rerender({ workspaceId: "workspace-2", value: { ...project, id: "project-2", workspaceId: "workspace-2" }, environment: machine });
    await waitFor(() => expect(result.result.current.isSuccess).toBe(true));
    expect(client.getQueryCache().getAll().map(query => query.queryKey)).toEqual(expect.arrayContaining([["chat-project-main", project.workspaceId, "cloud", project.id, undefined, project.revision], ["chat-project-main", project.workspaceId, "machine:machine-2", project.id, undefined, project.revision], ["chat-project-main", "workspace-2", "machine:machine-2", "project-2", undefined, project.revision]]));
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("空项目后续关联仓库按新revision进入准备，不复用之前的null", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const result = renderHook(({ value }: { value: projects.ChatProject }) => useProjectMainConversation(project.workspaceId, value, "", cloud), { initialProps: { value: project }, wrapper: wrapper(client) });
    await waitFor(() => expect(result.result.current.isSuccess).toBe(true));
    expect(result.result.current.data).toBeNull();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    const associated = { ...project, revision: 2, repositories: [{ connectorId: "github", repositoryUrl: "https://github.com/team/MaaS-SSO.git" }] };
    vi.mocked(projects.listChatProjects).mockResolvedValue({ items: [associated], total: 1 });
    result.rerender({ value: associated });
    await waitFor(() => expect(result.result.current.data).toBe("prepared-main"));
    expect(api.prepareChatConversation).toHaveBeenCalledWith(project.workspaceId, `project-main:${project.id}`, "pi", project.id, cloud, undefined, "main");
    expect(projects.bindChatProjectMain).toHaveBeenCalledOnce();
  });
  it("离开带仓库项目后旧列表响应不能继续准备或绑定", async () => {
    let finish!: (rows: ChatConversation[]) => void;
    vi.mocked(api.listChatConversations).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    const associated = { ...project, repositories: [{ connectorId: "github", repositoryUrl: "https://github.com/team/MaaS-SSO.git" }] };
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const result = renderHook(({ value }: { value: projects.ChatProject | undefined }) => useProjectMainConversation(project.workspaceId, value, "", cloud), { initialProps: { value: associated as projects.ChatProject | undefined }, wrapper: wrapper(client) });
    await waitFor(() => expect(api.listChatConversations).toHaveBeenCalledOnce());
    result.rerender({ value: undefined });
    finish([]);
    await waitFor(() => expect(result.result.current.fetchStatus).toBe("idle"));
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
  });
  it("已选择会话时禁用查询，不绑定或准备", () => {
    const client = new QueryClient();
    const result = renderHook(() => useProjectMainConversation(project.workspaceId, project, "selected-conversation", cloud), { wrapper: wrapper(client) });
    expect(result.result.current.fetchStatus).toBe("idle");
    expect(api.listChatConversations).not.toHaveBeenCalled();
    expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("未选项目不查询main", () => {
    const value = undefined;
    const client = new QueryClient();
    const result = renderHook(() => useProjectMainConversation(project.workspaceId, value, "", cloud), { wrapper: wrapper(client) });
    expect(result.result.current.fetchStatus).toBe("idle");
    expect(api.listChatConversations).not.toHaveBeenCalled();
  });
  it("旧仓库分组也查询其已绑定主会话", async () => {
    const client = new QueryClient();
    const result = renderHook(() => useProjectMainConversation(project.workspaceId, { ...project, kind: "repository", mainConversationId: "repository-main" }, "", cloud), { wrapper: wrapper(client) });
    await waitFor(() => expect(result.result.current.data).toBe("repository-main"));
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("空项目后续通过动态仓库关联进入准备，且写入会话缓存", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const result = renderHook(({ associated }: { associated: boolean }) => useProjectMainConversation(project.workspaceId, project, "", cloud, associated), { initialProps: { associated: false }, wrapper: wrapper(client) });
    await waitFor(() => expect(result.result.current.isSuccess).toBe(true));
    expect(result.result.current.data).toBeNull();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    result.rerender({ associated: true });
    await waitFor(() => expect(result.result.current.data).toBe("prepared-main"));
    expect(api.prepareChatConversation).toHaveBeenCalledWith(project.workspaceId, `project-main:${project.id}`, "pi", project.id, cloud, undefined, "main");
    expect(projects.bindChatProjectMain).toHaveBeenCalledOnce();
    expect(client.getQueryData(["chat", project.workspaceId, "prepared-main"])).toEqual(detail("prepared-main"));
  });
  it("项目配置的仓库全部处于 detachedRepositories 时不自动准备主会话", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const detachedOnly = { ...project, repositories: [{ connectorId: "github", repositoryUrl: "https://github.com/team/MaaS-SSO.git", directory: "MaaS-SSO" }], detachedRepositories: ["MaaS-SSO"] };
    const result = renderHook(() => useProjectMainConversation(project.workspaceId, detachedOnly, "", cloud, false), { wrapper: wrapper(client) });
    await waitFor(() => expect(result.result.current.isSuccess).toBe(true));
    expect(result.result.current.data).toBeNull();
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("绑定历史main后失效项目列表，不修改已绑定缓存", async () => {
    vi.mocked(api.listChatConversations).mockResolvedValue([conversation("legacy")]);
    const client = new QueryClient();
    const invalidate = vi.spyOn(client, "invalidateQueries");
    const result = renderHook(() => useProjectMainConversation(project.workspaceId, project, "", cloud), { wrapper: wrapper(client) });
    await waitFor(() => expect(result.result.current.data).toBe("legacy"));
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["chat-projects", project.workspaceId] });
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
  });
});
