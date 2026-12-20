// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { TaskListPage } from "./task-list-page";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const tasks = Array.from({ length: 21 }, (_, n) => ({
  taskId: `task-${n + 1}`, title: n === 20 ? "最后一条全局搜索目标" : `任务 ${n + 1}`,
  workspaceId: "workspace", status: "completed", flowId: "flow", flowVersion: "1", repository: "example/repo", baseBranch: "main",
  context: { revision: 1, objective: "", frozenAt: "", documents: [], workItems: [] }, worknodes: [],
}));

function renderQueue(entry = "/w/workspace/tasks") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[entry]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);
}

function pageResponse(input: string) {
  const url = new URL(input, "http://console.test");
  const page = Number(url.searchParams.get("page")), size = Number(url.searchParams.get("size"));
  const query = url.searchParams.get("query") ?? "";
  const matching = tasks.filter(task => `${task.title} ${task.taskId}`.includes(query));
  return { ok: true, json: async () => ({ code: "ok", total: matching.length, data: matching.slice((page - 1) * size, page * size).map(task => ({ source: "task", id: task.taskId, title: task.title, status: task.status, createdAt: "2026-10-20T00:00:00Z", task })) }) };
}

it("显示第21条并在全局搜索时重置页码", async () => {
  const fetch = vi.fn(async (input: string) => pageResponse(input));
  vi.stubGlobal("fetch", fetch);
  const user = userEvent.setup();
  renderQueue();
  await screen.findByText("task-1", { exact: true });
  expect(screen.queryByText("task-21", { exact: true })).toBeNull();
  await user.click(screen.getByRole("button", { name: "下一页" }));
  await screen.findByText("task-21", { exact: true });
  expect(screen.queryByText("task-1", { exact: true })).toBeNull();
  await user.type(screen.getByRole("textbox", { name: "搜索 Task" }), "最后一条");
  await waitFor(() => {
    const url = new URL(fetch.mock.calls.at(-1)![0], "http://console.test");
    expect(url.searchParams.get("page")).toBe("1");
    expect(url.searchParams.get("query")).toBe("最后一条");
  });
  expect(await screen.findByText("task-21", { exact: true })).toBeTruthy();
  expect(screen.getByRole("button", { name: "下一页" }).hasAttribute("disabled")).toBe(true);
});

it("URL 保留分页位置，故障显示错误并允许重试", async () => {
  const fetch = vi.fn().mockResolvedValueOnce({ ok: false, status: 503, json: async () => ({ code: "task.list_failed", info: "Unavailable" }) })
    .mockImplementation(async (input: string) => pageResponse(input));
  vi.stubGlobal("fetch", fetch);
  const user = userEvent.setup();
  renderQueue("/w/workspace/tasks?page=2&size=20");
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.queryByText("当前还没有任务。使用右上角“新建任务”开始运行 Agent 工作流。")).toBeNull();
  await user.click(screen.getByRole("button", { name: "重试" }));
  expect(await screen.findByText("task-21", { exact: true })).toBeTruthy();
  expect(new URL(fetch.mock.calls.at(-1)![0], "http://console.test").searchParams.get("page")).toBe("2");
});

it("下一页混入 Work 时显式报错，不能用前端过滤掩盖来源违例", async () => {
  const fetch = vi.fn(async (input: string) => {
    const params = new URL(input, "http://console.test").searchParams;
    const data = params.get("page") === "2" ? [{ source: "work", id: "work-next", title: "下一页聊天任务", status: "completed", createdAt: "2026-10-20T00:00:00Z", work: { id: "work-next", title: "下一页聊天任务", conversationId: "conv-next", state: "completed" } }] : [{ source: "task", id: tasks[0].taskId, title: tasks[0].title, status: "completed", createdAt: "2026-10-20T00:00:00Z", task: tasks[0] }];
    return { ok: true, json: async () => ({ code: "ok", total: 21, data }) };
  });
  vi.stubGlobal("fetch", fetch);
  renderQueue();
  await screen.findByText("task-1", { exact: true });
  await userEvent.setup().click(screen.getByRole("button", { name: "下一页" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "下一页聊天任务" })).toBeNull();
  expect(screen.queryByText("task-1", { exact: true })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
});
