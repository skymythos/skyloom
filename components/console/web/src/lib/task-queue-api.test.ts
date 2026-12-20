import { afterEach, describe, expect, it, vi } from "vitest";
import { hasPendingTaskQueue, listTaskQueuePage, normalizeTaskQueuePage } from "./task-queue-api";
const task = { source: "task", id: "task-1", title: "调研方案", status: "completed", createdAt: "2026-10-20T00:00:00Z", task: { taskId: "task-1", title: "调研方案", status: "completed", worknodes: null } };
const work = { source: "work", id: "work-1", title: "聊天工作", status: "completed", createdAt: "2026-10-20T00:00:00Z", work: { id: "work-1", title: "聊天工作", conversationId: "conv", state: "completed" } };
afterEach(() => vi.unstubAllGlobals());
describe("formal Task queue boundary", () => {
  it("保留正式 Task 的服务端顺序总数、标准化旧快照并传递取消信号", async () => {
    const fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", total: 42, data: [task] }) });
    vi.stubGlobal("fetch", fetch);
    const signal = new AbortController().signal;
    const result = await listTaskQueuePage("ws", { page: 2, size: 5, status: "completed", query: "目标" }, signal);
    expect(result.total).toBe(42);
    expect(result.items.map(item => item.source)).toEqual(["task"]);
    expect(result.items[0].task.worknodes).toEqual([]);
    expect(fetch.mock.calls[0][1].signal).toBe(signal);
    expect(new URL(fetch.mock.calls[0][0], "http://test").searchParams.get("page")).toBe("2");
  });
  it.each([undefined, -1, 0.5, "1", NaN])("拒绝非法 total %s", total => expect(() => normalizeTaskQueuePage([task], total)).toThrow());
  it.each([work, { ...task, source: "other" }, { ...task, task: null }, { ...task, status: "active" }, { ...task, id: "mismatch" }])("拒绝 Work、错误来源与载荷", item => expect(() => normalizeTaskQueuePage([item], 1)).toThrow());
  it("不能通过前端过滤 Work 而保留包含 Work 的分页总数", () => {
    expect(() => normalizeTaskQueuePage([task, work], 42)).toThrow();
  });
  it("失败必须抛出而不是返回空列表", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 503, json: async () => ({ code: "queue.unavailable", info: "Unavailable" }) }));
    await expect(listTaskQueuePage("ws", { page: 1, size: 20 })).rejects.toThrow("Unavailable");
  });
  it.each(["creating", "running", "paused"])("正式 Task 处于 %s 时继续轮询", status => {
    expect(hasPendingTaskQueue(normalizeTaskQueuePage([{ ...task, status, task: { ...task.task, status } }], 1).items)).toBe(true);
  });
  it("终态与空列表停止轮询", () => {
    expect(hasPendingTaskQueue(normalizeTaskQueuePage([task], 1).items)).toBe(false);
    expect(hasPendingTaskQueue([])).toBe(false);
    expect(hasPendingTaskQueue(undefined)).toBe(false);
  });
});
