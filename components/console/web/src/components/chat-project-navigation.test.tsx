/** @vitest-environment jsdom */
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import { purgeLocalChatStore } from "../lib/local-chat-store/client";
import { ChatProjectNavigation } from "./chat-project-navigation";
import type { ChatProjectThread } from "../api/chat-projects";

vi.mock("../api/chat-projects", () => ({ listChatProjects: vi.fn(), listChatProjectThreads: vi.fn(), createChatProject: vi.fn(), updateChatProject: vi.fn(), purgeChatProject: vi.fn(), bindChatProjectMain: vi.fn(), listChatProjectMemories: vi.fn(), upsertChatProjectMemory: vi.fn(), deleteChatProjectMemory: vi.fn(), listChatProjectMemoryHistory: vi.fn(), restoreChatProjectMemory: vi.fn() }));
vi.mock("../api/chat-conversation-archive", () => ({
  archiveQuickChatConversation: vi.fn(),
  listArchivedQuickChats: vi.fn(),
  archivedQuickChatsQueryKey: (workspaceId: string, userId?: string) => ["chat-archived-conversations", workspaceId, "cloud", userId] as const,
}));
vi.mock("../lib/http-api", () => ({ listChatConversations: vi.fn(), deleteChatConversation: vi.fn(), renameChatConversation: vi.fn(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn(), getRoleIMIdentityStatus: vi.fn(), listWorkspaceConnectorDefinitions: vi.fn(), prepareChatConversation: vi.fn(), getChatConversation: vi.fn() }));
vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn(), listProjectRepositoryClones: vi.fn(), startProjectRepositoryClone: vi.fn() }));
vi.mock("../api/chat-thread-lifecycle", () => ({ archiveChatProjectThread: vi.fn() }));
import * as archiveApi from "../api/chat-conversation-archive";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import * as api from "../api/chat-projects";
import * as chat from "../lib/http-api";
import * as repositories from "../api/chat-project-repositories";
const project = { id: "p-1", userId: "u-1", workspaceId: "w-1", name: "控制台完整名称", mainConversationId: "main", rootPath: "/workspace/projects/console", instructions: "", revision: 2, archived: false, createdAt: "2026-09-19", updatedAt: "2026-09-19" };
const thread = { id: "child", workspaceId: "w-1", projectId: "p-1", parentConversationId: "main", name: "子讨论", title: "子讨论完整名称", activeTurnCount: 0, revision: 2, state: "ready", source: "user", kind: "discussion" } as unknown as ChatProjectThread;
function Harness({ available, userId }: { available: boolean; userId: string }) {
  const location = useLocation();
  return <><ChatProjectNavigation workspaceId="w-1" userId={userId} en={false} search={location.search} cloudEnvironmentAvailable={available} /><div data-testid="location">{location.pathname}{location.search}</div></>;
}
function setup(entry = "/w/w-1/chat", available = true, userId = "u-1") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const tree = (active: boolean, owner: string) => <QueryClientProvider client={client}><MemoryRouter initialEntries={[entry]}><Harness available={active} userId={owner} /></MemoryRouter></QueryClientProvider>;
  const view = render(tree(available, userId));
  return { ...view, client, change: (active: boolean, owner = userId) => view.rerender(tree(active, owner)) };
}
afterEach(async () => { cleanup(); vi.clearAllMocks(); await purgeLocalChatStore("u-1"); });
beforeAll(async () => {
  await import("./chat-project-dialogs");
}, 20_000);
beforeEach(() => {
  window.localStorage.clear();
  vi.mocked(api.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
  vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
  vi.mocked(chat.listChatConversations).mockResolvedValue([]);
  vi.mocked(archiveApi.listArchivedQuickChats).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(repositories.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(repositories.listProjectRepositoryClones).mockResolvedValue({ jobs: [] });
});
describe("SkyBot 项目侧栏", () => {
  it("当前项目深链自动展开，整行进入固定主会话并独立切换子Thread", async () => {
    window.localStorage.setItem('fusion-chat-section-collapsed:["u-1","w-1","cloud","projects"]', "true");
    window.localStorage.setItem('fusion-project-collapsed:["u-1","w-1","cloud","p-1"]', "true");
    const user = userEvent.setup();
    setup("/w/w-1/chat?mode=agent&project=p-1&conversation=main");
    await screen.findByRole("link", { name: thread.title });
    const route = screen.getByTestId("location").textContent;
    await user.click(screen.getByRole("link", { name: project.name }));
    expect(screen.queryByRole("link", { name: thread.title })).toBeNull();
    expect(screen.getByTestId("location").textContent).toBe(route);
    await user.click(screen.getByRole("link", { name: project.name }));
    const row = screen.getByRole("link", { name: project.name });
    expect(row.getAttribute("href")).toBe(route);
    expect(row.getAttribute("aria-current")).toBe("location");
    expect(screen.queryByRole("link", { name: "主会话" })).toBeNull();
    expect(row.querySelectorAll("svg")).toHaveLength(1);
    expect(row.querySelector(".lucide-chevron-right")).toBeNull();
  });

  it.each(["Quick Chat", "Projects"])("%s 标题直接折叠且无需更多菜单，键盘切换不改路由或触发创建", async title => {
    const user = userEvent.setup();
    setup();
    await screen.findByRole("link", { name: project.name });
    const heading = screen.getByRole("heading", { name: title });
    const trigger = within(heading).getByRole("button", { name: title });
    expect(screen.queryByRole("button", { name: `更多操作: ${title}` })).toBeNull();
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    await user.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat");
    await user.keyboard("{Enter}");
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    await user.keyboard(" ");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    await user.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("link", { name: project.name })).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat");
    expect(chat.prepareChatConversation).not.toHaveBeenCalled();
  });

  it("底部统一展示“已归档”合并计数入口，点击跳转到主画布归档视图并高亮当前态", async () => {
    vi.mocked(api.listChatProjects).mockResolvedValue({ items: [{ ...project, archived: true }], total: 1 });
    vi.mocked(archiveApi.listArchivedQuickChats).mockResolvedValue({
      items: [{ id: "qc-arch-1", userId: "u-1", workspaceId: "w-1", type: "agent_session", title: "归档会话", archived: true, createdAt: "2026-09-19", updatedAt: "2026-09-19" }],
      total: 2,
    });
    const user = userEvent.setup();
    setup("/w/w-1/chat?mode=agent&conversation=quick-1");
    const entry = await screen.findByRole("button", { name: "已归档" });
    await waitFor(() => expect(entry.textContent).toContain("3"));
    expect(entry.hasAttribute("aria-haspopup")).toBe(false);
    await user.click(entry);
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat?mode=agent&view=archived"));
    expect(screen.getByRole("button", { name: "已归档" }).getAttribute("aria-current")).toBe("page");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("Quick Chat 支持直接归档并在底部提示卡一键撤销归档", async () => {
    const qc = { id: "qc-1", userId: "u-1", workspaceId: "w-1", type: "agent_session" as const, title: "临时会话", archived: false, createdAt: "2026-09-19", updatedAt: "2026-09-19" };
    let isArchived = false;
    vi.mocked(chat.listChatConversations).mockImplementation(async () => (isArchived ? [] : [qc]));
    vi.mocked(archiveApi.listArchivedQuickChats).mockImplementation(async () => (isArchived ? { items: [{ ...qc, archived: true }], total: 1 } : { items: [], total: 0 }));
    vi.mocked(archiveApi.archiveQuickChatConversation).mockImplementation(async ({ archived }) => {
      isArchived = archived;
      return { ...qc, archived };
    });
    const user = userEvent.setup();
    setup("/w/w-1/chat?mode=agent&conversation=qc-1");
    await screen.findByRole("link", { name: "临时会话" });
    await user.click(screen.getByRole("button", { name: "更多操作：临时会话" }));
    await user.click(screen.getByRole("menuitem", { name: "归档会话" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: "临时会话" })).toBeNull());
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat?mode=agent&new=1"));
    expect(screen.getByText(/“临时会话”已归档/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "撤销归档" }));
    await screen.findByRole("link", { name: "临时会话" });
    expect(archiveApi.archiveQuickChatConversation).toHaveBeenNthCalledWith(2, { workspaceId: "w-1", conversationId: "qc-1", archived: false });
  });

  it("只保留 Quick Chat 和 Projects，Quick Chat 不重复提供新建入口", async () => {
    const { container } = setup();
    await screen.findByRole("link", { name: project.name });
    expect(screen.getAllByRole("heading")).toHaveLength(2);
    expect(container.querySelector('[data-slot="chat-navigation-repositories"]')).toBeNull();
    const quick = container.querySelector('[data-slot="chat-navigation-quick-chats"]') as HTMLElement;
    expect(within(quick).queryByRole("button", { name: "新建会话" })).toBeNull();
    expect(chat.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("仓库项目沿用 ID 和主会话，新讨论仅导航草稿", async () => {
    vi.mocked(api.listChatProjects).mockResolvedValue({ items: [{ ...project, kind: "repository" }], total: 1 });
    const user = userEvent.setup();
    setup();
    const link = await screen.findByRole("link", { name: project.name });
    expect(link.getAttribute("title")).toBe(project.name);
    expect(link.getAttribute("href")).toBe("/w/w-1/chat?mode=agent&project=p-1&conversation=main");
    await user.click(screen.getByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "新建子讨论" }));
    expect(screen.getByTestId("location").textContent).toContain("mode=agent&project=p-1&new=1&projectRole=discussion");
    expect(chat.prepareChatConversation).not.toHaveBeenCalled();
  });
  it("项目整行导航到固定主会话且只切换一次，更多菜单不触发导航", async () => {
    const user = userEvent.setup();
    setup();
    await screen.findByRole("link", { name: thread.title });
    await user.click(screen.getByRole("link", { name: project.name }));
    expect(screen.queryByRole("link", { name: thread.title })).toBeNull();
    expect(screen.getByRole("link", { name: project.name })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: `更多操作: ${project.name}` }));
    expect(await screen.findByRole("menuitem", { name: "项目设置" })).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat?mode=agent&project=p-1&conversation=main");
    await user.keyboard("{Escape}");
    expect(screen.getByRole("link", { name: project.name }).getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByText("1 个子会话")).toBeTruthy();
    await user.click(screen.getByRole("link", { name: project.name }));
    expect(screen.getByRole("link", { name: thread.title })).toBeTruthy();
  });
  it("项目行键盘切换与菜单操作隔离，折叠摘要排除归档Thread", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [{ ...thread, activeTurnCount: 1 }, { ...thread, id: "archived", archived: true }], total: 2 });
    const user = userEvent.setup();
    setup();
    await screen.findByRole("link", { name: thread.title });
    const row = screen.getByRole("link", { name: project.name });
    row.focus();
    await user.keyboard("{Enter}");
    expect(row.getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByText("1 个子会话", { exact: false }).textContent).toBe("1 个子会话 · 1 个进行中");
    await user.keyboard(" ");
    expect(row.getAttribute("aria-expanded")).toBe("true");
    await user.click(screen.getByRole("button", { name: `更多操作: ${project.name}` }));
    expect(row.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("menuitem", { name: "归档项目" })).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat?mode=agent&project=p-1&conversation=main");
  });
  it("子讨论单图标、保留主会话并选择右侧 Thread，归档项隐藏", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [thread, { ...thread, id: "closed", title: "关闭条目", archived: true }], total: 2 });
    setup();
    const link = await screen.findByRole("link", { name: thread.title });
    expect(link.querySelectorAll("svg")).toHaveLength(1);
    expect(link.getAttribute("title")).toContain("用户创建");
    expect(link.getAttribute("href")).toBe("/w/w-1/chat?mode=agent&project=p-1&conversation=main&panel=threads&thread=child");
    expect(screen.queryByRole("link", { name: "关闭条目" })).toBeNull();
  });
  it("关闭失败可以重试，仅调用归档，成功移除左侧条目", async () => {
    const user = userEvent.setup();
    vi.mocked(archiveChatProjectThread).mockRejectedValueOnce(new Error("offline")).mockImplementationOnce(async () => {
      vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [{ ...thread, archived: true }], total: 1 });
      return { ...thread, archived: true };
    });
    setup();
    await screen.findByRole("link", { name: thread.title });
    await user.click(screen.getByRole("button", { name: `更多操作: ${thread.title}` }));
    await user.click(screen.getByRole("menuitem", { name: "归档" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: thread.title })).toBeNull());
    expect(archiveChatProjectThread).toHaveBeenLastCalledWith({ workspaceId: "w-1", projectId: "p-1", conversationId: "child", archived: true, expectedRevision: thread.revision, idempotencyKey: expect.any(String) }, { kind: "cloud" });
    expect(chat.deleteChatConversation).not.toHaveBeenCalled();
  });
  it("子Thread菜单重命名复用会话API，失败保留草稿且成功刷新标题", async () => {
    const user = userEvent.setup();
    vi.mocked(chat.renameChatConversation).mockRejectedValueOnce(new Error("offline")).mockImplementationOnce(async (_ws, _id, title) => {
      vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [{ ...thread, title }], total: 1 });
      return { id: thread.id, workspaceId: thread.workspaceId, title } as never;
    });
    setup();
    await user.click(await screen.findByRole("button", { name: `更多操作: ${thread.title}` }));
    await user.click(screen.getByRole("menuitem", { name: "重命名" }));
    const input = screen.getByRole("textbox");
    await user.clear(input);
    await user.type(input, "协议兼容范围");
    await user.click(screen.getByRole("button", { name: "保存" }));
    await screen.findByRole("alert");
    expect(input).toHaveProperty("value", "协议兼容范围");
    await user.click(screen.getByRole("button", { name: "保存" }));
    await screen.findByRole("link", { name: "协议兼容范围" });
    expect(chat.renameChatConversation).toHaveBeenLastCalledWith("w-1", "child", "协议兼容范围", { kind: "cloud" });
    expect(chat.deleteChatConversation).not.toHaveBeenCalled();
    expect(archiveChatProjectThread).not.toHaveBeenCalled();
  });
  it("读取失权时隐藏缓存，停止环境后隐藏项目和子讨论", async () => {
    const view = setup();
    await screen.findByRole("link", { name: thread.title });
    vi.mocked(api.listChatProjectThreads).mockRejectedValue(Object.assign(new Error("forbidden"), { status: 403 }));
    await view.client.invalidateQueries({ queryKey: ["chat-project-threads"] });
    await waitFor(() => expect(screen.queryByRole("link", { name: thread.title })).toBeNull());
    view.change(false);
    expect(screen.queryByRole("link", { name: project.name })).toBeNull();
    expect(screen.getAllByRole("heading")).toHaveLength(2);
  });
  it("旧会话等待后端统一投影，未投影前不跳到主区", async () => {
    vi.mocked(chat.listChatConversations).mockResolvedValue([{ id: "legacy", workspaceId: "w-1", userId: "u-1", projectId: "p-1", title: "历史讨论" }] as never);
    setup();
    await screen.findByRole("link", { name: thread.title });
    expect(screen.queryByRole("link", { name: "历史讨论" })).toBeNull();
  });
  it("临时后台错误保留已有内容并标注同步延迟", async () => {
    const view = setup();
    await screen.findByRole("link", { name: thread.title });
    vi.mocked(api.listChatProjectThreads).mockRejectedValue(new Error("offline"));
    vi.mocked(api.listChatProjects).mockRejectedValue(new Error("offline"));
    await view.client.invalidateQueries();
    expect(screen.getByRole("link", { name: thread.title })).toBeTruthy();
    expect(screen.getByRole("link", { name: project.name })).toBeTruthy();
    await waitFor(() => expect(screen.getAllByText(/刷新失败，显示上次同步内容/).length).toBeGreaterThan(0));
    vi.mocked(api.listChatProjects).mockClear();
    vi.mocked(chat.listChatConversations).mockClear();
    await userEvent.click(screen.getByRole("button", { name: "重新加载" }));
    expect(api.listChatProjects).toHaveBeenCalled();
    expect(chat.listChatConversations).toHaveBeenCalled();
  });
  it("折叠项目仍显示等待本人输入数量", async () => {
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [{ ...thread, activeTurnCount: 1, overview: { executionState: "waiting_input" } }], total: 1 });
    const user = userEvent.setup();
    setup();
    await screen.findByLabelText("1 个 Thread 等待你输入");
    await user.click(screen.getByRole("link", { name: project.name }));
    expect(screen.getByLabelText("1 个 Thread 等待你输入")).toBeTruthy();
    expect(screen.queryByRole("link", { name: thread.title })).toBeNull();
    expect(api.listChatProjectThreads).toHaveBeenCalledTimes(1);
  });
  it("更多菜单项目设置仍提供属性与仓库能力", async () => {
    const user = userEvent.setup();
    setup();
    await user.click(await screen.findByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "项目设置" }));
    expect(await screen.findByRole("dialog", { name: `${project.name} 设置` }, { timeout: 5_000 })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "名称" })).toHaveProperty("value", project.name);
    expect(screen.queryByRole("switch")).toBeNull();
    await user.click(screen.getByRole("tab", { name: "Git 仓库" }));
    expect(screen.getByRole("region", { name: "项目 Git 仓库" })).toBeTruthy();
    expect(api.listChatProjectMemories).not.toHaveBeenCalled();
  });
  it("记忆深链继续定位真实项目资料", async () => {
    vi.mocked(api.listChatProjectMemories).mockResolvedValue({ items: [{ id: "memory-p", projectId: "p-1", title: "发布检查", content: "先验证兼容性", revision: 1, disabled: false }], total: 1 } as never);
    setup("/w/w-1/chat?mode=agent&project=p-1&memoryId=memory-p");
    expect(await screen.findByRole("dialog", { name: `${project.name} 项目记忆` })).toBeTruthy();
    await waitFor(() => expect(document.querySelector('[data-memory-id="memory-p"]')).toBeTruthy());
  });
  it("用户未就绪禁用创建且不查询", () => {
    setup("/w/w-1/chat", true, "");
    expect(screen.getByRole("button", { name: "新建项目" }).hasAttribute("disabled")).toBe(true);
    expect(screen.queryByRole("button", { name: "新建会话" })).toBeNull();
    expect(api.listChatProjects).not.toHaveBeenCalled();
  });
  it("云环境停止隐藏缓存且停止查询，恢复立即读取项目、Quick Chat和Thread", async () => {
    vi.mocked(chat.listChatConversations).mockResolvedValue([{ id: "quick", workspaceId: "w-1", userId: "u-1", title: "原快速对话", type: "agent_session" }] as never);
    const view = setup();
    await screen.findByRole("link", { name: thread.title });
    await screen.findByRole("link", { name: "原快速对话" });
    view.change(false);
    expect(screen.queryByRole("link", { name: project.name })).toBeNull();
    expect(screen.queryByRole("link", { name: thread.title })).toBeNull();
    expect(screen.queryByRole("link", { name: "原快速对话" })).toBeNull();
    await view.client.invalidateQueries();
    expect(api.listChatProjects).toHaveBeenCalledTimes(1);
    expect(chat.listChatConversations).toHaveBeenCalledTimes(1);
    expect(api.listChatProjectThreads).toHaveBeenCalledTimes(1);
    vi.mocked(api.listChatProjects).mockResolvedValue({ items: [{ ...project, name: "恢复项目" }], total: 1 });
    vi.mocked(chat.listChatConversations).mockResolvedValue([{ id: "quick-new", workspaceId: "w-1", userId: "u-1", title: "恢复快速对话", type: "agent_session" }] as never);
    vi.mocked(api.listChatProjectThreads).mockResolvedValue({ items: [{ ...thread, title: "恢复子讨论" }], total: 1 });
    view.change(true);
    await screen.findByRole("link", { name: "恢复项目" });
    await screen.findByRole("link", { name: "恢复快速对话" });
    await screen.findByRole("link", { name: "恢复子讨论" });
    expect(api.listChatProjects).toHaveBeenCalledTimes(2);
    expect(chat.listChatConversations).toHaveBeenCalledTimes(2);
    expect(api.listChatProjectThreads).toHaveBeenCalledTimes(2);
  });
  it("云环境停止不保留旧读取错误，恢复后重新查询", async () => {
    vi.mocked(api.listChatProjects).mockRejectedValue(new Error("offline"));
    vi.mocked(chat.listChatConversations).mockRejectedValue(new Error("offline"));
    const view = setup();
    await screen.findByRole("alert");
    view.change(false);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getAllByRole("heading")).toHaveLength(2);
    await view.client.invalidateQueries();
    expect(api.listChatProjects).toHaveBeenCalledTimes(1);
    expect(chat.listChatConversations).toHaveBeenCalledTimes(1);
    vi.mocked(api.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
    vi.mocked(chat.listChatConversations).mockResolvedValue([]);
    view.change(true);
    await screen.findByRole("link", { name: project.name });
    await screen.findByRole("link", { name: thread.title });
    expect(screen.queryByRole("alert")).toBeNull();
    expect(api.listChatProjects).toHaveBeenCalledTimes(2);
    expect(chat.listChatConversations).toHaveBeenCalledTimes(2);
  });
  it("新菜单设置切换基本和Git标签保留草稿，保存pending禁止Escape与关闭", async () => {
    const user = userEvent.setup();
    let release!: (value: typeof project) => void;
    vi.mocked(api.updateChatProject).mockImplementation(() => new Promise(resolve => { release = resolve; }));
    setup();
    await user.click(await screen.findByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "项目设置" }));
    const dialog = await screen.findByRole("dialog", { name: `${project.name} 设置` });
    await user.type(within(dialog).getByRole("textbox", { name: "名称" }), "草稿");
    await user.click(within(dialog).getByRole("tab", { name: "Git 仓库" }));
    await user.click(within(dialog).getByRole("tab", { name: "基本设置" }));
    expect(within(dialog).getByRole("textbox", { name: "名称" })).toHaveProperty("value", `${project.name}草稿`);
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(api.updateChatProject).toHaveBeenCalledTimes(1));
    expect(within(dialog).getByRole("button", { name: "关闭" }).hasAttribute("disabled")).toBe(true);
    expect(within(dialog).getByRole("button", { name: `关闭${project.name} 设置` }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    await user.click(within(dialog).getByRole("button", { name: "关闭" }));
    expect(screen.getByRole("dialog", { name: `${project.name} 设置` })).toBeTruthy();
    expect(within(dialog).getByRole("textbox", { name: "名称" })).toHaveProperty("value", `${project.name}草稿`);
    await act(async () => release({ ...project, name: `${project.name}草稿`, revision: 3 }));
    expect(within(dialog).getByRole("button", { name: "关闭" }).hasAttribute("disabled")).toBe(false);
  });
  it("项目记忆409保留标题正文，相同内容重试复用幂等键，改内容换键", async () => {
    const user = userEvent.setup();
    vi.mocked(api.listChatProjectMemories).mockResolvedValue({ items: [{ id: "m-safe", projectId: project.id, title: "原约束", content: "原正文", revision: 4, disabled: false, createdAt: "2026-09-19", updatedAt: "2026-09-19" }], nextCursor: "" });
    vi.mocked(api.upsertChatProjectMemory).mockRejectedValue(new ApiClientError(409, "conflict", "Revision conflict", null));
    setup("/w/w-1/chat?project=p-1&memoryId=m-safe");
    await screen.findByRole("dialog", { name: `${project.name} 项目记忆` });
    await screen.findByText("原约束");
    await user.click(screen.getByRole("button", { name: "修改 原约束" }));
    const title = screen.getByLabelText("记忆标题");
    const body = screen.getByLabelText("记忆内容");
    await user.type(title, "草稿");
    await user.type(body, "草稿正文");
    await user.click(screen.getByRole("button", { name: "保存记忆" }));
    await screen.findByRole("alert");
    expect(title).toHaveProperty("value", "原约束草稿");
    expect(body).toHaveProperty("value", "原正文草稿正文");
    const first = vi.mocked(api.upsertChatProjectMemory).mock.calls[0][0];
    expect(first.expectedRevision).toBe(4);
    expect(first.idempotencyKey).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "保存记忆" }));
    await waitFor(() => expect(api.upsertChatProjectMemory).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.upsertChatProjectMemory).mock.calls[1][0].idempotencyKey).toBe(first.idempotencyKey);
    await user.type(body, "修改");
    await user.click(screen.getByRole("button", { name: "保存记忆" }));
    await waitFor(() => expect(api.upsertChatProjectMemory).toHaveBeenCalledTimes(3));
    expect(vi.mocked(api.upsertChatProjectMemory).mock.calls[2][0].idempotencyKey).not.toBe(first.idempotencyKey);
    expect(title).toHaveProperty("value", "原约束草稿");
    expect(body).toHaveProperty("value", "原正文草稿正文修改");
  });

  it("归档入口先确认影响，取消和Escape均不请求并回焦菜单按钮", async () => {
    const user = userEvent.setup();
    setup();
    const trigger = await screen.findByRole("button", { name: `更多操作: ${project.name}` });
    await user.click(trigger);
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    const dialog = await screen.findByRole("alertdialog", { name: `归档项目“${project.name}”？` });
    expect(within(dialog).getByText(/资料、会话和仓库文件都会保留/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    await user.click(trigger);
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(api.updateChatProject).not.toHaveBeenCalled();
    expect(screen.getByRole("link", { name: project.name })).toBeTruthy();
  });

  it("确认归档当前项目和子Thread，回到Quick Chat，并传入固定版本和cloud环境", async () => {
    const user = userEvent.setup();
    vi.mocked(api.updateChatProject).mockImplementation(async input => {
      const next = { ...project, archived: input.archived, revision: input.expectedRevision + 1 };
      vi.mocked(api.listChatProjects).mockResolvedValue({ items: [next], total: 1 });
      return next;
    });
    setup("/w/w-1/chat?mode=agent&project=p-1&conversation=main&panel=threads&thread=child");
    await user.click(await screen.findByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "归档项目" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: project.name })).toBeNull());
    expect(screen.queryByRole("link", { name: thread.title })).toBeNull();
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat?mode=agent&new=1"));
    expect(api.updateChatProject).toHaveBeenCalledWith({ workspaceId: "w-1", projectId: project.id, name: project.name, instructions: "", archived: true, expectedRevision: 2, idempotencyKey: expect.any(String) }, { kind: "cloud" });
    expect(chat.deleteChatConversation).not.toHaveBeenCalled();
    expect(archiveChatProjectThread).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: `撤销归档：${project.name}` }));
    await screen.findByRole("link", { name: project.name });
    expect(vi.mocked(api.updateChatProject).mock.calls[1]).toMatchObject([{ archived: false, expectedRevision: 3 }, { kind: "cloud" }]);
  });

  it("归档非当前项目保留当前会话路由，取消旧列表请求避免项目重新出现", async () => {
    const user = userEvent.setup();
    const entry = "/w/w-1/chat?mode=agent&conversation=quick";
    let finishList!: (value: { items: typeof project[]; total: number }) => void;
    vi.mocked(api.updateChatProject).mockResolvedValue({ ...project, archived: true, revision: 3 });
    const view = setup(entry);
    await user.click(await screen.findByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    vi.mocked(api.listChatProjects).mockImplementation(() => new Promise(resolve => { finishList = resolve; }));
    void view.client.invalidateQueries({ queryKey: ["chat-projects"] });
    await waitFor(() => expect(finishList).toBeTypeOf("function"));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "归档项目" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    await act(async () => finishList({ items: [project], total: 1 }));
    expect(screen.queryByRole("link", { name: project.name })).toBeNull();
    expect(screen.getByTestId("location").textContent).toBe(entry);
  });

  it("归档失败保留项目和固定版本，列表刷新不换目标，重试复用命令身份", async () => {
    const user = userEvent.setup();
    vi.mocked(api.updateChatProject).mockRejectedValue(new ApiClientError(409, "conflict", "Revision conflict", null));
    const view = setup();
    await user.click(await screen.findByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    vi.mocked(api.listChatProjects).mockResolvedValue({ items: [{ ...project, name: "已被修改的名称", revision: 3 }], total: 1 });
    await view.client.invalidateQueries({ queryKey: ["chat-projects"] });
    const dialog = await screen.findByRole("alertdialog", { name: `归档项目“${project.name}”？` });
    await user.click(within(dialog).getByRole("button", { name: "归档项目" }));
    await within(dialog).findByRole("alert");
    const first = vi.mocked(api.updateChatProject).mock.calls[0][0];
    expect(first).toMatchObject({ projectId: project.id, name: project.name, expectedRevision: 2 });
    await user.click(within(dialog).getByRole("button", { name: "归档项目" }));
    await waitFor(() => expect(api.updateChatProject).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.updateChatProject).mock.calls[1][0]).toEqual(first);
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.getByRole("link", { name: "已被修改的名称" })).toBeTruthy();
  });

  it("归档pending阻止重复操作和关闭，环境切换后旧响应不跳转", async () => {
    const user = userEvent.setup();
    let finish!: (value: typeof project) => void;
    vi.mocked(api.updateChatProject).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
    const entry = "/w/w-1/chat?project=p-1&conversation=main";
    const view = setup(entry);
    await user.click(await screen.findByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.dblClick(within(dialog).getByRole("button", { name: "归档项目" }));
    expect(api.updateChatProject).toHaveBeenCalledTimes(1);
    expect(within(dialog).getByRole("button", { name: "取消" })).toHaveProperty("disabled", true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog")).toBeTruthy();
    view.change(false);
    await act(async () => finish({ ...project, archived: true, revision: 3 }));
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(screen.getByTestId("location").textContent).toBe(entry);
    view.change(true);
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("归档后底部撤销按钮复用同一版本和命令身份，回焦统一入口", async () => {
    const user = userEvent.setup();
    vi.mocked(api.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
    vi.mocked(api.updateChatProject)
      .mockResolvedValueOnce({ ...project, archived: true, revision: 7 })
      .mockRejectedValueOnce(new ApiClientError(409, "conflict", "Revision conflict", null))
      .mockResolvedValueOnce({ ...project, archived: false, revision: 8 });
    setup("/w/w-1/chat?mode=agent&project=p-1&conversation=main");
    await user.click(await screen.findByRole("button", { name: `更多操作: ${project.name}` }));
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "归档项目" }));
    const undo = await screen.findByRole("button", { name: `撤销归档：${project.name}` });
    await user.click(undo);
    expect(await screen.findByRole("alert")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: `撤销归档：${project.name}` }));
    await screen.findByRole("link", { name: project.name });
    const firstRestore = vi.mocked(api.updateChatProject).mock.calls[1];
    const secondRestore = vi.mocked(api.updateChatProject).mock.calls[2];
    expect(firstRestore[0]).toMatchObject({ workspaceId: "w-1", projectId: project.id, name: project.name, archived: false, expectedRevision: 7 });
    expect(firstRestore[0].idempotencyKey).toBeTruthy();
    expect(secondRestore).toEqual(firstRestore);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "已归档" })));
  });

});

