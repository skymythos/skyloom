// @vitest-environment jsdom
import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider, onlineManager, focusManager } from "@tanstack/react-query";
import { ConsoleStateProvider, ConsoleStateVisibility } from "../components/console-state-provider";
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import * as api from "../api/project-workbench";
import * as projectApi from "../api/chat-projects";
import { ProjectThreadsPanel } from "../components/project-threads-board";
import { applyWorkbenchEvents, useProjectWorkbench, WorkbenchResetRequired } from "./use-project-workbench";

vi.mock("../api/project-workbench", async importOriginal => {
  const actual = await importOriginal<typeof import("../api/project-workbench")>();
  return { ...actual, getProjectWorkbenchSnapshot: vi.fn(), getProjectWorkbenchEvents: vi.fn() };
});
vi.mock("../api/chat-projects", async importOriginal => ({ ...await importOriginal<typeof import("../api/chat-projects")>(), listChatProjectDispatches: vi.fn() }));
const input: api.WorkbenchScopeInput = { workspaceId: "workspace", projectId: "project", parentConversationId: "main", environment: { kind: "cloud" } };
function snapshot(watermark: number, projectId = "project"): api.WorkbenchSnapshot {
  const zero = { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "unknown" };
  const cost = { currency: "USD", status: "unknown" as const, knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" };
  return { schemaVersion: 1, scope: { key: `workspace:${projectId}:main:1`, workspaceId: "workspace", projectId, parentConversationId: "main", runtimeGeneration: 1 }, watermark, sourceCursor: watermark, observedAt: "2026-10-20T00:00:00Z", stale: false, threads: [], workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: "2026-10-20T00:00:00Z" }, analytics: { from: null, to: null, observedAt: "2026-10-20T00:00:00Z", cost, acceptedCost: cost, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: { queued: zero, executing: zero, blocked: zero, awaitingReview: zero }, threads: [] } };
}
function batch(base: api.WorkbenchSnapshot, events: api.WorkbenchEvent[], cursor: number): api.WorkbenchEvents {
  return { schemaVersion: 1, scope: base.scope, events, nextCursor: cursor, watermark: cursor, resetRequired: false };
}
function event(base: api.WorkbenchSnapshot, sequence: number, changed?: api.WorkbenchSnapshot): api.WorkbenchEvent {
  return { schemaVersion: 1, scopeKey: base.scope.key, projectSequence: sequence, eventId: String(sequence), type: "thread.changed", occurredAt: base.observedAt, causationId: "test", snapshot: changed };
}
beforeEach(() => { vi.resetAllMocks(); vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(snapshot(2)); });
afterEach(() => { cleanup(); vi.useRealTimers(); });

it("连续事件替换投影，重复事件丢弃，缺口和未知 schema 重取快照", () => {
  const first = snapshot(2);
  const changed = snapshot(3);
  changed.capacity.projectBusy = 1;
  const applied = applyWorkbenchEvents(first, 2, batch(first, [event(first, 2), event(first, 3, changed)], 3), input);
  expect(applied).toEqual({ snapshot: changed, cursor: 3 });
  expect(() => applyWorkbenchEvents(first, 2, batch(first, [event(first, 4)], 4), input)).toThrow(WorkbenchResetRequired);
  expect(() => applyWorkbenchEvents(first, 2, { ...batch(first, [], 2), schemaVersion: 2 }, input)).toThrow(WorkbenchResetRequired);
  expect(() => applyWorkbenchEvents(first, 2, { ...batch(first, [], 2), resetRequired: true }, input)).toThrow(WorkbenchResetRequired);
  expect(() => applyWorkbenchEvents(first, 2, { ...batch(first, [event(first, 3)], 3), scope: snapshot(2, "other").scope }, input)).toThrow(WorkbenchResetRequired);
  expect(() => applyWorkbenchEvents(first, 2, { ...batch(first, [event(first, 2)], 2), watermark: 3 }, input)).toThrow(WorkbenchResetRequired);
  expect(() => applyWorkbenchEvents(first, 2, batch(first, [event(first, 3)], 3), input)).toThrow(WorkbenchResetRequired);
});

