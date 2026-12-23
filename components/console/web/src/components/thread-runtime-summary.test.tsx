// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { conversationSources, executedSubagents, ThreadRuntimeSummary } from "./thread-runtime-summary";
import type { ChatProjectThread } from "../api/chat-projects";
import * as api from "../lib/http-api";
import { promptWithReferences, type FileReference } from "./session-editor-state";
import type { ChatConversationMessage, RoleAgentSession, TaskSnapshot } from "../lib/types";
vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn(), getSessionRepositoryChanges: vi.fn() }));
const clients: QueryClient[] = [];
afterEach(() => { cleanup(); clients.splice(0).forEach(client => client.clear()); });
beforeEach(() => { vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false }); });

function showSummary(tasks: TaskSnapshot[] = []) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } }); clients.push(client);
  const onNavigate = vi.fn(), onInspector = vi.fn(), onAddSource = vi.fn(), onOpenSource = vi.fn(), onOpenChanges = vi.fn();
  const references: FileReference[] = Array.from({ length: 5 }, (_, index) => ({ workspaceId: "ws", conversationId: "thread", scope: "inputs", path: `notes/source-${index}.md`, content: `source ${index}`, unsaved: false, local: true }));
  const messages = [{ id: "u", role: "user", text: promptWithReferences("资料", references) }] as ChatConversationMessage[];
  const sessions = [
    { id: "configured", status: "ready", agent: { displayName: "未派发成员" } },
    ...(["working", "left", "failed"] as const).map(status => ({ id: status, status, executionId: status, agent: { displayName: `成员 ${status}` } })),
  ] as RoleAgentSession[];
  const thread = { id: "thread", workspaceId: "ws", projectId: "project", parentConversationId: "main", kind: "execution", executionState: "failed", reviewState: "pending", name: "thread", title: "讨论", objective: "核对资料", state: "active", revision: 1, activeTurnCount: 0, repositories: [], createdAt: "", updatedAt: "", context: { project: { id: "project", userId: "user", workspaceId: "ws", name: "项目", rootPath: "/project", revision: 1, instructions: "", archived: false, createdAt: "", updatedAt: "" }, memories: [] } } as ChatProjectThread;
  const view = render(<QueryClientProvider client={client}><ThreadRuntimeSummary thread={thread} tasks={tasks} sessions={sessions} messages={messages} onNavigate={onNavigate} onInspector={onInspector} onAddSource={onAddSource} onOpenSource={onOpenSource} onOpenChanges={onOpenChanges} /></QueryClientProvider>);
  return { ...view, onNavigate, onInspector, onAddSource, onOpenSource, onOpenChanges };
}

describe("Thread runtime facts", () => {
  it("执行失败的 Thread 没有 Task 时只展示空态，不混入 Thread 执行或验收信息", async () => {
    const user = userEvent.setup(), view = showSummary();
    const section = screen.getByRole("button", { name: "任务" });
    expect(section.textContent).toContain("0");
    await user.click(section);
    expect(screen.getByText("暂无任务")).toBeTruthy();
    expect(view.container.querySelector('[data-slot="project-thread-runtime"]')).toBeNull();
    expect(screen.queryByRole("button", { name: "打开会话 Tasks" })).toBeNull();
    for (const text of ["执行状态", "验收状态", "执行代次", "任务要求版本", "证据来源"]) expect(screen.queryByText(text)).toBeNull();
  });
  it("Task 每行仅保留名称和状态，点击进入该 Task", async () => {
    const task = { taskId: "actual-task", title: "补齐协议测试", status: "paused", flowId: "hidden-flow" } as TaskSnapshot;
    const user = userEvent.setup(), view = showSummary([task]);
    await user.click(screen.getByRole("button", { name: "任务" }));
    const row = screen.getByRole("button", { name: "补齐协议测试 已暂停" });
    expect(view.container.querySelector('[data-slot="task-runtime-list"]')?.textContent).toBe("补齐协议测试已暂停");
    expect(screen.queryByText("hidden-flow")).toBeNull();
    await user.click(row);
    expect(view.onNavigate).toHaveBeenCalledWith("tasks/actual-task");
  });

  it("无分割线分组使用真实成员状态，Changes 进入原有视图", async () => {
    const user = userEvent.setup(), view = showSummary();
    await screen.findByText("未关联仓库");
    expect(screen.getByRole("button", { name: "Subagents" }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText(/1 运行中/)).toBeTruthy();
    expect(screen.getByText(/1 已结束/)).toBeTruthy();
    expect(screen.getByText(/1 失败/)).toBeTruthy();
    expect(screen.queryByText("未派发成员")).toBeNull();
    expect(view.container.querySelector("button button")).toBeNull();
    expect(view.container.querySelector("hr,[role=separator]")).toBeNull();
    await user.click(screen.getByRole("button", { name: /Changes/ })); expect(view.onOpenChanges).toHaveBeenCalledOnce();
    await user.click(screen.getByRole("button", { name: "打开 Agent 协作" })); expect(view.onInspector).toHaveBeenLastCalledWith("collaboration");
    await user.click(screen.getByRole("button", { name: "上下文" })); expect(view.onInspector).toHaveBeenLastCalledWith("context");
  });
  it("资料预览、查看全部、独立添加与键盘折叠均保留真实来源", async () => {
    const user = userEvent.setup(), view = showSummary();
    const sources = screen.getByRole("button", { name: "Sources" });
    expect(screen.getAllByRole("button", { name: /^打开资料 / })).toHaveLength(3);
    await user.click(screen.getByRole("button", { name: "查看全部资料" }));
    expect(screen.getAllByRole("button", { name: /^打开资料 / })).toHaveLength(5);
    await user.click(screen.getByRole("button", { name: "打开资料 notes/source-4.md" }));
    expect(view.onOpenSource).toHaveBeenCalledWith(expect.objectContaining({ path: "notes/source-4.md", conversationId: "thread", local: true }));
    await user.click(screen.getByRole("button", { name: "添加文本资料" })); expect(view.onAddSource).toHaveBeenCalledOnce();
    expect(sources.getAttribute("aria-expanded")).toBe("true");
    sources.focus(); await user.keyboard(" "); expect(sources.getAttribute("aria-expanded")).toBe("false");
    await user.keyboard("{Enter}"); expect(sources.getAttribute("aria-expanded")).toBe("true");
  });
  it("counts only dispatched agents, not configured members or task count", () => {
    const sessions = [
      { id: "configured", executionBinding: {} }, { id: "invoked", lastInvocationId: "i1" },
      { id: "executed", executionId: "e1", status: "left" }, { id: "ready", status: "ready" },
    ] as RoleAgentSession[];
    expect(executedSubagents(sessions).map(item => item.id)).toEqual(["invoked", "executed"]);
  });
  it("deduplicates sent user sources and excludes assistant generated reference text", () => {
    const reference: FileReference = { workspaceId: "ws", conversationId: "thread", scope: "repositories", path: "src/a.ts", content: "hello", unsaved: false };
    const text = promptWithReferences("read this", [reference]);
    const messages = [{ id: "u1", role: "user", text }, { id: "u2", role: "user", text }, { id: "a1", role: "assistant", text: promptWithReferences("", [{ ...reference, path: "fake.ts" }]) }] as ChatConversationMessage[];
    expect(conversationSources(messages, "ws", "thread").map(item => item.path)).toEqual(["src/a.ts"]);
  });
});
