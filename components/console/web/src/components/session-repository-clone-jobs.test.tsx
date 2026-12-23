// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { listChatSessionRepositoryClones } from "../lib/http-api";
import type { RepositoryCloneJob } from "../lib/http-api";
import { SessionRepositoryCloneJobs } from "./session-repository-clone-jobs";

vi.mock("../lib/http-api", () => ({ listChatSessionRepositoryClones: vi.fn() }));
afterEach(() => { cleanup(); vi.useRealTimers(); vi.clearAllMocks(); });

it("注入列表读取并允许只读调用方省略克隆重试", async () => {
  const list = vi.fn<typeof listChatSessionRepositoryClones>().mockResolvedValue({ jobs: [{ id: "failed", state: "failed", path: "thread-a/worktree", createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() }] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  render(<QueryClientProvider client={client}><SessionRepositoryCloneJobs workspaceId="w" conversationId="thread-a" list={list} /></QueryClientProvider>);
  await waitFor(() => expect(list).toHaveBeenCalledWith("w", "thread-a"));
  expect(await screen.findByLabelText("克隆任务 thread-a/worktree")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "重新填写并克隆" })).toBeNull();
  expect(listChatSessionRepositoryClones).not.toHaveBeenCalled();
  client.clear();
});

it("成功短暂反馈，失败与中断在刷新、重新挂载后持续可恢复", async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-09-08T10:00:00Z"));
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, enabled: false, retry: false } } });
  const key = ["chat-session-repository-clones", "w", "c"];
  const job = (id: string, state: RepositoryCloneJob["state"], age = 0): RepositoryCloneJob => ({ id, state, path: `repositories/${id}`, createdAt: new Date().toISOString(), updatedAt: new Date(Date.now() - age).toISOString() });
  const jobs = [job("done", "succeeded"), job("failed", "failed"), job("interrupted", "interrupted"), job("running", "running"), job("old", "succeeded", 60_000)];
  client.setQueryData(key, { jobs });
  vi.mocked(listChatSessionRepositoryClones).mockImplementation(async () => client.getQueryData<{ jobs: RepositoryCloneJob[] }>(key)!);
  const retry = vi.fn();
  const panel = () => render(<QueryClientProvider client={client}><SessionRepositoryCloneJobs workspaceId="w" conversationId="c" onRetryClone={retry} /></QueryClientProvider>);
  let view = panel();
  expect(screen.getByText("克隆完成。")).toBeTruthy();
  expect(screen.queryByLabelText("克隆任务 repositories/old")).toBeNull();
  fireEvent.click(screen.getAllByRole("button", { name: "重新填写并克隆" })[0]);
  expect(retry).toHaveBeenCalledTimes(1);
  await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
  expect(screen.queryByText("克隆完成。")).toBeNull();
  expect(screen.getByText("克隆被中断，代码目录可能未完整写入。")).toBeTruthy();
  await act(async () => { client.setQueryData(key, { jobs: [...jobs] }); await vi.advanceTimersByTimeAsync(5_000); });
  expect(screen.getAllByRole("button", { name: "重新填写并克隆" })).toHaveLength(2);
  expect(screen.getByText("正在从远程仓库拉取代码。")).toBeTruthy();
  view.unmount();
  view = panel();
  expect(screen.queryByText("克隆完成。")).toBeNull();
  expect(screen.getAllByRole("button", { name: "重新填写并克隆" })).toHaveLength(2);
  // 活跃任务完成后正常显示新结果，到期清除整个提示区。
  await act(async () => { client.setQueryData(key, { jobs: [job("running", "succeeded")] }); await vi.advanceTimersByTimeAsync(1); });
  expect(screen.getByText("克隆完成。")).toBeTruthy();
  await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
  expect(screen.queryByLabelText("仓库克隆任务")).toBeNull();
  view.unmount();
  client.clear();
});


it("同路径只显示最新尝试，时间相同最后一项胜出并固定重试输入", async () => {
  const now = new Date().toISOString();
  const input = { url: "https://github.com/team/project.git", directory: "repo-hash", connectorId: "github" };
  const job = (id: string, path: string, state: RepositoryCloneJob["state"]): RepositoryCloneJob => ({ id, path, state, createdAt: now, updatedAt: now, retryInput: input });
  vi.mocked(listChatSessionRepositoryClones).mockResolvedValue({ jobs: [job("old", "repositories/one", "failed"), job("new", "repositories/one", "succeeded"), job("old-ok", "repositories/two", "succeeded"), job("new-fail", "repositories/two", "failed")] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const retry = vi.fn();
  render(<QueryClientProvider client={client}><SessionRepositoryCloneJobs workspaceId="w" conversationId="c" onRetryClone={retry} /></QueryClientProvider>);
  await screen.findByText("克隆完成。");
  expect(screen.getAllByRole("article")).toHaveLength(2);
  fireEvent.click(screen.getByRole("button", { name: "重新填写并克隆" }));
  expect(retry).toHaveBeenCalledWith(input);
  client.clear();
});