it.each([false, true])("追赶多页事件时只移动游标，追平后才替换快照和过期状态（原过期 %s）", async stale => {
  vi.useFakeTimers();
  const first = { ...snapshot(2), stale };
  const latest = { ...snapshot(103), stale: !stale };
  const page = Array.from({ length: 100 }, (_, i) => event(first, i + 3, i === 99 ? snapshot(102) : undefined));
  vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(first);
  vi.mocked(api.getProjectWorkbenchEvents)
    .mockResolvedValueOnce({ ...batch(first, page, 102), watermark: 103 })
    .mockResolvedValueOnce({ ...batch(first, [event(first, 103, snapshot(103))], 103), snapshot: latest });
  const { result } = renderHook(() => useProjectWorkbench(input));
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(result.current.snapshot).toBe(first);
  expect(result.current.loading).toBe(true);
  expect(result.current.stale).toBe(stale);
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(api.getProjectWorkbenchEvents).toHaveBeenLastCalledWith(input, 102, expect.any(AbortSignal));
  expect(result.current.snapshot).toBe(latest);
  expect(result.current.loading).toBe(false);
  expect(result.current.stale).toBe(!stale);
  expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(1);
});

it("空事件批次用同水位快照更新容量与统计，不推进业务游标", () => {
  const first = snapshot(2);
  const telemetry = snapshot(2);
  telemetry.capacity.busy = 3;
  telemetry.analytics.cost.knownAmountUsd = 1.25;
  const applied = applyWorkbenchEvents(first, 2, { ...batch(first, [], 2), snapshot: telemetry }, input);
  expect(applied).toEqual({ snapshot: telemetry, cursor: 2 });
  expect(() => applyWorkbenchEvents(first, 2, { ...batch(first, [], 2), snapshot: snapshot(3) }, input)).toThrow(WorkbenchResetRequired);
  expect(() => applyWorkbenchEvents(first, 2, { ...batch(first, [], 2), snapshot: snapshot(2, "other") }, input)).toThrow(WorkbenchResetRequired);
});

it("事件缺口自动重新获取快照并从新水位继续", async () => {
  vi.useFakeTimers();
  vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValueOnce(snapshot(2)).mockResolvedValueOnce(snapshot(8));
  vi.mocked(api.getProjectWorkbenchEvents).mockResolvedValueOnce(batch(snapshot(2), [event(snapshot(2), 4)], 4)).mockImplementation(async (_input, after) => batch(snapshot(8), [], after));
  const { result } = renderHook(() => useProjectWorkbench(input));
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  expect(result.current.snapshot?.watermark).toBe(2);
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(result.current.snapshot?.watermark).toBe(8);
  expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(2);
});

it("投影重置立即清空旧代次，重建失败后从 snapshot 重试并使用新游标", async () => {
  vi.useFakeTimers();
  const before = snapshot(2);
  const after = snapshot(9);
  after.scope = { ...after.scope, key: "workspace:project:main:2", runtimeGeneration: 2 };
  let reject!: (error: unknown) => void;
  vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValueOnce(before)
    .mockImplementationOnce(() => new Promise((_resolve, rejectSnapshot) => { reject = rejectSnapshot; }))
    .mockResolvedValueOnce({ ...before, stale: true, staleReason: "source_unavailable" })
    .mockResolvedValue(after);
  vi.mocked(api.getProjectWorkbenchEvents).mockResolvedValueOnce({ ...batch(after, [], 0), resetRequired: true })
    .mockImplementation(async (_input, cursor) => batch(after, [], cursor));
  const { result } = renderHook(() => useProjectWorkbench(input));
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  expect(result.current.snapshot).toBe(before);
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(result.current.snapshot).toBeUndefined();
  expect(result.current.loading).toBe(true);
  expect(api.getProjectWorkbenchEvents).toHaveBeenCalledWith(input, 2, expect.any(AbortSignal));
  await act(async () => reject(new ApiClientError(503, "unavailable", "retry", null)));
  expect(result.current.snapshot).toBeUndefined();
  expect(result.current.stale).toBe(false);
  await act(async () => { await vi.advanceTimersByTimeAsync(3000); });
  expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(3);
  expect(result.current.snapshot).toBeUndefined();
  await act(async () => { await vi.advanceTimersByTimeAsync(3000); });
  expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(4);
  expect(api.getProjectWorkbenchEvents).toHaveBeenCalledTimes(1);
  expect(result.current.snapshot).toBe(after);
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(api.getProjectWorkbenchEvents).toHaveBeenLastCalledWith(input, 9, expect.any(AbortSignal));
});

