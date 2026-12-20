// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ProjectThreadItems } from "./project-thread-list";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import type { ChatProjectThread } from "../api/chat-projects";

vi.mock("../api/chat-thread-lifecycle", () => ({ archiveChatProjectThread: vi.fn() }));
afterEach(cleanup);
const discussion = { id: "discussion", workspaceId: "ws", projectId: "project", parentConversationId: "main", title: "方案讨论", kind: "discussion", source: "user", state: "active", activeTurnCount: 1, lastTurnStatus: "running", revision: 3, repositories: [], updatedAt: "2026-10-27", name: "discussion", objective: "", createdAt: "2026-10-27", context: { project: { id: "project", workspaceId: "ws", userId: "user", name: "Project", rootPath: "/project", revision: 1, archived: false, createdAt: "", updatedAt: "" }, memories: [] } } satisfies ChatProjectThread;
function mount(items: ChatProjectThread[], view: "list" | "kanban" = "list") {
  const dispatchFor = vi.fn(() => <p>执行调度</p>);
  const onChanged = vi.fn();
  render(<QueryClientProvider client={new QueryClient()}><ProjectThreadItems items={items} view={view} dispatchFor={dispatchFor} onOpen={vi.fn()} onCleanup={vi.fn()} onLifecycleChanged={onChanged} /></QueryClientProvider>);
  return { dispatchFor, onChanged };
}
it("普通讨论沿用看板并显示讨论列和来源，不伪造验收或显示执行操作", async () => {
  const { dispatchFor } = mount([discussion], "kanban");
  const column = screen.getByRole("region", { name: "讨论" });
  expect(within(column).getByRole("article", { name: "方案讨论" })).toBeTruthy();
  expect(screen.getByText("用户发起")).toBeTruthy();
  expect(screen.getByText("普通讨论")).toBeTruthy();
  expect(dispatchFor).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: /方案讨论.*更多|更多.*方案讨论/ }));
  expect(screen.queryByRole("menuitem", { name: "清理" })).toBeNull();
  expect(screen.getByRole("menuitem", { name: "关闭会话" }).hasAttribute("data-disabled")).toBe(false);
});
it("运行中的普通讨论可以关闭，已关闭执行会话可重开并隐藏清理", async () => {
  vi.mocked(archiveChatProjectThread).mockResolvedValue({ ...discussion, archived: true });
  const { onChanged } = mount([discussion]);
  await userEvent.click(screen.getByRole("button", { name: /方案讨论.*更多|更多.*方案讨论/ }));
  await userEvent.click(screen.getByRole("menuitem", { name: "关闭会话" }));
  await vi.waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(archiveChatProjectThread).toHaveBeenCalledWith(expect.objectContaining({ archived: true, expectedRevision: 3 }), { kind: "cloud" });
  cleanup();
  mount([{ ...discussion, kind: "execution", archived: true, overview: { boardColumn: "review" } }]);
  expect(screen.getByText("已关闭")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: /方案讨论.*更多|更多.*方案讨论/ }));
  expect(screen.getByRole("menuitem", { name: "重新打开" })).toBeTruthy();
  expect(screen.queryByRole("menuitem", { name: "清理" })).toBeNull();
});
