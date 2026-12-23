// @vitest-environment jsdom
import { useEffect, useState, type ComponentProps } from "react";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatProjectThread } from "../api/chat-projects";
import type { FileReference } from "./session-editor-state";
import { ProjectIDEWorkspace } from "./project-ide-workspace";
import { ChatThreadActions, ChatThreadInfo, ChatThreadWorkspace } from "./chat-thread-workspace";

const lifecycle = vi.hoisted(() => ({ mount: vi.fn(), unmount: vi.fn() }));
vi.mock("./project-ide-workspace", () => ({ ProjectIDEWorkspace: vi.fn((props: ComponentProps<typeof ProjectIDEWorkspace>) => <WorkspaceStub {...props} />) }));
function WorkspaceStub(props: ComponentProps<typeof ProjectIDEWorkspace>) {
  const [draft, setDraft] = useState("");
  useEffect(() => { lifecycle.mount(props.conversationId); return () => lifecycle.unmount(props.conversationId); }, [props.conversationId]);
  const file: FileReference = { workspaceId: props.workspaceId, conversationId: props.conversationId, scope: "artifacts", path: "result.md", content: "真实文件内容由工作空间读取", unsaved: false };
  return <div data-testid="workspace" data-conversation={props.conversationId} data-readonly={String(props.readOnly)}>
    <label>编辑器缓存<input value={draft} onChange={event => setDraft(event.target.value)} /></label>
    <button type="button" disabled={!props.onReference} onClick={() => props.onReference?.(file)}>引用产物</button>
    <button type="button">读取产物</button>
  </div>;
}
function ChatDraft() {
  const [draft, setDraft] = useState("");
  return <label>Thread 草稿<textarea value={draft} onChange={event => setDraft(event.target.value)} /></label>;
}
function thread(extra: Partial<ChatProjectThread> = {}): ChatProjectThread {
  const at = "2026-10-17T00:00:00Z";
  return { id: "thread-1", workspaceId: "workspace-1", projectId: "project-1", parentConversationId: "main-1", name: "project-1--thread-1", title: "实现 Thread", objective: "实现限定目标", context: { project: { id: "project-1", workspaceId: "workspace-1", userId: "user-1", rootPath: "/projects/project-1", name: "持续目标", revision: 3, archived: false, instructions: "只处理当前范围", createdAt: at, updatedAt: at }, memories: [] }, repositories: [{ name: "console", path: "console", head: "abc", worktreePath: "/worktrees/console/project-1--thread-1" }], rootPath: "/threads/thread-1", state: "active", reviewStatus: "pending", revision: 4, activeTurnCount: 0, createdAt: at, updatedAt: at, ...extra };
}
function setup(value = thread()) {
  const onBack = vi.fn();
  const onReference = vi.fn();
  const props = { thread: value, chat: <ChatDraft />, onBack, onReference };
  return { ...render(<ChatThreadWorkspace {...props} />), props, onBack, onReference, user: userEvent.setup() };
}
beforeEach(() => vi.clearAllMocks());
afterEach(cleanup);

