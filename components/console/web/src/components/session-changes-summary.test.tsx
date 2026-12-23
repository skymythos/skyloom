// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { SessionChangesSummary } from "./session-changes-summary";

vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn(), getSessionRepositoryChanges: vi.fn(), getSessionRepositoryDiff: vi.fn() }));
const repository = { path: "one", name: "one", branch: "main", head: "abc" };
const file = { path: "a.ts", status: "modified" as const };
const clients: QueryClient[] = [];
function show(onOpen = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  clients.push(client);
  render(<QueryClientProvider client={client}><SessionChangesSummary workspaceId="w" conversationId="c" onOpen={onOpen} /></QueryClientProvider>);
  return client;
}
afterEach(() => { cleanup(); clients.splice(0).forEach((client) => client.clear()); });
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [repository], truncated: false });
  vi.mocked(api.getSessionRepositoryChanges).mockResolvedValue({ repository, files: [file], truncated: false });
});

it("汇总两个真实仓库并复用查询缓存，点击进入 Changes，不请求 diff", async () => {
  const other = { ...repository, path: "two" };
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [repository, other], truncated: false });
  vi.mocked(api.getSessionRepositoryChanges).mockImplementation(async (_w, _c, path) => ({ repository: path === "one" ? repository : other, files: path === "one" ? [file] : [file, file], truncated: false }));
  const onOpen = vi.fn(); const client = show(onOpen);
  expect(await screen.findByText(/3.*文件/)).toBeTruthy();
  expect(client.getQueryData(["chat-session-git", "w", "c", "repositories"])).toBeTruthy();
  expect(client.getQueryData(["chat-session-git", "w", "c", "two", "changes"])).toBeTruthy();
  await userEvent.click(screen.getByRole("button"));
  expect(onOpen).toHaveBeenCalledOnce();
  expect(api.getSessionRepositoryDiff).not.toHaveBeenCalled();
});

it("截断时显示至少的数量", async () => {
  vi.mocked(api.getSessionRepositoryChanges).mockResolvedValue({ repository, files: [file], truncated: true });
  show(); expect(await screen.findByText(/至少.*1.*文件/)).toBeTruthy();
});

it("查询失败时显示不可用", async () => {
  vi.mocked(api.getSessionRepositoryChanges).mockRejectedValue(new Error("offline"));
  show(); expect(await screen.findByText(/不可用/)).toBeTruthy();
});

it("没有仓库时显示空状态且不查询变更", async () => {
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  show(); expect(await screen.findByText(/仓库/)).toBeTruthy();
  expect(api.getSessionRepositoryChanges).not.toHaveBeenCalled();
});
