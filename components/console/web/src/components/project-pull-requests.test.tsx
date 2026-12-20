// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { listProjectPullRequests } from "../api/project-pull-requests";
import type { ChatProjectThread } from "../api/chat-projects";
import { ProjectPullRequests } from "./project-pull-requests";
vi.mock("../api/project-pull-requests", () => ({ listProjectPullRequests: vi.fn() }));
afterEach(cleanup);
it("shows metadata and archived sources directly, only changes disclosure expands", async () => {
  vi.mocked(listProjectPullRequests).mockResolvedValue({ items: [{ url: "https://github.com/org/repo/pull/12", title: "修复协议", repository: "org/repo", number: "12", provider: "github", status: "unknown", sourceThreadIds: ["one"], checks: "passed", review: "approved", additions: 12, deletions: 3, sourceBranch: "fix", targetBranch: "main", files: [{ path: "src/fix.ts", additions: 12, deletions: 3 }] }], failedThreadIds: [] });
  const thread = { id: "one", title: "协议讨论", archived: true, updatedAt: "now" } as ChatProjectThread;
  const onOpen = vi.fn();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ProjectPullRequests workspaceId="ws" projectId="project" threads={[thread]} environment={{ kind: "cloud" }} onOpen={onOpen} /></QueryClientProvider>);
  const row = await screen.findByRole("article", { name: "修复协议" });
  expect(within(row).getByText("检查通过")).toBeTruthy();
  expect(within(row).getByText("已批准")).toBeTruthy();
  expect(within(row).getByText("fix → main")).toBeTruthy();
  expect(within(row).getByRole("link", { name: "修复协议" }).getAttribute("href")).toBe("https://github.com/org/repo/pull/12");
  const details = row.querySelector("details")!;
  expect(details.open).toBe(false);
  const user = userEvent.setup();
  await user.click(within(row).getByText("检查通过"));
  expect(details.open).toBe(false);
  await user.click(within(row).getByText("查看变更 · 1 个文件"));
  expect(details.open).toBe(true);
  await user.click(within(row).getByRole("button", { name: /协议讨论/ }));
  expect(onOpen).toHaveBeenCalledWith(thread, false);
});

it("does not report zero PRs while loading or after a read failure", async () => {
  let reject!: (reason: Error) => void;
  vi.mocked(listProjectPullRequests).mockReturnValue(new Promise((_resolve, fail) => { reject = fail; }));
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ProjectPullRequests workspaceId="pending-ws" projectId="project" threads={[]} environment={{ kind: "cloud" }} onOpen={vi.fn()} /></QueryClientProvider>);
  expect(screen.queryByText("0 个 PR")).toBeNull();
  reject(new Error("network unavailable"));
  await screen.findByRole("alert");
  expect(screen.queryByText("0 个 PR")).toBeNull();
});
