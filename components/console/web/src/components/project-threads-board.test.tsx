// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState } from "react";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../api/chat-projects";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import * as workbenchApi from "../api/project-workbench";
import type { WorkbenchSnapshot } from "../api/project-workbench";
import * as repositoryApi from "../api/chat-project-repositories";
import * as runtimeApi from "../lib/http-api";
import type { AgentRuntimeDescriptor } from "../lib/types";
import { ApiClientError } from "../api/errors";
import { ProjectThreadsBoard, ProjectThreadsPanel } from "./project-threads-board";
import { ProjectThreadRuntime } from "./project-thread-detail";

vi.mock("../api/chat-thread-lifecycle", () => ({ archiveChatProjectThread: vi.fn() }));
vi.mock("../api/chat-projects", () => ({ listChatProjectDispatches: vi.fn(), decideChatProjectDispatch: vi.fn(), cancelChatProjectDispatch: vi.fn(), listChatProjectThreads: vi.fn(), createChatProjectThread: vi.fn(), cleanupChatProjectThread: vi.fn(), getChatProjectThread: vi.fn() }));
vi.mock("../api/project-workbench", async importOriginal => ({ ...(await importOriginal<typeof import("../api/project-workbench")>()), getProjectWorkbenchSnapshot: vi.fn(), getProjectWorkbenchEvents: vi.fn(), getProjectWorkbenchAnalytics: vi.fn() }));
vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listAgentRuntimeCatalog: vi.fn(), listChatModels: vi.fn(), getChatConversation: vi.fn(), cancelChatTurn: vi.fn(), sendChatMessage: vi.fn() }));
const runtimes = ["pi", "claude", "codex"].map<AgentRuntimeDescriptor>(runtimeId => ({ runtimeId, requiresTokenCapacities: runtimeId === "pi", displayName: runtimeId === "pi" ? "Pi" : runtimeId === "claude" ? "Claude Code" : "Codex", adapterPackage: runtimeId, adapterVersion: "1", acpProtocolVersion: 1, agentName: runtimeId, agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "执行" }] }));
const project: api.ChatProject = { id: "project-1", name: "持续目标", workspaceId: "workspace-1", userId: "user-1", rootPath: "/projects/project-1", archived: false, revision: 3, createdAt: "2026-10-17T00:00:00Z", updatedAt: "2026-10-17T00:00:00Z" };
function thread(id = "thread-1", extra: Partial<api.ChatProjectThread> = {}): api.ChatProjectThread {
  return { id, workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", name: `project-1--${id}`, title: id, objective: `${id} 的目标`, context: { project, memories: [] }, repositories: [], rootPath: `/threads/${id}`, state: "active", reviewStatus: "pending", activeTurnCount: 0, revision: 4, createdAt: project.createdAt, updatedAt: project.updatedAt, ...extra };
}
function workbenchSnapshot(threads: api.ChatProjectThread[]): WorkbenchSnapshot {
  const zero = { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" };
  const unknownCost = { currency: "USD", status: "unknown" as const, knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" };
  return { schemaVersion: 1, scope: { key: "scope-1", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", runtimeGeneration: 1 }, watermark: 0, sourceCursor: 0, observedAt: project.updatedAt, stale: false, threads, workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: project.updatedAt }, analytics: { from: null, to: null, observedAt: project.updatedAt, cost: unknownCost, acceptedCost: unknownCost, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: { queued: zero, executing: zero, blocked: zero, awaitingReview: zero }, threads: [] } };
}
function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const onOpenThread = vi.fn();
  const props = { workspaceId: project.workspaceId, project, conversationId: "main-1", onOpenThread };
  const view = render(<QueryClientProvider client={client}><ProjectThreadsBoard {...props} /><button>外部操作</button></QueryClientProvider>);
  return { client, onOpenThread, user: userEvent.setup(), view, props };
}
function setupPanel() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  function ControlledPanel() {
    const [selectedThreadId, setSelectedThreadId] = useState<string>();
    const [view, setView] = useState<"list" | "kanban">("list");
    const [runtimeOpen, setRuntimeOpen] = useState(false);
    return <ProjectThreadsPanel workspaceId={project.workspaceId} project={project} conversationId="main-1" onOpenThread={vi.fn()} selectedThreadId={selectedThreadId} onSelectThread={setSelectedThreadId} view={view} onViewChange={setView} onClose={vi.fn()} renderChat={(target, header) => <>{header(<button onClick={() => setRuntimeOpen(true)}>运行实况</button>)}<p>Thread chat body</p>{runtimeOpen && <ProjectThreadRuntime thread={target} environment={{ kind: "cloud" }} />}</>} />;
  }
  render(<QueryClientProvider client={client}><ControlledPanel /></QueryClientProvider>);
  return userEvent.setup();
}
async function openBoard(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "Threads" }));
  return screen.findByRole("region", { name: "持续目标 的 Threads" });
}
async function openActions(user: ReturnType<typeof userEvent.setup>, title = "thread-1") {
  await user.click(await screen.findByRole("button", { name: `更多操作：${title}` }));
}
async function openCleanup(user: ReturnType<typeof userEvent.setup>, title = "thread-1") {
  await openActions(user, title);
  await user.click(await screen.findByRole("menuitem", { name: "清理" }));
}
async function publishThreads(threads: api.ChatProjectThread[]) {
  const snapshot = { ...workbenchSnapshot(threads), watermark: 1 };
  vi.mocked(workbenchApi.getProjectWorkbenchEvents).mockImplementation(async (_input, cursor) => ({ schemaVersion: 1, scope: snapshot.scope, events: cursor === 0 ? [{ schemaVersion: 1, scopeKey: snapshot.scope.key, projectSequence: 1, eventId: "changed", type: "thread.changed", occurredAt: snapshot.observedAt, causationId: "test", snapshot }] : [], nextCursor: 1, watermark: 1, resetRequired: false }));
  await screen.findByRole("article", { name: threads[0].title, hidden: true }, { timeout: 2000 });
}
beforeEach(() => {
  vi.resetAllMocks();
  sessionStorage.clear();
  vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(workbenchApi.getProjectWorkbenchSnapshot).mockImplementation(async input => workbenchSnapshot((await api.listChatProjectThreads(input.workspaceId, input.projectId, input.environment)).items));
  vi.mocked(workbenchApi.getProjectWorkbenchEvents).mockResolvedValue({ schemaVersion: 1, scope: workbenchSnapshot([]).scope, events: [], nextCursor: 0, watermark: 0, resetRequired: false });
  vi.mocked(api.listChatProjectDispatches).mockResolvedValue([]);
  vi.mocked(api.createChatProjectThread).mockResolvedValue(thread("new-thread"));
  vi.mocked(api.getChatProjectThread).mockResolvedValue(thread("thread-1", { revision: 3 }));
  vi.mocked(api.cleanupChatProjectThread).mockResolvedValue(thread("thread-1", { state: "cleaned" }));
  vi.mocked(repositoryApi.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(runtimeApi.listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(runtimeApi.listChatModels).mockImplementation(async (_workspace, _kind, runtimeId) => ({ models: [{ modelRef: { gatewayId: "models", model: `${runtimeId}-model` }, displayName: `${runtimeId} 模型` }], defaultModelRef: { gatewayId: "models", model: `${runtimeId}-model` } }));
});
afterEach(cleanup);

describe("ProjectThreadsBoard", () => {
  it("打开才读取API，空态引导主会话且没有创建入口和空分组", async () => {
    const { user } = setup();
    expect(api.listChatProjectThreads).not.toHaveBeenCalled();
    const panel = await openBoard(user);
    expect(api.listChatProjectThreads).toHaveBeenCalledWith(project.workspaceId, project.id, { kind: "cloud" });
    expect(await within(panel).findByText(/还没有 Thread/)).toBeTruthy();
    expect(within(panel).getByRole("tab", { name: /Threads/ })).toBeTruthy();
    expect(within(panel).queryByRole("button", { name: /创建/ })).toBeNull();
    expect(within(panel).queryByRole("heading", { name: /待开始|推进中|等待\/受阻|待验收|已完成/ })).toBeNull();
    await user.click(within(panel).getByRole("button", { name: "总览选项" }));
    await user.click(screen.getByRole("menuitem", { name: "看板" }));
    expect(within(panel).queryByRole("heading", { name: /待开始|推进中|等待\/受阻|待验收|已完成/ })).toBeNull();
    expect(api.createChatProjectThread).not.toHaveBeenCalled();
    expect(runtimeApi.listChatModels).not.toHaveBeenCalled();
  });
  it("默认紧凑分组总览，不显示执行器和统计", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("活动线程", { runtimeId: "codex", modelRef: { gatewayId: "models", model: "hidden-model" } })], total: 1 });
    const { user } = setup();
    const panel = await openBoard(user);
    const card = await within(panel).findByRole("article", { name: "活动线程" });
    expect(within(card).getByText("活动线程 的目标")).toBeTruthy();
    expect(card.querySelector("time")?.getAttribute("datetime")).toBe("2026-10-17T00:00:00Z");
    expect(within(panel).queryByRole("heading", { name: /待开始|推进中|等待\/受阻|待验收|已完成/ })).toBeNull();
    expect(within(panel).queryByText("暂无 Thread")).toBeNull();
    expect(within(panel).queryByText(/hidden-model/)).toBeNull();
    expect(within(panel).queryByLabelText("项目工作统计")).toBeNull();
    expect(within(panel).getByRole("region", { name: "进行中" })).toBeTruthy();
    expect(within(panel).getByRole("tab", { name: /Threads/ }).getAttribute("aria-selected")).toBe("true");
  });
  it("仅展示持久业务进展，心跳更新时间不能改变卡片时间与排序", async () => {
    sessionStorage.clear();
    const progressAt = "2026-10-20T01:00:00Z";
    const first = thread("first", { title: "较早工作", createdAt: "2026-10-19T01:00:00Z", overview: { boardColumn: "progress", executionState: "running", lastProgressAt: progressAt, progress: { summary: "已记录执行准入", sourceRef: "turn/first", kind: "execution", occurredAt: progressAt } } });
    const second = thread("second", { title: "较晚工作", createdAt: "2026-10-20T01:00:00Z", overview: { boardColumn: "progress", executionState: "running" } });
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [first, second], total: 2 });
    const { user } = setup();
    await openBoard(user);
    const card = await screen.findByRole("article", { name: first.title });
    expect(within(card).getByText("已记录执行准入")).toBeTruthy();
    expect(within(card).queryByText(/turn\/first/)).toBeNull();
    const time = card.querySelector("time")!;
    expect(time.dateTime).toBe(progressAt);
    const column = screen.getByRole("region", { name: "持续目标 的 Threads" });
    expect(within(column).getAllByRole("article").map(item => item.getAttribute("aria-label"))).toEqual([first.title, second.title]);
    const heartbeat = workbenchSnapshot([{ ...second, updatedAt: "2026-10-20T09:00:00Z" }, { ...first, updatedAt: "2026-10-20T10:00:00Z" }]);
    vi.mocked(workbenchApi.getProjectWorkbenchEvents).mockResolvedValue({ schemaVersion: 1, scope: heartbeat.scope, events: [], nextCursor: 0, watermark: 0, resetRequired: false, snapshot: heartbeat });
    await waitFor(() => expect(workbenchApi.getProjectWorkbenchEvents).toHaveBeenCalled(), { timeout: 2000 });
    expect(within(column).getAllByRole("article").map(item => item.getAttribute("aria-label"))).toEqual([first.title, second.title]);
    expect(card.querySelector("time")).toBe(time);
    expect(time.dateTime).toBe(progressAt);
    expect(within(screen.getByRole("article", { name: second.title })).queryByLabelText("可信业务进展")).toBeNull();
    expect(screen.queryByText("2026-10-20T10:00:00Z")).toBeNull();
  });
  it("阻塞详情展示真实原因与下一步并打开对应 Thread", async () => {
    const target = thread("failure-id", { state: "failed", overview: { boardColumn: "blocked", blocker: { reason: "服务不可用", nextAction: "检查连接" }, progress: { summary: "旧进展", sourceRef: "turn/failure", kind: "execution", occurredAt: project.updatedAt } } });
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [target], total: 1 });
    const { user, onOpenThread } = setup();
    const panel = await openBoard(user);
    const row = await within(panel).findByRole("article", { name: "failure-id" });
    expect(within(row).getByText("服务不可用")).toBeTruthy();
    expect(within(row).getByText("检查连接")).toBeTruthy();
    expect(within(row).queryByText("旧进展")).toBeNull();
    await user.click(within(row).getByRole("button", { name: /查看详情/ }));
    expect(onOpenThread).toHaveBeenCalledWith(target, false);
  });
  it("折叠筛选显示可读条件，零结果可以清除恢复", async () => {
    sessionStorage.setItem("fusion-thread-filters:workspace-1:cloud:project-1:main-1", JSON.stringify({ repository: "console", status: "review", archive: "archived", updated: "7" }));
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("实际条目", { repositories: [{ path: "console", name: "Console" }] })], total: 1 });
    const { user } = setup();
    const panel = await openBoard(user);
    expect(await within(panel).findByText("没有符合筛选条件的 Thread。")).toBeTruthy();
    expect(within(panel).getByRole("textbox", { name: "搜索 Thread" })).toBeTruthy();
    expect(within(panel).getByText(/Console/)).toBeTruthy();
    expect(within(panel).getByText(/待验收/)).toBeTruthy();
    expect(within(panel).getByText(/已归档/)).toBeTruthy();
    await user.click(within(panel).getByRole("button", { name: "清除筛选" }));
    expect(await within(panel).findByRole("article", { name: "实际条目" })).toBeTruthy();
  });
  it("损坏或过期的会话筛选不会崩溃或隐藏全部工作", async () => {
    sessionStorage.setItem("fusion-thread-filters:workspace-1:cloud:project-1:main-1", JSON.stringify({ search: null, repository: false, status: "removed", archive: "deleted", updated: "30", executor: 1 }));
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("保留的工作")], total: 1 });
    const { user } = setup();
    const panel = await openBoard(user);
    expect(await within(panel).findByRole("article", { name: "保留的工作" })).toBeTruthy();
    expect(within(panel).getByRole("textbox", { name: "搜索 Thread" })).toHaveProperty("value", "");
    expect(within(panel).queryByText(/removed|deleted/)).toBeNull();
  });
  it("筛选默认收起，展开后按仓库状态过滤并保留偏好", async () => {
    sessionStorage.clear();
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("真实运行", { lastTurnStatus: "running", overview: { executionState: "running", boardColumn: "progress" }, repositories: [{ path: "console", name: "Console" }] }), thread("等待容量", { overview: { executionState: "idle", boardColumn: "todo" } }), thread("真实排队", { overview: { executionState: "queued", boardColumn: "todo" } }), thread("历史归档", { archived: true, overview: { boardColumn: "done" } })], total: 4 });
    const { user } = setup();
    const panel = await openBoard(user);
    await within(panel).findByRole("article", { name: "真实运行" });
    expect(within(panel).queryByRole("article", { name: "历史归档" })).toBeNull();
    expect(within(panel).queryByRole("combobox", { name: "筛选仓库" })).toBeNull();
    await user.click(within(panel).getByRole("button", { name: "筛选" }));
    await user.click(within(panel).getByRole("combobox", { name: "筛选仓库" }));
    await user.click(await screen.findByRole("option", { name: "Console" }));
    expect(within(panel).queryByRole("article", { name: "等待容量" })).toBeNull();
    expect(within(panel).getByRole("article", { name: "真实运行" })).toBeTruthy();
    await user.click(within(panel).getByRole("combobox", { name: "筛选状态" }));
    await user.click(await screen.findByRole("option", { name: "待验收" }));
    expect(await within(panel).findByText("没有符合筛选条件的 Thread。")).toBeTruthy();
    expect(JSON.parse(sessionStorage.getItem("fusion-thread-filters:workspace-1:cloud:project-1:main-1")!)).toMatchObject({ repository: "console", status: "review", archive: "active" });
    sessionStorage.clear();
  });
  it("执行器筛选直接使用目录中的新 runtime 名称", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("DSH Thread", { runtimeId: "deepseek" }), thread("future Thread", { runtimeId: "future-runtime" })], total: 2 });
    vi.mocked(runtimeApi.listAgentRuntimeCatalog).mockResolvedValue([{ ...runtimes[0], runtimeId: "deepseek", requiresTokenCapacities: true, displayName: "DeepSeek Harness" }]);
    const { user } = setup();
    const panel = await openBoard(user);
    await within(panel).findByRole("article", { name: "DSH Thread" });
    await user.click(within(panel).getByRole("button", { name: "筛选" }));
    await user.click(within(panel).getByText("更多筛选"));
    await user.click(within(panel).getByRole("combobox", { name: "执行器" }));
    expect(await screen.findByRole("option", { name: "DeepSeek Harness" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "future-runtime" })).toBeTruthy();
    await user.click(screen.getByRole("option", { name: "DeepSeek Harness" }));
    expect(within(panel).queryByRole("article", { name: "future Thread" })).toBeNull();
  });
  it("沿用执行器负责人阻塞原因和更新时间的会话筛选", async () => {
    const filters = { repository: "console", status: "blocked", archive: "active", executor: "codex", owner: "alice", blocker: "needs_input", updated: "7" };
    sessionStorage.setItem("fusion-thread-filters:workspace-1:cloud:project-1:main-1", JSON.stringify(filters));
    const target = thread("匹配全部条件", { runtimeId: "codex", updatedAt: new Date().toISOString(), repositories: [{ path: "console", name: "Console" }], overview: { boardColumn: "blocked", executionState: "waiting_input", blocker: { owner: "alice", code: "needs_input", reason: "等待输入" } } });
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [target, thread("不匹配")], total: 2 });
    const { user } = setup();
    const panel = await openBoard(user);
    await within(panel).findByRole("article", { name: target.title });
    expect(within(panel).queryByRole("article", { name: "不匹配" })).toBeNull();
    await user.click(within(panel).getByRole("button", { name: "筛选" }));
    await user.click(within(panel).getByRole("button", { name: "清除筛选" }));
    expect(await within(panel).findByRole("article", { name: "不匹配" })).toBeTruthy();
    expect(JSON.parse(sessionStorage.getItem("fusion-thread-filters:workspace-1:cloud:project-1:main-1")!)).toMatchObject({ executor: "all", owner: "all", blocker: "all", updated: "all" });
  });
  it("筛选搜索标题和目标，关闭重开保持条件", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("alpha", { title: "修复控制台", objective: "验证权限隔离" }), thread("beta", { title: "更新文档" })], total: 2 });
    const { user } = setup();
    const panel = await openBoard(user);
    await within(panel).findByRole("article", { name: "修复控制台" });
    await user.click(within(panel).getByRole("button", { name: "筛选" }));
    const search = within(panel).getByRole("textbox", { name: "搜索 Thread" });
    await user.type(search, "权限隔离");
    expect(within(panel).getByLabelText("筛选已生效")).toBeTruthy();
    expect(within(panel).getByRole("article", { name: "修复控制台" })).toBeTruthy();
    expect(within(panel).queryByRole("article", { name: "更新文档" })).toBeNull();
    await user.clear(search);
    await user.type(search, "更新文档");
    expect(within(panel).queryByRole("article", { name: "修复控制台" })).toBeNull();
    await user.click(within(panel).getByRole("button", { name: "筛选" }));
    expect((within(panel).getByRole("textbox") as HTMLInputElement).value).toBe("更新文档");
    await user.click(within(panel).getByRole("button", { name: "关闭持续目标 的 Threads" }));
    const reopened = await openBoard(user);
    await within(reopened).findByRole("article", { name: "更新文档" });
    expect(within(reopened).queryByRole("article", { name: "修复控制台" })).toBeNull();
    await user.click(within(reopened).getByRole("button", { name: "筛选" }));
    expect((within(reopened).getByRole("textbox") as HTMLInputElement).value).toBe("更新文档");
  });
  it("无ThreadId的派发审批在空面板仍可批准且不会手动创建Thread", async () => {
    const operation: api.ThreadDispatchOperation = { id: "dispatch-1", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", workItemId: "work-1", operationRevision: 2, revision: 3, requestSha256: "request-sha", phase: "awaiting_approval", title: "待确认工作", objective: "长目标：按主会话计划逐项执行并核对异常恢复", acceptanceCriteria: ["验收：状态恢复后不重复派发"] };
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([operation]);
    vi.mocked(api.decideChatProjectDispatch).mockResolvedValue({ ...operation, phase: "accepted" });
    const { user } = setup();
    await openBoard(user);
    const summary = await screen.findByRole("button", { name: /待确认工作.*待批准/ });
    expect(summary.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("article", { name: "待确认工作" })).toBeNull();
    expect(screen.queryByText(operation.objective!)).toBeNull();
    expect(screen.queryByText(operation.acceptanceCriteria![0])).toBeNull();
    expect(screen.queryByText(operation.requestSha256)).toBeNull();
    expect(screen.queryByRole("button", { name: "批准派发" })).toBeNull();
    await user.click(summary);
    expect(summary.getAttribute("aria-expanded")).toBe("true");
    const approval = await screen.findByRole("article", { name: "待确认工作" });
    expect(within(approval).getByText(operation.objective!)).toBeTruthy();
    expect(within(approval).getByText(operation.acceptanceCriteria![0])).toBeTruthy();
    await user.click(within(approval).getByRole("button", { name: /批准/ }));
    await waitFor(() => expect(api.decideChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({ workItemId: "work-1", operationRevision: 2, expectedRevision: 3, requestSha256: "request-sha", decision: "approve" }), { kind: "cloud" }));
    expect(api.createChatProjectThread).not.toHaveBeenCalled();
  });
  it("关联Thread的已接受派发不撑开列表和看板，详情保留完整派发与取消入口", async () => {
    const longObjective = "派发长目标：核对跨服务迁移后所有异常恢复路径与权限边界";
    const criteria = ["验收一：真实进程恢复后仍保持幂等", "验收二：跨工作区访问必须拒绝"];
    const digest = "accepted-dispatch-technical-digest-1234567890";
    const operation: api.ThreadDispatchOperation = { id: "accepted-dispatch", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", workItemId: "work-accepted", operationRevision: 4, revision: 8, requestSha256: digest, phase: "accepted", threadId: "thread-1", title: "已接受的派发", objective: longObjective, acceptanceCriteria: criteria, context: "技术摘要：需要检查回滚与状态收敛" };
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    vi.mocked(api.getChatProjectThread).mockResolvedValue(thread());
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([operation]);
    const user = setupPanel();
    await screen.findByRole("article", { name: "thread-1" });
    const panel = await screen.findByRole("region", { name: "持续目标 的 Threads" });
    const card = await within(panel).findByRole("article", { name: "thread-1" });
    await waitFor(() => expect(api.listChatProjectDispatches).toHaveBeenCalled());
    expect(within(card).queryByRole("article", { name: operation.title })).toBeNull();
    expect(within(panel).queryByText(longObjective)).toBeNull();
    expect(within(panel).queryByText(criteria[0])).toBeNull();
    expect(within(panel).queryByText(operation.context!)).toBeNull();
    expect(within(panel).queryByText(digest)).toBeNull();
    expect(within(panel).queryByRole("button", { name: "取消派发" })).toBeNull();

    await user.click(within(panel).getByRole("button", { name: "总览选项" }));
    await user.click(screen.getByRole("menuitem", { name: "看板" }));
    const boardCard = within(panel).getByRole("article", { name: "thread-1" });
    expect(within(boardCard).queryByRole("article", { name: operation.title })).toBeNull();
    expect(within(panel).queryByText(longObjective)).toBeNull();
    expect(within(panel).queryByText(criteria[1])).toBeNull();
    expect(within(panel).queryByText(digest)).toBeNull();
    expect(within(panel).queryByRole("button", { name: "取消派发" })).toBeNull();

    await user.click(within(boardCard).getByRole("button", { name: "thread-1thread-1 的目标" }));
    expect(await within(panel).findByText("Thread chat body")).toBeTruthy();
    expect(screen.queryByRole("article", { name: operation.title })).toBeNull();
    await user.click(within(panel).getByRole("button", { name: "Thread 信息" }));
    const info = screen.getByRole("dialog", { name: "Thread 信息" });
    expect(within(info).queryByRole("article", { name: operation.title })).toBeNull();
    expect(within(info).getAllByRole("tab").map(tab => tab.textContent)).toEqual(["背景", "工作空间"]);
    await user.keyboard("{Escape}");
    await user.click(within(panel).getByRole("button", { name: "运行实况" }));
    const detail = await screen.findByRole("article", { name: operation.title });
    expect(within(detail).getByText(longObjective)).toBeTruthy();
    expect(within(detail).getByText(criteria[0])).toBeTruthy();
    expect(within(detail).getByText(criteria[1])).toBeTruthy();
    expect(within(detail).getByText(digest)).toBeTruthy();
    expect(within(detail).getByRole("button", { name: "取消派发" })).toBeTruthy();
  });
  it("单Thread审批只在对应条目展示，终态审批不出现", async () => {
    const base: api.ThreadDispatchOperation = { id: "dispatch-1", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", workItemId: "work-1", operationRevision: 1, revision: 1, requestSha256: "sha", phase: "awaiting_approval", threadId: "thread-1", title: "条目审批" };
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([base, { ...base, id: "settled", title: "已完成审批", phase: "settled" }]);
    const { user } = setup();
    await openBoard(user);
    const card = await screen.findByRole("article", { name: "thread-1" });
    const summary = await within(card).findByRole("button", { name: /待批准/ });
    expect(summary.getAttribute("aria-expanded")).toBe("false");
    await user.click(summary);
    expect(await within(card).findByRole("article", { name: "条目审批" })).toBeTruthy();
    expect(screen.getAllByRole("article", { name: "条目审批" })).toHaveLength(1);
    expect(screen.queryByRole("article", { name: "已完成审批" })).toBeNull();
  });
  it("展开审批后若轮询得到新版本，必须重新核对才能按新revision和hash批准", async () => {
    const original: api.ThreadDispatchOperation = { id: "approval-1", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", workItemId: "work-1", operationRevision: 2, revision: 3, requestSha256: "old-sha", phase: "awaiting_approval", title: "待批准派发", objective: "旧目标" };
    const updated = { ...original, operationRevision: 3, revision: 4, requestSha256: "new-sha", objective: "新目标" };
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([original]);
    vi.mocked(api.decideChatProjectDispatch).mockResolvedValue({ ...updated, phase: "accepted" });
    const { user, client } = setup();
    await openBoard(user);
    await user.click(await screen.findByRole("button", { name: /待批准派发.*待批准/ }));
    const approval = await screen.findByRole("article", { name: "待批准派发" });
    expect(within(approval).getByText("旧目标")).toBeTruthy();

    act(() => client.setQueryData(["chat-project-dispatches", project.workspaceId, "cloud", project.id, "main-1"], [updated]));
    expect(within(approval).getByText("旧目标")).toBeTruthy();
    expect(within(approval).queryByText("新目标")).toBeNull();
    await waitFor(() => expect(within(approval).getByRole("status").textContent).toContain("重新核对"));
    expect(within(approval).queryByRole("button", { name: "批准派发" })).toBeNull();
    expect(api.decideChatProjectDispatch).not.toHaveBeenCalled();

    await user.click(within(approval).getByRole("button", { name: "核对最新提案" }));
    expect(within(approval).getByText("新目标")).toBeTruthy();
    await user.click(within(approval).getByRole("button", { name: "批准派发" }));
    await waitFor(() => expect(api.decideChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({ operationRevision: 3, expectedRevision: 4, requestSha256: "new-sha", decision: "approve" }), { kind: "cloud" }));
  });
  it("派发异常阶段在精简列表仍有状态与展开后的原因和动作", async () => {
    const failed: api.ThreadDispatchOperation = { id: "failed-1", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", workItemId: "work-1", operationRevision: 2, revision: 3, requestSha256: "failure-sha", phase: "retryable_failure", title: "需要处理的派发", objective: "完整处理目标", failureMessage: "执行器拒绝了本次派发" };
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([failed]);
    const { user } = setup();
    await openBoard(user);
    const summary = await screen.findByRole("button", { name: /需要处理的派发.*派发失败，可重试/ });
    expect(summary.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByText(failed.failureMessage!)).toBeNull();
    await user.click(summary);
    const operation = await screen.findByRole("article", { name: failed.title });
    expect(within(operation).getByText(failed.failureMessage!)).toBeTruthy();
    expect(within(operation).getByRole("button", { name: "取消派发" })).toBeTruthy();
  });
  it("快照过期明确提示且保留最后可信条目", async () => {
    const snapshot = { ...workbenchSnapshot([thread("旧快照")]), stale: true, staleReason: "连接暂时不可用" };
    vi.mocked(workbenchApi.getProjectWorkbenchSnapshot).mockResolvedValue(snapshot);
    const { user } = setup();
    const panel = await openBoard(user);
    expect(await within(panel).findByRole("article", { name: "旧快照" })).toBeTruthy();
    expect(within(panel).getByRole("status").textContent).toContain("状态更新失败，显示上次数据");
    expect(within(panel).getByRole("status").textContent).not.toContain(snapshot.observedAt);
    vi.mocked(workbenchApi.getProjectWorkbenchSnapshot).mockResolvedValue(workbenchSnapshot([thread("恢复数据")]));
    await user.click(within(panel).getByRole("button", { name: "刷新状态" }));
    expect(await within(panel).findByRole("article", { name: "恢复数据" })).toBeTruthy();
    expect(within(panel).queryByText(/状态更新失败/)).toBeNull();
    expect(within(panel).queryByText(/还没有 Thread/)).toBeNull();
  });
  it("工作空间准备中禁止清理", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("准备中", { state: "preparing" })], total: 1 });
    const { user } = setup();
    await openBoard(user);
    await openActions(user, "准备中");
    const action = screen.getByRole("menuitem", { name: "清理" });
    expect(action.getAttribute("aria-disabled")).toBe("true");
    await user.click(action);
    expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
  });
  it("403后不显示旧列表，也不冒充成功空态", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("曾有权限")], total: 1 });
    const { user } = setup();
    const panel = await openBoard(user);
    await within(panel).findByRole("article", { name: "曾有权限" });
    vi.mocked(workbenchApi.getProjectWorkbenchEvents).mockRejectedValue(new ApiClientError(403, "forbidden", "forbidden", null));
    expect(await screen.findByRole("alert", {}, { timeout: 2000 })).toBeTruthy();
    expect(screen.queryByText(/还没有 Thread/)).toBeNull();
    expect(screen.queryByRole("article")).toBeNull();
    expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
  });
  it("失权关闭清理并隐藏旧派发，恢复后等待新派发结果", async () => {
    const operation: api.ThreadDispatchOperation = { id: "old", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: "main-1", workItemId: "old-work", operationRevision: 1, revision: 1, requestSha256: "sha", phase: "awaiting_approval", title: "旧派发" };
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("曾有权限")], total: 1 });
    vi.mocked(api.listChatProjectDispatches).mockResolvedValueOnce([operation]);
    const { user, client } = setup();
    await openBoard(user);
    await screen.findByRole("button", { name: /旧派发/ });
    await openCleanup(user, "曾有权限");
    expect(screen.getByRole("alertdialog")).toBeTruthy();
    vi.mocked(workbenchApi.getProjectWorkbenchEvents).mockRejectedValue(new ApiClientError(403, "forbidden", "forbidden", null));
    await screen.findByRole("alert", {}, { timeout: 2000 });
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(screen.queryByText(/旧派发/)).toBeNull();
    expect(client.getQueryData(["chat-project-dispatches", project.workspaceId, "cloud", project.id, "main-1"])).toEqual([operation]);
    let resolveDispatch!: (operations: api.ThreadDispatchOperation[]) => void;
    vi.mocked(api.listChatProjectDispatches).mockImplementation(() => new Promise(resolve => { resolveDispatch = resolve; }));
    vi.mocked(workbenchApi.getProjectWorkbenchEvents).mockResolvedValue({ schemaVersion: 1, scope: workbenchSnapshot([]).scope, events: [], nextCursor: 0, watermark: 0, resetRequired: false });
    await user.click(screen.getByRole("button", { name: "重新检查访问权限" }));
    await screen.findByRole("article", { name: "曾有权限" });
    expect(screen.queryByText(/旧派发/)).toBeNull();
    await act(async () => resolveDispatch([{ ...operation, id: "new", title: "新派发" }]));
    expect(await screen.findByRole("button", { name: /新派发/ })).toBeTruthy();
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });
  it("加载与失败不冒充空态，可显式重试", async () => {
    let reject!: (error: Error) => void;
    vi.mocked(api.listChatProjectThreads).mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail; }));
    const { user } = setup();
    await openBoard(user);
    expect(screen.getByRole("status").textContent).toContain("正在加载");
    expect(screen.queryByText(/还没有 Thread/)).toBeNull();
    await act(async () => reject(new Error("network")));
    expect(await screen.findByRole("alert")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText(/还没有 Thread/)).toBeTruthy();
    expect(api.listChatProjectThreads).toHaveBeenCalledTimes(2);
  });
  it("旧服务保守分组，不把历史验收当作当前目标已完成", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("空线程"), thread("运行", { activeTurnCount: 1, lastTurnStatus: "running" }), thread("成功", { lastTurnStatus: "succeeded" }), thread("已验收", { lastTurnStatus: "succeeded", reviewStatus: "accepted" }), thread("失败", { lastTurnStatus: "failed" }), thread("重跑", { activeTurnCount: 1, lastTurnStatus: "queued", reviewStatus: "accepted" })], total: 6 });
    const { user } = setup();
    await openBoard(user);
    await screen.findByRole("article", { name: "空线程" });
    await user.click(screen.getByRole("button", { name: "总览选项" }));
    await user.click(screen.getByRole("menuitem", { name: "看板" }));
    const todo = screen.getByRole("region", { name: /待开始/ });
    expect(within(todo).getByRole("article", { name: "空线程" })).toBeTruthy();
    expect(within(todo).getByRole("article", { name: "重跑" })).toBeTruthy();
    expect(within(screen.getByRole("region", { name: /推进中/ })).getByRole("article", { name: "运行" })).toBeTruthy();
    expect(within(screen.getByRole("region", { name: /等待\/受阻/ })).getByText("执行失败")).toBeTruthy();
    const review = screen.getByRole("region", { name: /待验收/ });
    expect(within(review).getByRole("article", { name: "成功" })).toBeTruthy();
    expect(within(within(review).getByRole("article", { name: "成功" })).getByText("待验收")).toBeTruthy();
    expect(within(within(review).getByRole("article", { name: "成功" })).queryByText("执行成功")).toBeNull();
    expect(within(review).getByRole("article", { name: "已验收" })).toBeTruthy();
    expect(within(screen.getByRole("region", { name: /已完成/ })).queryByRole("article")).toBeNull();
  });
  it.each([false, true])("兼容入口显式交接Thread且常驻面板保留 workspace=%s", async workspace => {
    const target = thread();
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [target], total: 1 });
    const { user, onOpenThread } = setup();
    await openBoard(user);
    await screen.findByRole("article", { name: target.title });
    await openActions(user, target.title);
    await user.click(screen.getByRole("menuitem", { name: workspace ? "工作空间" : "进入聊天" }));
    expect(onOpenThread).toHaveBeenCalledWith(target, workspace);
    expect(screen.getByRole("region", { name: "持续目标 的 Threads" })).toBeTruthy();
  });
  it("常驻面板不因Escape或外部点击关闭，显式关闭回到入口", async () => {
    const { user } = setup();
    const board = await openBoard(user);
    expect(document.querySelector('[data-slot="dialog-overlay"]')).toBeNull();
    await user.keyboard("{Escape}");
    expect(board.isConnected).toBe(true);
    await user.click(screen.getByRole("button", { name: "外部操作" }));
    expect(board.isConnected).toBe(true);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "外部操作" }));
    await user.click(screen.getByRole("button", { name: "关闭持续目标 的 Threads" }));
    expect(screen.queryByRole("region", { name: "持续目标 的 Threads" })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Threads" }));
  });
  it("清理确认的 Escape 只关闭子层并保留看板", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user);
    expect(screen.getByRole("alertdialog", { name: "清理 thread-1？" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(screen.getByRole("region", { name: "持续目标 的 Threads" })).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "更多操作：thread-1" })));
  });
  it.each(["queued", "running"] as const)("%s 禁止清理，不把已验收覆盖活跃状态", async status => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("活动线程", { lastTurnStatus: status, activeTurnCount: 1, reviewStatus: "accepted" })], total: 1 });
    const { user } = setup();
    await openBoard(user);
    await screen.findByRole("article", { name: "活动线程" });
    await openActions(user, "活动线程");
    const button = screen.getByRole("menuitem", { name: "清理" });
    expect(button.getAttribute("aria-disabled") === "true").toBe(true);
    await user.click(button);
    expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });
  it("清理取消不写入，false rev1冲突后显式重查rev3再确认force", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("thread-1", { revision: 1 })], total: 1 });
    vi.mocked(api.cleanupChatProjectThread).mockRejectedValueOnce(new ApiClientError(409, "chat.conflict", "dirty", null));
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user);
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
    await openCleanup(user);
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    expect(await screen.findByText(/Thread 可能仍在运行/)).toBeTruthy();
    expect(api.cleanupChatProjectThread).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 1, discardChanges: false, conversationId: "thread-1" }));
    expect(screen.getByRole("checkbox").getAttribute("aria-checked")).toBe("false");
    expect(screen.getByRole("button", { name: "确认清理" }).hasAttribute("disabled")).toBe(true);
    expect(api.getChatProjectThread).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "重新检查" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "确认清理" }).hasAttribute("disabled")).toBe(false));
    expect(api.getChatProjectThread).toHaveBeenCalledWith(project.workspaceId, project.id, "thread-1");
    expect(screen.queryByText(/Thread 可能仍在运行/)).toBeNull();
    expect(screen.getByRole("checkbox").getAttribute("aria-checked")).toBe("false");
    expect(api.cleanupChatProjectThread).toHaveBeenCalledOnce();
    await user.click(screen.getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    await waitFor(() => expect(api.cleanupChatProjectThread).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.cleanupChatProjectThread).mock.calls[1][0]).toMatchObject({ discardChanges: true, conversationId: "thread-1", expectedRevision: 3 });
    expect(await screen.findByText(/Thread 已清理/)).toBeTruthy();
    await waitFor(() => expect(workbenchApi.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(3));
  });
  it("重新检查失败不更新版本、不允许强制清理，取消没有新写入", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    vi.mocked(api.cleanupChatProjectThread).mockRejectedValueOnce(new ApiClientError(409, "chat.conflict", "dirty", null));
    vi.mocked(api.getChatProjectThread).mockRejectedValueOnce(new Error("read failed"));
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user);
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    await user.click(await screen.findByRole("button", { name: "重新检查" }));
    expect(await screen.findByText(/重新检查失败，确认版本未更新/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "确认清理" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("checkbox").hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(api.cleanupChatProjectThread).toHaveBeenCalledOnce();
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });
  it.each(["queued", "running"] as const)("显式重新检查读到%s，显示真实状态并禁止确认", async status => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    vi.mocked(api.cleanupChatProjectThread).mockRejectedValueOnce(new ApiClientError(409, "chat.conflict", "conflict", null));
    vi.mocked(api.getChatProjectThread).mockResolvedValue(thread("thread-1", { revision: 7, activeTurnCount: 1, lastTurnStatus: status }));
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user);
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    await user.click(await screen.findByRole("button", { name: "重新检查" }));
    const confirm = screen.getByRole("alertdialog");
    expect(await within(confirm).findByText(status === "queued" ? "排队中" : "执行中")).toBeTruthy();
    expect(within(confirm).getByRole("button", { name: "确认清理" }).hasAttribute("disabled")).toBe(true);
    expect(api.cleanupChatProjectThread).toHaveBeenCalledOnce();
  });
  it("显式重查固定原Thread且重置已有丢弃确认，不自动重发清理", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    vi.mocked(api.cleanupChatProjectThread).mockRejectedValueOnce(new ApiClientError(409, "chat.conflict", "conflict", null));
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user);
    await user.click(screen.getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    await screen.findByRole("button", { name: "重新检查" });
    await publishThreads([thread("其他Thread", { revision: 99 })]);
    await user.click(screen.getByRole("button", { name: "重新检查" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "确认清理" }).hasAttribute("disabled")).toBe(false));
    expect(api.getChatProjectThread).toHaveBeenCalledWith(project.workspaceId, project.id, "thread-1");
    expect(screen.getByRole("checkbox").getAttribute("aria-checked")).toBe("false");
    expect(api.cleanupChatProjectThread).toHaveBeenCalledOnce();
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(api.cleanupChatProjectThread).toHaveBeenCalledOnce();
  });
  it("列表刷新不更换确认中的目标或revision", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("目标A")], total: 1 });
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user, "目标A");
    await publishThreads([thread("目标B", { revision: 9 })]);
    expect(screen.getByRole("alertdialog", { name: "清理 目标A？" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    await waitFor(() => expect(api.cleanupChatProjectThread).toHaveBeenCalledWith(expect.objectContaining({ conversationId: "目标A", expectedRevision: 4, discardChanges: false })));
  });
  it("已清理历史仍可进入聊天和快照，不再提供清理", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("历史", { state: "cleaned", lastTurnStatus: "succeeded" })], total: 1 });
    const { user } = setup();
    await openBoard(user);
    const card = await screen.findByRole("article", { name: "历史" });
    expect(within(card).getByText("已清理 · 只读快照")).toBeTruthy();
    await openActions(user, "历史");
    expect(screen.getByRole("menuitem", { name: "聊天记录" })).toBeTruthy();
    expect(screen.getByRole("menuitem", { name: "工作空间快照" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "清理" })).toBeNull();
  });
  it("确认期间出现真实queued状态后禁用清理，仍不更换原目标", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user);
    const changed = workbenchSnapshot([thread("thread-1", { activeTurnCount: 1, lastTurnStatus: "queued", revision: 5 })]);
    changed.watermark = 1;
    vi.mocked(workbenchApi.getProjectWorkbenchEvents).mockImplementation(async (_input, afterCursor) => ({ schemaVersion: 1, scope: changed.scope, events: afterCursor === 0 ? [{ schemaVersion: 1, scopeKey: changed.scope.key, projectSequence: 1, eventId: "queued", type: "thread.changed", occurredAt: changed.observedAt, causationId: "test", snapshot: changed }] : [], nextCursor: afterCursor === 0 ? 1 : afterCursor, watermark: 1, resetRequired: false }));
    await waitFor(() => expect(screen.getByRole("button", { name: "确认清理" }).hasAttribute("disabled")).toBe(true), { timeout: 3000 });
    expect(screen.getByText(/Thread 状态已变化/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
  });
  it("导航交接后的新页面焦点不会被看板恢复流程抢回", async () => {
    const target = thread();
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [target], total: 1 });
    const { user, onOpenThread } = setup();
    const heading = document.createElement("h1");
    heading.tabIndex = -1;
    document.body.append(heading);
    onOpenThread.mockImplementation(() => heading.focus());
    await openBoard(user);
    await user.click(within(await screen.findByRole("article", { name: target.title })).getByRole("button", { name: new RegExp(`^${target.title}`) }));
    await waitFor(() => expect(onOpenThread).toHaveBeenCalledOnce());
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(document.activeElement).toBe(heading);
    heading.remove();
  });
  it("清理请求中禁止重复提交和Escape，失败仍保留确认供重试", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread()], total: 1 });
    let reject!: (error: Error) => void;
    vi.mocked(api.cleanupChatProjectThread).mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail; }));
    const { user } = setup();
    await openBoard(user);
    await openCleanup(user);
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    expect(screen.getByRole("button", { name: "正在清理…" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog")).toBeTruthy();
    expect(api.cleanupChatProjectThread).toHaveBeenCalledOnce();
    await act(async () => reject(new Error("network")));
    expect(await screen.findByText(/清理失败，历史仍保留/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "确认清理" }));
    await waitFor(() => expect(api.cleanupChatProjectThread).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.cleanupChatProjectThread).mock.calls[1][0]).toEqual(vi.mocked(api.cleanupChatProjectThread).mock.calls[0][0]);
  });
  it("切换项目关闭旧草稿与清理确认，查询和动作不串项目", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread("旧Thread")], total: 1 });
    const { user, client, view, props } = setup();
    await openBoard(user);
    await openCleanup(user, "旧Thread");
    view.rerender(<QueryClientProvider client={client}><ProjectThreadsBoard {...props} project={{ ...project, id: "project-2", name: "另一个项目" }} /></QueryClientProvider>);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Threads" }));
    expect(api.listChatProjectThreads).toHaveBeenLastCalledWith(project.workspaceId, "project-2", { kind: "cloud" });
  });
});


