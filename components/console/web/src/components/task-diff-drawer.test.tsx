// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { readTaskDiff } from "../lib/http-api";
import { type TaskDiffChunk } from "../lib/types";
import { TaskDiffPanel } from "./task-diff-drawer";

vi.mock("../lib/http-api", () => ({ readTaskDiff: vi.fn() }));
const clients: QueryClient[] = [];
const patch = "diff --git a/app.md b/app.md\n--- a/app.md\n+++ b/app.md\n@@ -1 +1 @@\n-旧内容\n+新内容\n";
function chunk(bytes: Uint8Array, offset = 0, done = true): TaskDiffChunk {
  return { workNodeId: "node", baseRevision: "a".repeat(40), revision: "b".repeat(40), offset, data: btoa(String.fromCharCode(...bytes)), nextOffset: offset + bytes.length, done };
}
function show(workNodeId: string | undefined = "node") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } }); clients.push(client);
  return render(<QueryClientProvider client={client}><TaskDiffPanel workspaceId="ws" taskId="task" workNodeId={workNodeId} /></QueryClientProvider>);
}
beforeEach(() => { vi.resetAllMocks(); vi.mocked(readTaskDiff).mockResolvedValue(chunk(new TextEncoder().encode(patch))); });
afterEach(() => { cleanup(); clients.splice(0).forEach((client) => client.clear()); });

it("未选节点不请求，切换节点时不显示之前节点的补丁", async () => {
  show(""); expect(screen.getByText(/选择带代码 Revision/)).toBeTruthy(); expect(readTaskDiff).not.toHaveBeenCalled();
  cleanup(); const view = show(); const file = await screen.findByRole("button", { name: "app.md · 修改 · +1 -1" });
  expect(file.getAttribute("aria-expanded")).toBe("false"); await userEvent.click(file); await screen.findByText("新内容");
  vi.mocked(readTaskDiff).mockImplementation(() => new Promise(() => {}));
  view.rerender(<QueryClientProvider client={clients[1]}><TaskDiffPanel workspaceId="ws" taskId="task" workNodeId="another" /></QueryClientProvider>);
  expect(screen.queryByText("新内容")).toBeNull();
  expect(screen.getByRole("status").textContent).toBe("正在读取冻结 Diff…");
});

it("区分加载失败与空补丁", async () => {
  vi.mocked(readTaskDiff).mockRejectedValueOnce(new Error("failed")); show();
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.queryByText(/没有代码差异/)).toBeNull();
  cleanup(); vi.mocked(readTaskDiff).mockResolvedValue(chunk(new Uint8Array())); show();
  expect(await screen.findByText(/没有代码差异/)).toBeTruthy();
});

it("分页按字节拼接，中文跨页不乱码，失败后保留已读内容并可重试", async () => {
  const user = userEvent.setup();
  const bytes = new TextEncoder().encode(patch);
  const split = bytes.length - 6;
  vi.mocked(readTaskDiff).mockResolvedValueOnce(chunk(bytes.slice(0, split), 0, false)).mockRejectedValueOnce(new Error("temporary failure")).mockResolvedValueOnce(chunk(bytes.slice(split), split));
  show();
  const file = await screen.findByRole("button", { name: /app.md · 修改/ });
  expect(file.getAttribute("aria-expanded")).toBe("false"); await user.click(file);
  await screen.findByText("旧内容");
  expect(screen.queryByText("新内容")).toBeNull();
  expect(screen.queryByText(/没有代码差异/)).toBeNull();
  expect(screen.getByRole("status").textContent).toContain("部分变更");
  await user.click(screen.getByRole("button", { name: "加载更多变更" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.getByText("旧内容")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "加载更多变更" }));
  expect(await screen.findByText("新内容")).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByRole("button", { name: "加载更多变更" })).toBeNull();
  expect(readTaskDiff).toHaveBeenLastCalledWith("ws", "task", "node", split);
  expect(document.querySelector('[data-slot="task-diff-panel"]')?.textContent).not.toContain("�");
});

it.each(["!!!", null, 42])("首片损坏的 Base64 %s 显示读取错误并允许重试，不伪装空差异", async data => {
  vi.mocked(readTaskDiff).mockResolvedValueOnce({ ...chunk(new Uint8Array()), data } as never);
  const user = userEvent.setup(); show();
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.queryByText(/没有代码差异/)).toBeNull();
  await user.click(screen.getByRole("button", { name: "重试" }));
  expect(await screen.findByRole("button", { name: /app.md · 修改/ })).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("后续片损坏 Base64 时保留已读内容，重试后仍正确拼接跨页中文", async () => {
  const bytes = new TextEncoder().encode(patch); const split = bytes.length - 6;
  vi.mocked(readTaskDiff).mockResolvedValueOnce(chunk(bytes.slice(0, split), 0, false))
    .mockResolvedValueOnce({ ...chunk(bytes.slice(split), split), data: "!!!" })
    .mockResolvedValueOnce(chunk(bytes.slice(split), split));
  const user = userEvent.setup(); show();
  await user.click(await screen.findByRole("button", { name: /app.md · 修改/ }));
  await screen.findByText("旧内容");
  await user.click(screen.getByRole("button", { name: "加载更多变更" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.getByText("旧内容")).toBeTruthy();
  expect(screen.queryByText(/没有代码差异/)).toBeNull();
  expect(screen.queryByText("新内容")).toBeNull();
  await user.click(screen.getByRole("button", { name: "加载更多变更" }));
  expect(await screen.findByText("新内容")).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(document.querySelector('[data-slot="task-diff-panel"]')?.textContent).not.toContain("�");
});