it.each([
  [401, "unauthorized", true], [404, "not_found", true], [409, "generation_conflict", false],
  [502, "chat.workbench_invalid_scope", false], [502, "chat.workbench_invalid_threads", false],
] as const)("legacy %s %s 清空已拒绝快照，临时重试失败时保持隐藏", async (status, code, accessLost) => {
  vi.useFakeTimers();
  vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValueOnce(snapshot(2)).mockRejectedValue(new Error("temporary failure"));
  vi.mocked(api.getProjectWorkbenchEvents).mockRejectedValue(new ApiClientError(status, code, "denied", null));
  const { result } = renderHook(() => useProjectWorkbench(input));
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  expect(result.current.snapshot?.watermark).toBe(2);
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(result.current.snapshot).toBeUndefined();
  expect(result.current.stale).toBe(false);
  expect(result.current.unauthorized).toBe(accessLost);
  if (accessLost) act(() => result.current.refresh());
  await act(async () => { await vi.advanceTimersByTimeAsync(accessLost ? 0 : 3000); });
  expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(2);
  expect(api.getProjectWorkbenchEvents).toHaveBeenCalledTimes(1);
  expect(result.current.snapshot).toBeUndefined();
  expect(result.current.stale).toBe(false);
});

it("非权限失败保留旧快照并标过期；失权清除快照与游标", async () => {
  vi.useFakeTimers();
  vi.mocked(api.getProjectWorkbenchEvents).mockRejectedValueOnce(new Error("offline")).mockRejectedValueOnce(new ApiClientError(403, "forbidden", "revoked", null));
  const { result } = renderHook(() => useProjectWorkbench(input));
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  expect(result.current.snapshot?.watermark).toBe(2);
  expect(result.current.stale).toBe(true);
  await act(async () => { await vi.advanceTimersByTimeAsync(3000); });
  expect(result.current.snapshot).toBeUndefined();
  expect(result.current.unauthorized).toBe(true);
  expect(api.getProjectWorkbenchEvents).toHaveBeenCalledTimes(2);
});

it("项目 scope 切换立即隐藏旧数据，旧请求不能覆盖新项目", async () => {
  let release!: (value: api.WorkbenchSnapshot) => void;
  vi.mocked(api.getProjectWorkbenchSnapshot).mockImplementation(input => input.projectId === "project" ? Promise.resolve(snapshot(2)) : new Promise(resolve => { release = resolve; }));
  const { result, rerender } = renderHook(({ value }) => useProjectWorkbench(value), { initialProps: { value: input } });
  await waitFor(() => expect(result.current.snapshot?.scope.projectId).toBe("project"));
  rerender({ value: { ...input, projectId: "other" } });
  await waitFor(() => expect(result.current.snapshot).toBeUndefined());
  await act(async () => release(snapshot(5, "other")));
  expect(result.current.snapshot?.scope.projectId).toBe("other");
});