describe("ChatThreadWorkspace", () => {
  it("只有一行页头，真实工作空间embedded并固定Thread作用域，不传projectId", async () => {
    const value = thread();
    const { onBack } = setup(value);
    const region = screen.getByRole("region", { name: "工作空间" });
    expect(region.querySelectorAll("header")).toHaveLength(1);
    expect(region.querySelector("header")?.classList.contains("h-14")).toBe(true);
    expect(within(region).getByRole("heading", { level: 1, name: value.title })).toBeTruthy();
    await screen.findByTestId("workspace");
    const props = vi.mocked(ProjectIDEWorkspace).mock.calls.at(-1)?.[0];
    expect(props).toMatchObject({ workspaceId: value.workspaceId, conversationId: value.id, active: true, embedded: true, initialScope: "repositories", readOnly: false });
    expect(props).not.toHaveProperty("projectId");
    expect(props?.editorUnavailableReason).toBeUndefined();
    expect(typeof props?.onReference).toBe("function");
    expect(onBack).not.toHaveBeenCalled();
  });
  it("活跃Thread可引用文件，原对象传出并打开聊天", async () => {
    const { user, onReference } = setup();
    const draft = screen.getByLabelText("Thread 草稿");
    expect(draft.closest("[hidden]")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "引用产物" }));
    expect(onReference).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "workspace-1", conversationId: "thread-1", scope: "artifacts", path: "result.md" }));
    expect(draft.closest("[hidden]")).toBeNull();
    expect(screen.getByRole("button", { name: "收起 Thread 聊天" }).getAttribute("aria-pressed")).toBe("true");
  });
  it.each(["preparing", "cleaning", "cleaned", "failed"] as const)("%s只读、禁止引用和IDE，仍保持产物读取工作面", async state => {
    const { user, onReference } = setup(thread({ state }));
    const props = vi.mocked(ProjectIDEWorkspace).mock.calls.at(-1)?.[0];
    expect(props).toMatchObject({ active: true, embedded: true, readOnly: true, initialScope: "repositories", editorUnavailableReason: "Thread 工作目录尚不可写。你仍可查看保留的会话与文件。" });
    expect(props?.onReference).toBeUndefined();
    expect(screen.getByRole("button", { name: "读取产物" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "引用产物" }));
    expect(onReference).not.toHaveBeenCalled();
    if (state === "cleaned") expect(screen.getByText("已清理 · 只读")).toBeTruthy();
  });
  it("聊天DOM常驻，展开收起不清空草稿也不重建工作空间", async () => {
    const { user } = setup();
    const draft = screen.getByLabelText("Thread 草稿");
    await user.click(screen.getByRole("button", { name: "显示 Thread 聊天" }));
    await user.type(draft, "不要丢掉这份草稿");
    await user.click(screen.getByRole("button", { name: "收起 Thread 聊天" }));
    expect(screen.getByLabelText("Thread 草稿")).toBe(draft);
    expect(draft.closest("[hidden]")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "显示 Thread 聊天" }));
    expect((screen.getByLabelText("Thread 草稿") as HTMLTextAreaElement).value).toBe("不要丢掉这份草稿");
    expect(lifecycle.mount).toHaveBeenCalledTimes(1);
    expect(lifecycle.unmount).not.toHaveBeenCalled();
  });
  it("活跃切只读立即撤销引用能力，缓存工作面不卸载", () => {
    const { rerender, props } = setup();
    rerender(<ChatThreadWorkspace {...props} thread={thread({ state: "cleaning" })} />);
    expect(vi.mocked(ProjectIDEWorkspace).mock.calls.at(-1)?.[0].onReference).toBeUndefined();
    expect(screen.getByTestId("workspace").getAttribute("data-readonly")).toBe("true");
    expect(lifecycle.mount).toHaveBeenCalledOnce();
    expect(lifecycle.unmount).not.toHaveBeenCalled();
  });
  it("切Thread重新挂载编辑器缓存、传新目标并聚焦新标题", async () => {
    const { user, rerender, props } = setup();
    await user.type(screen.getByLabelText("编辑器缓存"), "旧Thread内容");
    const next = thread({ id: "thread-2", title: "验收 Thread", workspaceId: "workspace-2", rootPath: "/threads/thread-2" });
    rerender(<ChatThreadWorkspace {...props} thread={next} />);
    expect((screen.getByLabelText("编辑器缓存") as HTMLInputElement).value).toBe("");
    expect(vi.mocked(ProjectIDEWorkspace).mock.calls.at(-1)?.[0]).toMatchObject({ conversationId: "thread-2", workspaceId: "workspace-2" });
    expect(lifecycle.unmount).toHaveBeenCalledWith("thread-1");
    expect(lifecycle.mount).toHaveBeenLastCalledWith("thread-2");
    expect(document.activeElement).toBe(screen.getByRole("heading", { name: "验收 Thread" }));
  });
  it("引用定位原样交给真实工作空间，返回只调用业务回调", async () => {
    const { user, rerender, props, onBack } = setup();
    const reference = { workspaceId: "workspace-1", conversationId: "thread-1", scope: "artifacts" as const, path: "result.md", content: "", unsaved: false, nonce: 42 };
    rerender(<ChatThreadWorkspace {...props} revealReference={reference} />);
    expect(vi.mocked(ProjectIDEWorkspace).mock.calls.at(-1)?.[0].revealReference).toBe(reference);
    await user.click(screen.getByRole("button", { name: "返回会话" }));
    expect(onBack).toHaveBeenCalledOnce();
  });
});

