// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { listEmployeeRecalls } from "./employee-recalls";

afterEach(() => vi.unstubAllGlobals());
const input = { workspaceId: "ws", employeeId: "root" };
const event = () => ({ id: "accepted:turn", employeeId: "root", workspaceId: "ws", conversationId: "chat", turnId: "turn", query: "真实问题", createdAt: "2026-10-18T10:00:00Z", memoryStatus: "recorded", experienceStatus: "recorded", selected: [
  { kind: "memory", id: "memory", revision: 2, title: "先给结论" },
  { kind: "experience", id: "exp", revision: 1, title: "分批发布", sourceState: "available", verification: { state: "pending" }, sources: [{ id: "evidence", role: "source", source: { workspaceId: "ws", taskId: "task" }, testsExecuted: false }] },
] });
function response(data: unknown, status = 200) {
  const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: status === 200 ? "ok" : "employee.unavailable", info: "unavailable", data }), { status }));
  vi.stubGlobal("fetch", fetcher);
  return fetcher;
}

it("读取生成的正式接口并传递游标、取消信号和凭证，保留缺评分与false测试状态", async () => {
  const fetcher = response({ items: [event()], hasMore: true, nextCursor: "next" });
  const controller = new AbortController();
  const result = await listEmployeeRecalls({ ...input, cursor: "previous" }, controller.signal);
  const [path, options] = fetcher.mock.calls[0];
  const url = new URL(path, "http://console.test");
  expect(url.pathname).toBe("/api/v1/learning/recalls");
  expect(Object.fromEntries(url.searchParams)).toEqual({ ...input, size: "10", cursor: "previous" });
  expect(options).toMatchObject({ signal: controller.signal, credentials: "same-origin", method: "GET" });
  expect(result.items[0].selected[1]).not.toHaveProperty("score");
  expect(result.items[0].selected[1]).toMatchObject({ sources: [{ testsExecuted: false }] });
});

it("空授权页保留下一页，受限和未记录状态不被当作空成功", async () => {
  response({ items: [], hasMore: true, nextCursor: "next" });
  await expect(listEmployeeRecalls(input)).resolves.toMatchObject({ items: [], hasMore: true, nextCursor: "next" });
  const restricted = event();
  restricted.experienceStatus = "unavailable";
  restricted.selected = [{ kind: "experience", id: "exp", revision: 1, title: "", sourceState: "unavailable", verification: { state: "not_recorded" }, sources: [] }] as ReturnType<typeof event>["selected"];
  response({ items: [restricted], hasMore: false });
  await expect(listEmployeeRecalls(input)).resolves.toMatchObject({ items: [{ experienceStatus: "unavailable" }] });
});

it("跨范围、无效游标、格式错误和服务失败不转为空记录", async () => {
  const pages = [
    { items: [{ ...event(), workspaceId: "other" }], hasMore: false },
    { items: [{ ...event(), employeeId: "other" }], hasMore: false },
    { items: [], hasMore: true },
    { items: [], hasMore: true, nextCursor: "same" },
    { items: [{ ...event(), createdAt: "unknown" }], hasMore: false },
    { items: [{ ...event(), selected: [{ kind: "experience", id: "e", revision: 1, title: "", sources: [] }] }], hasMore: false },
  ];
  for (const page of pages) {
    response(page);
    await expect(listEmployeeRecalls({ ...input, cursor: "same" })).rejects.toMatchObject({ messageKey: "employeeRecall.invalidResponse" });
  }
  response(undefined, 503);
  await expect(listEmployeeRecalls(input)).rejects.toMatchObject({ status: 503 });
  vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new DOMException("aborted", "AbortError")));
  await expect(listEmployeeRecalls(input)).rejects.toMatchObject({ name: "AbortError" });
});