describe("状态通知接管工作台读取", () => {
  let client: QueryClient;
  let mode: "notification" | "legacy";
  let version: string;
  let configEpoch: number;
  let online: boolean;
  let visible: boolean;
  const encoder = new TextEncoder();
  let sinks: Set<ReadableStreamDefaultController<Uint8Array>>;
  function emit(type: string, topics: string[] = [], extra: Record<string, unknown> = {}, target = sinks) {
    const payload = { epoch: "source", configEpoch: String(configEpoch), versions: { "chat.threads": version }, modes: { "chat.threads": mode }, topics, ...extra };
    for (const sink of target) sink.enqueue(encoder.encode(`id: fixture-${version}\nevent: ${type}\ndata: ${JSON.stringify({ eventId: `fixture-${version}`, resourceId: "", revision: version, type, payload })}\n\n`));
  }
  async function tick(ms = 0) { await act(async () => { await vi.advanceTimersByTimeAsync(ms); }); }
  function wrapper({ children }: { children: ReactNode }) { return <QueryClientProvider client={client}><ConsoleStateProvider userId="user" workspaceId="workspace"><ConsoleStateVisibility visible={visible}>{children}</ConsoleStateVisibility></ConsoleStateProvider></QueryClientProvider>; }
  beforeEach(() => {
    vi.useFakeTimers(); vi.spyOn(Math, "random").mockReturnValue(0.5);
    mode = "notification"; version = "1"; configEpoch = 1; online = true; visible = true; sinks = new Set();
    onlineManager.setOnline(true); focusManager.setFocused(true);
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "visible" });
    Object.defineProperty(navigator, "onLine", { configurable: true, get: () => online });
    client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
    vi.mocked(api.getProjectWorkbenchEvents).mockImplementation(async (_input, after) => batch(snapshot(after), [], after));
    vi.stubGlobal("fetch", vi.fn(async (_url, init) => new Response(new ReadableStream<Uint8Array>({ start(controller) {
      sinks.add(controller);
      queueMicrotask(() => { if (sinks.has(controller)) emit("state.ready", [], {}, new Set([controller])); });
      init?.signal?.addEventListener("abort", () => { if (sinks.delete(controller)) controller.close(); }, { once: true });
    } }), { headers: { "Content-Type": "text/event-stream" } })));
    setInterval(() => { for (const sink of sinks) sink.enqueue(encoder.encode(": keep-alive\n\n")); }, 15_000);
  });
  afterEach(() => { cleanup(); client.clear(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });
  it("通知模式快照失权时真实面板清除旧行并保留失败与恢复入口", async () => {
    const project: projectApi.ChatProject = { id: "project", workspaceId: "workspace", userId: "user", name: "权限回归", rootPath: "/project", archived: false, revision: 1, createdAt: "2026-10-20T00:00:00Z", updatedAt: "2026-10-20T00:00:00Z" };
    const initial = snapshot(2);
    initial.threads = [{ id: "old-thread", workspaceId: "workspace", projectId: "project", parentConversationId: "main", name: "old-thread", title: "失权前可见", objective: "目标", context: { project, memories: [] }, repositories: [], state: "active", rootPath: "/thread", activeTurnCount: 0, revision: 1, createdAt: project.createdAt, updatedAt: project.updatedAt }];
    vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(initial);
    vi.mocked(projectApi.listChatProjectDispatches).mockResolvedValue([]);
    render(<ProjectThreadsPanel workspaceId="workspace" project={project} conversationId="main" environment={{ kind: "cloud" }} onOpenThread={vi.fn()} onClose={vi.fn()} />, { wrapper });
    await tick(1_001);
    expect(screen.getByRole("article", { name: "失权前可见" })).toBeTruthy();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockRejectedValue(new ApiClientError(403, "forbidden", "revoked", null));
    version = "2"; act(() => emit("state.changed", ["chat.threads"])); await tick(1_001);
    expect(screen.queryByRole("article", { name: "失权前可见" })).toBeNull();
    expect(screen.getByRole("alert").textContent).toContain("访问权限已变更");
    const recover = screen.getByRole("button", { name: "重新检查访问权限" });
    expect(screen.queryByText("还没有 Thread。在主会话中描述目标，Agent 会按需自动派发 Thread。")).toBeNull();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockRejectedValue(new ApiClientError(503, "unavailable", "retry", null));
    fireEvent.click(recover); await tick(1_001);
    expect(screen.queryByRole("article", { name: "失权前可见" })).toBeNull();
    let release!: (value: api.WorkbenchSnapshot) => void;
    vi.mocked(api.getProjectWorkbenchSnapshot).mockImplementation(() => new Promise(resolve => { release = resolve; }));
    fireEvent.click(screen.getByRole("button", { name: "重试" })); await tick(1_001);
    expect(screen.queryByRole("article", { name: "失权前可见" })).toBeNull();
    const fresh = { ...initial, watermark: 3, threads: initial.threads.map(thread => ({ ...thread, title: "新权限已确认" })) };
    await act(async () => release(fresh)); await tick(1);
    expect(screen.getByRole("article", { name: "新权限已确认" })).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });
  it("notification 空闲五分钟无 events/snapshot GET，threads 通知只拉一次快照", async () => {
    const { result } = renderHook(() => useProjectWorkbench(input), { wrapper }); await tick(1_001);
    expect(result.current.snapshot?.watermark).toBe(2);
    vi.mocked(api.getProjectWorkbenchSnapshot).mockClear(); vi.mocked(api.getProjectWorkbenchEvents).mockClear();
    await tick(300_000);
    expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled(); expect(api.getProjectWorkbenchSnapshot).not.toHaveBeenCalled();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(snapshot(9)); version = "2"; emit("state.changed", ["chat.threads"]); await tick(1_001);
    expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(1); expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled();
    expect(result.current.snapshot?.watermark).toBe(9);
  });
  it("legacy 仍增量轮询，模式翻转保留快照并从最后游标恢复", async () => {
    mode = "legacy";
    const { result } = renderHook(() => useProjectWorkbench(input), { wrapper }); await tick(3_001);
    expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(1); expect(api.getProjectWorkbenchEvents).toHaveBeenCalledTimes(3);
    mode = "notification"; configEpoch++; act(() => emit("state.mode"));
    expect(result.current.snapshot?.watermark).toBe(2);
    await tick(1_001); vi.mocked(api.getProjectWorkbenchEvents).mockClear();
    await tick(5_000); expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled();
    mode = "legacy"; configEpoch++; act(() => emit("state.mode")); await tick();
    expect(result.current.snapshot?.watermark).toBe(2);
    expect(api.getProjectWorkbenchEvents).toHaveBeenCalledWith(input, 2, expect.any(AbortSignal));
  });
  it("通知 Pull 临时失败保留旧快照，后续通知恢复；撤权清理可见数据", async () => {
    const { result } = renderHook(() => useProjectWorkbench(input), { wrapper }); await tick(1_001);
    vi.mocked(api.getProjectWorkbenchSnapshot).mockRejectedValueOnce(new Error("temporarily offline"));
    version = "2"; emit("state.changed", ["chat.threads"]); await tick(1_001);
    expect(result.current.snapshot?.watermark).toBe(2); expect(result.current.stale).toBe(true);
    vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(snapshot(7)); version = "3"; emit("state.changed", ["chat.threads"]); await tick(1_001);
    expect(result.current.snapshot?.watermark).toBe(7); expect(result.current.stale).toBe(false);
    vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValueOnce({ ...snapshot(9), watermark: -1 }); version = "4"; emit("state.changed", ["chat.threads"]); await tick(1_001);
    expect(result.current.snapshot).toBeUndefined(); expect(result.current.stale).toBe(false);
    vi.mocked(api.getProjectWorkbenchSnapshot).mockRejectedValueOnce(new ApiClientError(403, "forbidden", "revoked", null)); version = "5"; emit("state.changed", ["chat.threads"]); await tick(1_001);
    expect(result.current.snapshot).toBeUndefined(); expect(result.current.unauthorized).toBe(true);
    emit("state.access-revoked", [], { scope: "user" }); await tick();
    expect(result.current.snapshot).toBeUndefined(); expect(result.current.unauthorized).toBe(true);
  });
  it.each([
    [404, "not_found"], [409, "generation_conflict"], [502, "chat.workbench_invalid_scope"], [502, "chat.workbench_invalid_threads"],
  ] as const)("通知 %s %s 后重挂载和模式切换不能复用被拒绝的 Query 数据", async (status, code) => {
    let workbench!: ReturnType<typeof useProjectWorkbench>;
    function Probe() { workbench = useProjectWorkbench(input); return null; }
    const view = render(<Probe />, { wrapper }); await tick(1_001);
    expect(workbench.snapshot?.watermark).toBe(2);
    vi.mocked(api.getProjectWorkbenchSnapshot).mockRejectedValueOnce(new ApiClientError(status, code, "denied", null));
    version = "2"; emit("state.changed", ["chat.threads"]); await tick(1_001);
    expect(workbench.snapshot).toBeUndefined();
    expect(workbench.unauthorized).toBe(status === 404);
    expect(client.getQueryData(["chat-project-workbench", "workspace", "cloud", "project", "main"])).toBeNull();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockRejectedValue(new ApiClientError(503, "unavailable", "retry", null));
    act(() => workbench.refresh()); await tick(1_001);
    expect(workbench.snapshot).toBeUndefined();
    expect(workbench.stale).toBe(false);
    view.rerender(<></>);
    const calls = vi.mocked(api.getProjectWorkbenchSnapshot).mock.calls.length;
    view.rerender(<Probe />); await tick(1_001);
    expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(calls + 1);
    expect(workbench.snapshot).toBeUndefined();
    mode = "legacy"; configEpoch++; act(() => emit("state.mode")); await tick(1_001);
    expect(workbench.snapshot).toBeUndefined();
    expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(snapshot(8));
    act(() => workbench.refresh()); await tick(1_001);
    expect(workbench.snapshot?.watermark).toBe(8);
  });
  it("离线暂停两种读取，恢复握手按新水位拉快照", async () => {
    const { result } = renderHook(() => useProjectWorkbench(input), { wrapper }); await tick(1_001);
    online = false; window.dispatchEvent(new Event("offline")); await tick();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockClear(); vi.mocked(api.getProjectWorkbenchEvents).mockClear();
    await tick(90_000); expect(api.getProjectWorkbenchSnapshot).not.toHaveBeenCalled(); expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(snapshot(8)); version = "2";
    online = true; window.dispatchEvent(new Event("online")); await tick(1_001);
    expect(result.current.snapshot?.watermark).toBe(8); expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled();
  });
  it("CSS hidden 工作面暂停读取，恢复后仅刷新活跃快照", async () => {
    const { result, rerender } = renderHook(() => useProjectWorkbench(input), { wrapper }); await tick(1_001);
    visible = false; rerender(); await tick();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockClear(); vi.mocked(api.getProjectWorkbenchEvents).mockClear();
    version = "2"; emit("state.changed", ["chat.threads"]); await tick(10_000);
    expect(api.getProjectWorkbenchSnapshot).not.toHaveBeenCalled(); expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled();
    vi.mocked(api.getProjectWorkbenchSnapshot).mockResolvedValue(snapshot(8)); visible = true; rerender(); await tick(1_001);
    expect(result.current.snapshot?.watermark).toBe(8); expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(1);
  });
  it("通知读取期间切项目不显示旧快照，旧响应不能覆盖新项目", async () => {
    const { result, rerender } = renderHook(({ value }) => useProjectWorkbench(value), { initialProps: { value: input }, wrapper }); await tick(1_001);
    let release: (value: api.WorkbenchSnapshot) => void = () => undefined;
    vi.mocked(api.getProjectWorkbenchSnapshot).mockImplementation(value => value.projectId === "other" ? Promise.resolve(snapshot(5, "other")) : new Promise(resolve => { release = resolve; }));
    version = "2"; emit("state.changed", ["chat.threads"]); await tick(1_001);
    rerender({ value: { ...input, projectId: "other" } });
    expect(result.current.snapshot).toBeUndefined(); await tick(1_001);
    expect(result.current.snapshot?.scope.projectId).toBe("other");
    await act(async () => release(snapshot(9))); await tick(1_001);
    expect(result.current.snapshot?.scope.projectId).toBe("other"); expect(result.current.snapshot?.watermark).toBe(5);
  });

  it("enabled=false 时禁用通知查询与 legacy 轮询并返回初始空态", async () => {
    mode = "legacy";
    const { result, rerender } = renderHook(
      ({ enabled }) => useProjectWorkbench({ ...input, enabled }),
      { initialProps: { enabled: false }, wrapper },
    );
    await tick(3_000);
    expect(api.getProjectWorkbenchSnapshot).not.toHaveBeenCalled();
    expect(api.getProjectWorkbenchEvents).not.toHaveBeenCalled();
    expect(result.current.snapshot).toBeUndefined();
    expect(result.current.loading).toBe(true);
    expect(result.current.stale).toBe(false);
    expect(result.current.unauthorized).toBe(false);

    rerender({ enabled: true });
    await tick(1_001);
    expect(api.getProjectWorkbenchSnapshot).toHaveBeenCalledTimes(1);
    expect(result.current.snapshot?.watermark).toBe(2);
  });

});