it("普通讨论关闭后刷新正式workbench，并沿用归档筛选查看与重新打开", async () => {
  let target = thread("讨论", { kind: "discussion", source: "user", activeTurnCount: 1, lastTurnStatus: "running", reviewStatus: undefined });
  vi.mocked(api.listChatProjectThreads).mockImplementation(async () => ({ items: [target], total: 1 }));
  vi.mocked(archiveChatProjectThread).mockImplementation(async input => { target = { ...target, archived: input.archived, revision: target.revision + 1 }; return target; });
  const { user } = setup(); await openBoard(user);
  await openActions(user, "讨论");
  expect(screen.queryByRole("menuitem", { name: "清理" })).toBeNull();
  await user.click(screen.getByRole("menuitem", { name: "关闭会话" }));
  await waitFor(() => expect(screen.queryByRole("article", { name: "讨论" })).toBeNull());
  expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
  expect(api.cancelChatProjectDispatch).not.toHaveBeenCalled();
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("button", { name: "筛选" }));
  await user.click(screen.getByRole("combobox", { name: "归档范围" }));
  await user.click(screen.getByRole("option", { name: "已归档" }));
  await screen.findByRole("article", { name: "讨论" });
  await openActions(user, "讨论");
  await user.click(screen.getByRole("menuitem", { name: "重新打开" }));
  await waitFor(() => expect(screen.queryByRole("article", { name: "讨论" })).toBeNull());
});

