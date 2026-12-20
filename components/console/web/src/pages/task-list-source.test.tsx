// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { TaskListPage } from "./task-list-page";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const task = { source: "task", id: "task-1", title: "正式调研任务", status: "completed", createdAt: "2026-11-13T00:00:00Z", task: { taskId: "task-1", workspaceId: "ws", title: "正式调研任务", status: "completed", flowId: "intelligent", flowVersion: "auto", worknodes: [] } };
const work = { source: "work", id: "work-1", title: "仅在对话中的 Work", status: "completed", createdAt: "2026-11-13T00:00:00Z", work: { id: "work-1", title: "仅在对话中的 Work", conversationId: "conversation-kept", state: "completed" } };
const response = (data: unknown[]) => ({ ok: true, json: async () => ({ code: "ok", info: "", total: data.length, data }) });
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/tasks"]}><Routes><Route path="/w/:workspaceId/tasks" element={<TaskListPage />} /></Routes></MemoryRouter></QueryClientProvider>);
}

it("正式 Task 列表没有聊天 Work 的展示、报告列或删除动作", async () => {
  const requests: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => { requests.push(String(input)); return response([task]); }));
  mount();
  expect(await screen.findByText("正式调研任务")).toBeTruthy();
  expect(screen.queryByText(work.title)).toBeNull();
  expect(screen.queryByRole("columnheader", { name: "报告交付" })).toBeNull();
  expect(screen.getAllByRole("columnheader")).toHaveLength(5);
  expect(screen.queryByRole("button", { name: `删除 ${work.title}` })).toBeNull();
  expect(requests.every(url => url.includes("/task/queue-list"))).toBe(true);
});

it("服务端意外混入 Work 时显示合同错误，不静默过滤或错报任务总数", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response([task, work])));
  mount();
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.queryByText(work.title)).toBeNull();
  expect(screen.queryByText("共 2 条 · 1–2 条")).toBeNull();
  expect(screen.queryByRole("table")).toBeNull();
});

it("正式 Task 删除仍有确认和取消，且不写入聊天 Work", async () => {
  let entries = [task];
  const writes: { path: string; body: unknown }[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), "http://test").pathname;
    if (init?.method === "POST") {
      writes.push({ path, body: JSON.parse(String(init.body)) });
      entries = [];
      return { ok: true, json: async () => ({ code: "ok", info: "", data: { deleted: true } }) };
    }
    return response(entries);
  }));
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole("button", { name: "删除 正式调研任务" }));
  const dialog = screen.getByRole("dialog", { name: "删除 Task" });
  expect(within(dialog).getByText(task.title)).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "取消" }));
  expect(writes).toEqual([]);
  await user.click(screen.getByRole("button", { name: "删除 正式调研任务" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "删除 正式调研任务" })).toBeNull());
  expect(writes).toEqual([{ path: "/api/v1/task/delete", body: { workspaceId: "ws", taskId: "task-1" } }]);
});