describe("Thread信息与聊天操作", () => {
  it("真实Popover支持键盘打开、Escape和焦点恢复，展示冻结上下文及登记路径", async () => {
    const user = userEvent.setup();
    const value = thread();
    render(<ChatThreadInfo thread={value} />);
    const trigger = screen.getByRole("button", { name: "工作空间信息" });
    trigger.focus();
    await user.keyboard("{Enter}");
    const info = screen.getByRole("dialog", { name: "工作空间信息" });
    expect(within(info).getByText("只处理当前范围")).toBeTruthy();
    expect(within(info).getByText("/worktrees/console/project-1--thread-1")).toBeTruthy();
    expect(within(info).getByText(value.objective)).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(trigger));
  });
  it("冻结约定按文本显示，不把用户HTML解析成节点", async () => {
    const user = userEvent.setup();
    const value = thread();
    const instructions = '<img src="x" onerror="window.pwned=true"><script>window.pwned=true</script>';
    value.context.project.instructions = instructions;
    render(<ChatThreadInfo thread={value} />);
    await user.click(screen.getByRole("button", { name: "工作空间信息" }));
    const info = screen.getByRole("dialog");
    expect(within(info).getByText(instructions)).toBeTruthy();
    expect(info.querySelector("img, script")).toBeNull();
  });
  it("无仓库与无约定各显示真实空态，不要求添加仓库", async () => {
    const user = userEvent.setup();
    const value = thread({ repositories: [] });
    value.context.project.instructions = "";
    render(<ChatThreadInfo thread={value} />);
    await user.click(screen.getByRole("button", { name: "工作空间信息" }));
    expect(screen.getByText("未关联仓库，可处理资料和产物。")).toBeTruthy();
    expect(screen.getByText("未设置项目 Prompt")).toBeTruthy();
  });
  it("已打开的信息浮层切Thread后不能沿用旧冻结内容", async () => {
    const user = userEvent.setup();
    const first = thread();
    const view = render(<ChatThreadInfo thread={first} />);
    await user.click(screen.getByRole("button", { name: "工作空间信息" }));
    const second = thread({ id: "thread-2", objective: "新目标", repositories: [] });
    second.context.project.instructions = "新Thread冻结约定";
    view.rerender(<ChatThreadInfo thread={second} />);
    const info = screen.getByRole("dialog");
    expect(within(info).queryByText("只处理当前范围")).toBeNull();
    expect(within(info).queryByText(first.objective)).toBeNull();
    expect(within(info).getByText("新Thread冻结约定")).toBeTruthy();
    expect(within(info).getByText("thread-2")).toBeTruthy();
  });
  it("聊天操作保持返回主会话与工作空间两个独立入口", async () => {
    const user = userEvent.setup();
    const onMain = vi.fn();
    const onWorkspace = vi.fn();
    render(<ChatThreadActions thread={thread()} onMain={onMain} onWorkspace={onWorkspace} />);
    await user.click(screen.getByRole("button", { name: "返回主会话" }));
    expect(onMain).toHaveBeenCalledOnce();
    expect(onWorkspace).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "工作空间" }));
    expect(onWorkspace).toHaveBeenCalledOnce();
  });
});