it("没有主会话时只读取真实讨论列表，归档筛选可找到讨论并重新打开", async () => {
  let discussion = thread("无主会话讨论", { kind: "discussion", source: "user", parentConversationId: "", archived: true, reviewStatus: undefined });
  vi.mocked(api.listChatProjectThreads).mockImplementation(async () => ({ items: [discussion], total: 1 }));
  vi.mocked(archiveChatProjectThread).mockImplementation(async input => { discussion = { ...discussion, archived: input.archived, revision: discussion.revision + 1 }; return discussion; });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><ProjectThreadsPanel workspaceId={project.workspaceId} project={{ ...project, mainConversationId: undefined }} conversationId="" onOpenThread={vi.fn()} onClose={vi.fn()} /></QueryClientProvider>);
  const user = userEvent.setup();
  await waitFor(() => expect(api.listChatProjectThreads).toHaveBeenCalledWith(project.workspaceId, project.id, { kind: "cloud" }));
  expect(screen.queryByRole("article", { name: discussion.title })).toBeNull();
  await user.click(screen.getByRole("button", { name: "筛选" }));
  await user.click(screen.getByRole("combobox", { name: "归档范围" }));
  await user.click(screen.getByRole("option", { name: "已归档" }));
  await screen.findByRole("article", { name: discussion.title });
  await openActions(user, discussion.title);
  await user.click(screen.getByRole("menuitem", { name: "重新打开" }));
  await waitFor(() => expect(screen.queryByRole("article", { name: discussion.title })).toBeNull());
  expect(archiveChatProjectThread).toHaveBeenCalledWith(expect.objectContaining({ conversationId: discussion.id, archived: false, expectedRevision: 4 }), { kind: "cloud" });
  expect(workbenchApi.getProjectWorkbenchSnapshot).not.toHaveBeenCalled();
  expect(workbenchApi.getProjectWorkbenchEvents).not.toHaveBeenCalled();
  expect(api.listChatProjectDispatches).not.toHaveBeenCalled();
  expect(api.createChatProjectThread).not.toHaveBeenCalled();
  expect(api.cleanupChatProjectThread).not.toHaveBeenCalled();
});