it("项目记忆按需打开编辑，冲突重读保留草稿并使用最新版本", async () => {
  const original = { id: "m-review", projectId: project.id, title: "项目交付", content: "原正文", revision: 7, disabled: false, createdAt: "2026-09-19", updatedAt: "2026-09-19" };
  vi.mocked(api.listChatProjectMemories).mockImplementation(async (_workspace, _project, query) => ({ items: [query?.size === 1 ? { ...original, content: "其他人保存的新正文", revision: 8 } : original], nextCursor: "" }));
  vi.mocked(api.upsertChatProjectMemory).mockReset().mockRejectedValueOnce(new ApiClientError(409, "conflict", "Revision conflict", null)).mockResolvedValueOnce({ ...original, revision: 9 });
  setup("/w/w-1/chat?project=p-1&memoryId=m-review");
  const user = userEvent.setup();
  await screen.findByText(original.content);
  expect(screen.queryByRole("textbox", { name: "记忆内容" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "修改 项目交付" }));
  const body = screen.getByRole("textbox", { name: "记忆内容" });
  await user.clear(body);
  await user.type(body, "本地修改的交付要求");
  await user.click(screen.getByRole("button", { name: "保存记忆" }));
  await screen.findByRole("alert");
  expect(api.upsertChatProjectMemory).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 7, content: "本地修改的交付要求" }));
  await user.click(screen.getByRole("button", { name: "查看最新内容" }));
  await screen.findByText("其他人保存的新正文");
  expect(body).toHaveProperty("value", "本地修改的交付要求");
  await user.click(screen.getByRole("button", { name: "保存记忆" }));
  await waitFor(() => expect(api.upsertChatProjectMemory).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 8, content: "本地修改的交付要求", workspaceId: "w-1", projectId: "p-1" })));
});