it("PR页签在没有正文链接时展示持久发布回执并返回来源Thread", async () => {
  const target = thread();
  vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [target], total: 1 });
  vi.mocked(runtimeApi.getChatConversation).mockResolvedValue({ conversation: { id: target.id, userId: "user-1", title: target.title, createdAt: project.createdAt, updatedAt: project.updatedAt, threadId: target.id, parentConversationId: "main-1", workspaceId: project.workspaceId, projectId: project.id }, messages: [], events: [{ type: "thread.publication", cursor: 1, sequence: 1, turnId: "turn-1", occurredAt: project.updatedAt, data: { threadId: target.id, provider: "github", number: 12, title: "受管发布PR", url: "https://github.com/org/repo/pull/12", branch: "skybot/thread-1", baseBranch: "develop" } }] } as Awaited<ReturnType<typeof runtimeApi.getChatConversation>>);
  const { user, onOpenThread } = setup();
  const panel = await openBoard(user);
  await within(panel).findByRole("article", { name: target.title });
  await user.click(within(panel).getByRole("tab", { name: "PR" }));
  expect((await within(panel).findByRole("link", { name: "受管发布PR" })).getAttribute("href")).toBe("https://github.com/org/repo/pull/12");
  expect(within(panel).getByText("skybot/thread-1 → develop")).toBeTruthy();
  await user.click(within(panel).getByRole("button", { name: /↗ thread-1/ }));
  expect(onOpenThread).toHaveBeenCalledWith(target, false);
});

it("PR页签从持久Thread会话读取链接并打开来源Thread", async () => {
  const target = thread();
  vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [target], total: 1 });
  vi.mocked(runtimeApi.getChatConversation).mockResolvedValue({ conversation: { id: target.id, threadId: target.id, parentConversationId: "main-1", workspaceId: project.workspaceId, projectId: project.id }, messages: [{ id: "message-1", conversationId: target.id, role: "assistant", text: "[协议PR](https://github.com/org/repo/pull/12)" }] } as Awaited<ReturnType<typeof runtimeApi.getChatConversation>>);
  const { user, onOpenThread } = setup();
  const panel = await openBoard(user);
  await within(panel).findByRole("article", { name: target.title });
  expect(runtimeApi.getChatConversation).not.toHaveBeenCalled();
  await user.click(within(panel).getByRole("tab", { name: "PR" }));
  const link = await within(panel).findByRole("link", { name: "协议PR" });
  expect(within(panel).getAllByRole("button", { name: "刷新列表" })).toHaveLength(1);
  expect(within(panel).queryByRole("button", { name: "总览选项" })).toBeNull();
  expect(link.getAttribute("href")).toBe("https://github.com/org/repo/pull/12");
  expect(runtimeApi.getChatConversation).toHaveBeenCalledWith(project.workspaceId, target.id, { kind: "cloud" });
  await user.click(within(panel).getByRole("button", { name: /↗ thread-1/ }));
  expect(onOpenThread).toHaveBeenCalledWith(target, false);
});