it("云电脑休眠返回 agent_server_unavailable 时从本地目录秒级水合 Projects 与子讨论且零红字告警", async () => {
  const first = setup("/w/w-1/chat?mode=agent&project=p-1&conversation=main");
  await screen.findByRole("link", { name: project.name });
  await screen.findByRole("link", { name: thread.title });
  // 等待异步写入本地目录完成
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  vi.mocked(api.listChatProjects).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  vi.mocked(api.listChatProjectThreads).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  vi.mocked(chat.listChatConversations).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));

  setup("/w/w-1/chat?mode=agent&project=p-1&conversation=main");
  expect(await screen.findByRole("link", { name: project.name })).toBeTruthy();
  expect(await screen.findByRole("link", { name: thread.title })).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByText(/无法加载子讨论/)).toBeNull();
});

it("Quick Chat 自动将进行中与待处理会话上提排序，并在分组标题行透出状态角标且不破坏折叠按钮名称", async () => {
  vi.mocked(chat.listChatConversations).mockResolvedValue([
    { id: "qc-idle", userId: "u-1", workspaceId: "w-1", type: "agent_session", title: "空闲较新会话", createdAt: "2026-12-07T00:00:00Z", updatedAt: "2026-12-07T10:00:00Z" },
    { id: "qc-queued", userId: "u-1", workspaceId: "w-1", type: "agent_session", title: "排队会话", executionState: "queued", runningTurnCount: 1, createdAt: "2026-12-07T00:00:00Z", updatedAt: "2026-12-07T08:00:00Z" },
    { id: "qc-running", userId: "u-1", workspaceId: "w-1", type: "agent_session", title: "运行中会话", executionState: "running", runningTurnCount: 1, createdAt: "2026-12-07T00:00:00Z", updatedAt: "2026-12-07T07:00:00Z" },
    { id: "qc-failed", userId: "u-1", workspaceId: "w-1", type: "agent_session", title: "失败会话", lastTurnStatus: "failed", createdAt: "2026-12-07T00:00:00Z", updatedAt: "2026-12-07T06:00:00Z" },
    { id: "qc-wait", userId: "u-1", workspaceId: "w-1", type: "agent_session", title: "待答会话", executionState: "waiting_input", createdAt: "2026-12-07T00:00:00Z", updatedAt: "2026-12-07T05:00:00Z" },
  ]);
  const { container } = setup();
  await screen.findByRole("link", { name: "空闲较新会话" });

  const quickSection = container.querySelector('[data-slot="chat-navigation-quick-chats"]') as HTMLElement;
  const heading = within(quickSection).getByRole("heading", { name: "Quick Chat" });
  expect(within(heading).getByRole("button", { name: "Quick Chat" })).toBeTruthy();

  const headingRow = quickSection.querySelector('[data-slot="chat-navigation-heading"]') as HTMLElement;
  expect(within(headingRow).getByLabelText("1 个 Quick Chat 执行失败或受阻").textContent).toBe("1");
  expect(within(headingRow).getByLabelText("1 个 Quick Chat 等待你输入").textContent).toBe("1");
  expect(within(headingRow).getByLabelText("2 个 Quick Chat 运行或排队中").textContent).toBe("2");

  const list = quickSection.querySelector('[data-slot="ungrouped-conversations"]') as HTMLElement;
  const links = within(list).getAllByRole("link");
  expect(links.map((link) => link.textContent)).toEqual([
    "待答会话",
    "失败会话",
    "运行中会话",
    "排队会话",
    "空闲较新会话",
  ]);
});

it("项目记忆弹窗支持停用项展示并恢复，且可查看版本历史与恢复所选版本（含 409 重读）", async () => {
  const user = userEvent.setup();
  const disabledMemory = {
    id: "m-hist",
    projectId: project.id,
    title: "当前标题",
    content: "当前正文",
    revision: 4,
    disabled: true,
    createdAt: "2026-09-19T00:00:00Z",
    updatedAt: "2026-09-19T01:00:00Z",
  };
  vi.mocked(api.listChatProjectMemories).mockResolvedValue({ items: [disabledMemory], nextCursor: "" });
  vi.mocked(api.listChatProjectMemoryHistory).mockResolvedValue({
    items: [
      { id: "v1", revision: 1, title: "初版标题", content: "初版正文", event: "ADD", updatedAt: "2026-09-19T00:00:00Z" },
      { id: "v2", revision: 2, title: "当前标题", content: "当前正文", event: "UPDATE", updatedAt: "2026-09-19T01:00:00Z" },
    ],
    nextCursor: "",
  });
  vi.mocked(api.restoreChatProjectMemory)
    .mockRejectedValueOnce(new ApiClientError(409, "conflict", "Revision conflict", null))
    .mockResolvedValueOnce({ ...disabledMemory, title: "初版标题", content: "初版正文", revision: 6 });

  setup("/w/w-1/chat?project=p-1&memoryId=m-hist");
  const mainDialog = await screen.findByRole("dialog", { name: `${project.name} 项目记忆` });
  expect(await within(mainDialog).findByText("已暂停")).toBeTruthy();

  // Open history via more actions menu
  await user.click(within(mainDialog).getByRole("button", { name: "更多 当前标题" }));
  await user.click(await screen.findByRole("menuitem", { name: "历史记录" }));

  const historyDialog = await screen.findByRole("dialog", { name: "历史记录" });
  expect(await within(historyDialog).findByText("初版正文")).toBeTruthy();
  await user.click(within(historyDialog).getByRole("radio", { name: "历史记录 1" }));
  await user.click(within(historyDialog).getByRole("button", { name: "恢复所选版本" }));

  await within(historyDialog).findByRole("alert");
  vi.mocked(api.listChatProjectMemories).mockResolvedValue({ items: [{ ...disabledMemory, content: "别人改过的最新正文", revision: 5 }], nextCursor: "" });
  await user.click(within(historyDialog).getByRole("button", { name: "查看最新内容" }));
  expect(await within(historyDialog).findByText("别人改过的最新正文")).toBeTruthy();

  await user.click(within(historyDialog).getByRole("button", { name: "恢复所选版本" }));
  await waitFor(() => expect(api.restoreChatProjectMemory).toHaveBeenLastCalledWith(expect.objectContaining({
    workspaceId: "w-1",
    projectId: project.id,
    id: "m-hist",
    revision: 1,
    expectedRevision: 5,
  })));
});