it("巡检模式对齐 B1：两行紧凑工具栏、7个计数芯片、常驻搜索与仓库筛选、键盘巡检及行内操作", async () => {
  const blocked = thread("th-blocked", {
    title: "阻塞项",
    runtimeId: "pi",
    modelRef: { gatewayId: "models", model: "claude-4.5-sonnet" },
    repositories: [{ path: "gw", name: "fusion-gateway", worktreePath: "/wt/gw" }],
    overview: { boardColumn: "blocked", executionState: "waiting_input", blocker: { owner: "user", reason: "等待决策" } },
  });
  const review = thread("th-review", {
    title: "待验收项",
    runtimeId: "codex",
    repositories: [{ path: "ui", name: "fusion-console", worktreePath: "/wt/ui" }],
    overview: { boardColumn: "review", reviewState: "pending" },
  });
  const running = thread("th-run", {
    title: "运行中项",
    activeTurnCount: 1,
    overview: { boardColumn: "progress", executionState: "running" },
  });
  vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [blocked, review, running], total: 3 });
  vi.mocked(archiveChatProjectThread).mockResolvedValue({ ...blocked, archived: true });
  const onOpenThread = vi.fn();
  const onNewDiscussion = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={client}>
      <ProjectThreadsPanel
        triageMode
        hideClose
        workspaceId={project.workspaceId}
        project={project}
        conversationId="main-1"
        onOpenThread={onOpenThread}
        onNewDiscussion={onNewDiscussion}
        onClose={vi.fn()}
      />
    </QueryClientProvider>,
  );

  await screen.findByRole("button", { name: /全部活跃.*3/ });
  const panel = await screen.findByRole("region", { name: "持续目标 的 Threads" });
  expect(within(panel).queryByRole("tab", { name: /^Threads/ })).toBeNull();
  const chips = within(panel).getByRole("group", { name: "筛选" });
  expect(within(chips).getByRole("button", { name: /全部活跃.*3/ })).toBeTruthy();
  expect(within(chips).getByRole("button", { name: /需我处理.*2/ })).toBeTruthy();
  expect(within(chips).getByRole("button", { name: /运行\/排队.*1/ })).toBeTruthy();
  expect(within(chips).getByRole("button", { name: /待验收.*1/ })).toBeTruthy();
  expect(within(chips).getByRole("button", { name: /受阻\/失败.*1/ })).toBeTruthy();
  expect(within(panel).getByRole("textbox", { name: "搜索 Thread" })).toBeTruthy();
  expect(within(panel).getByRole("combobox", { name: "筛选仓库" })).toBeTruthy();

  const inspector = await within(panel).findByLabelText("Thread 信息");
  expect(within(inspector).getByRole("heading", { name: "阻塞项" })).toBeTruthy();
  expect(onOpenThread).not.toHaveBeenCalled();

  await user.keyboard("{ArrowDown}");
  expect(within(inspector).getByRole("heading", { name: "待验收项" })).toBeTruthy();
  await user.keyboard("{ArrowUp}");
  expect(within(inspector).getByRole("heading", { name: "阻塞项" })).toBeTruthy();

  await user.click(within(panel).getByRole("button", { name: /^待验收项/ }));
  expect(within(inspector).getByRole("heading", { name: "待验收项" })).toBeTruthy();
  expect(onOpenThread).not.toHaveBeenCalled();

  await user.click(within(inspector).getByRole("button", { name: /在标签页打开对话/ }));
  expect(onOpenThread).toHaveBeenCalledWith(review, false);

  await user.click(within(panel).getByRole("button", { name: "新建讨论" }));
  expect(onNewDiscussion).toHaveBeenCalledOnce();

  await user.click(within(chips).getByRole("button", { name: /需我处理/ }));
  expect(within(panel).queryByRole("article", { name: "运行中项" })).toBeNull();
  expect(within(panel).getByRole("article", { name: "阻塞项" })).toBeTruthy();

  await user.click(within(panel).getByRole("button", { name: "批量操作" }));
  await user.click(within(panel).getByRole("checkbox", { name: "选择 阻塞项" }));
  await user.click(within(panel).getByRole("button", { name: "批量归档" }));
  await waitFor(() => expect(archiveChatProjectThread).toHaveBeenCalledWith(expect.objectContaining({ conversationId: "th-blocked", archived: true }), { kind: "cloud" }));
});
