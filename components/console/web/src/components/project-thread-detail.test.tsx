// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { ProjectThreadDetail, ProjectThreadRuntime, type ThreadChatHeader, type ThreadChatInfo } from "./project-thread-detail";
import { generativePartLoader } from "./assistant-ui/generative-ui/part-loader";
import * as api from "../api/chat-projects";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import * as rpc from "../lib/http-api";
import type { ChatConversationDetail, ChatConversationEvent } from "../lib/types";
import type { ChatProjectThread } from "../api/chat-projects";
import userEvent from "@testing-library/user-event";
import { ApiClientError } from "../api/errors";
vi.mock("../api/chat-thread-lifecycle", () => ({ archiveChatProjectThread: vi.fn() }));
vi.mock("../api/chat-projects", () => ({ captureChatProjectDelivery: vi.fn(), reviewChatProjectThread: vi.fn(), listChatProjectDispatches: vi.fn(), decideChatProjectDispatch: vi.fn(), cancelChatProjectDispatch: vi.fn(), getChatProjectThread: vi.fn() }));
vi.mock("../lib/http-api", () => ({ getChatConversation: vi.fn(), subscribeToChat: vi.fn(() => () => {}) }));
const thread = { id: "child", workspaceId: "ws", projectId: "project", parentConversationId: "main", name: "child", rootPath: "/project/child", context: { project: { id: "project", userId: "user", workspaceId: "ws", name: "Project", rootPath: "/project", revision: 1, instructions: "", archived: false, createdAt: "", updatedAt: "" }, memories: [] }, revision: 1, createdAt: "", updatedAt: "", title: "目标子会话", objective: "独立工作", state: "active", reviewStatus: "pending", activeTurnCount: 0, repositories: [], overview: { boardColumn: "review", executionGeneration: 2, requirementsRevision: 3 } } as ChatProjectThread;
const props = { workspaceId: "ws", projectId: "project", parentConversationId: "main", threadId: "child", environment: { kind: "cloud" } as const, view: "overview" as const, onBack: vi.fn(), onOpenWorkspace: vi.fn() };
function mount(extra: Partial<Parameters<typeof ProjectThreadDetail>[0]> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(<QueryClientProvider client={client}><ProjectThreadDetail {...props} {...extra} /></QueryClientProvider>);
  return { client, ...view };
}
beforeAll(async () => { await generativePartLoader.load(); });
beforeEach(() => { vi.resetAllMocks(); vi.mocked(api.getChatProjectThread).mockResolvedValue(thread); vi.mocked(api.listChatProjectDispatches).mockResolvedValue([]); vi.mocked(rpc.subscribeToChat).mockReturnValue(() => {}); });
afterEach(cleanup);
describe("ProjectThreadDetail", () => {
  it("只读历史保留用户、成员和系统身份及时间", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: thread.id, threadId: thread.id, workspaceId: "ws", projectId: "project", parentConversationId: "main", userId: "user", type: "agent_session", title: "历史", createdAt: "", updatedAt: "" }, messages: [
      { id: "u", conversationId: thread.id, role: "user", text: "用户历史", createdAt: "2026-10-08T00:00:00Z" },
      { id: "m", conversationId: thread.id, role: "system", action: "collaboration_receipt", sender: { kind: "role_agent", agentAssetId: "a", sessionId: "s", displayName: "成员甲" }, text: "成员回执", createdAt: "2026-10-08T00:01:00Z" },
      { id: "s", conversationId: thread.id, role: "system", text: "系统原文", createdAt: "2026-10-08T00:02:00Z" },
    ] });
    mount({ view: "chat" });
    const user = (await screen.findByText("用户历史")).closest("article")!;
    expect(user.classList.contains("justify-end")).toBe(true);
    const member = screen.getByText("成员回执").closest("article")!;
    expect(member.getAttribute("data-chat-layout")).toBe("slack");
    expect(within(member).getByText("成员甲")).toBeTruthy();
    const system = screen.getByText("系统原文").closest("article")!;
    expect(within(system).getByText("系统")).toBeTruthy();
    for (const article of [user, member, system]) expect(article.querySelector("time")?.textContent).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(api.reviewChatProjectThread).not.toHaveBeenCalled();
  });
  it("独立只读历史使用 assistant-ui 消息身份，连续回复与原位更新不合并或重挂载", async () => {
    const detail: ChatConversationDetail = {
      conversation: { id: thread.id, threadId: thread.id, workspaceId: "ws", projectId: "project", parentConversationId: "main", userId: "user", type: "agent_session", title: "独立历史", createdAt: "", updatedAt: "" },
      messages: [
        { id: "reply-a", conversationId: thread.id, role: "assistant", text: "第一条回复", createdAt: "" },
        { id: "reply-b", conversationId: thread.id, role: "assistant", text: "第二条回复", createdAt: "" },
      ],
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const { client, container } = mount({ view: "chat" });
    await screen.findByText("第一条回复");
    const first = container.querySelector('[data-message-id="message:reply-a"]');
    expect(first).toBeTruthy();
    expect(container.querySelectorAll("[data-message-id]")).toHaveLength(2);
    expect(container.querySelector('[data-message-id="message:reply-b"]')?.textContent).toContain("第二条回复");
    await act(async () => client.setQueryData(["chat", "ws", thread.id], { ...detail, messages: [{ ...detail.messages[0], text: "第一条回复继续" }, detail.messages[1]] }));
    await screen.findByText("第一条回复继续");
    expect(container.querySelector('[data-message-id="message:reply-a"]')).toBe(first);
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.queryByRole("button", { name: /发送|开始执行/ })).toBeNull();
  });

  it("只读 Thread 的正式 UI 内容位于消息正文，过程工具不会重复展示", async () => {
    const candidate = { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "s", props: { title: "结果", text: "Thread 卡片" } }] } };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: thread.id, threadId: thread.id, workspaceId: "ws", projectId: "project", parentConversationId: "main", userId: "user", type: "agent_session", title: "历史", createdAt: "", updatedAt: "" },
      messages: [{ id: "reply", conversationId: thread.id, turnId: "turn", role: "assistant", text: "旧正文", createdAt: "", content: [{ type: "text", text: "正式正文" }, { type: "ui", id: "card", format: "fusion.ui/1", candidate }] }],
      events: [{ cursor: 1, sequence: 1, type: "agent.acp", turnId: "turn", occurredAt: "", data: { kind: "message", text: "正式正文" } }, { cursor: 2, sequence: 2, type: "agent.acp", turnId: "turn", occurredAt: "", data: { kind: "tool", toolId: "call", title: "工具", status: "completed", data: { uiArtifact: candidate } } }],
    });
    mount({ view: "chat" });
    const card = await screen.findByText("Thread 卡片");
    expect(card.closest('[data-slot="chat-reply-content"]')).toBeTruthy();
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
    expect(screen.getAllByText("正式正文")).toHaveLength(1);
    expect(screen.queryByText("旧正文")).toBeNull();
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("读取前验证父会话，不让跨主会话详情加载聊天或操作入口", async () => {
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, parentConversationId: "other" });
    const renderChat = vi.fn();
    mount({ view: "chat", renderChat });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(rpc.getChatConversation).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "完整打开工作空间" })).toBeNull();
    expect(renderChat).not.toHaveBeenCalled();
  });
  it("标签工作区允许同项目无父会话讨论，并只回传已核实元信息", async () => {
    const discussion: ChatProjectThread = { ...thread, kind: "discussion", parentConversationId: "", overview: undefined };
    vi.mocked(api.getChatProjectThread).mockResolvedValue(discussion);
    const resolved = vi.fn();
    mount({ tabbed: true, view: "chat", onResolved: resolved, renderChat: (_target, header) => <>{header()}<textarea aria-label="独立讨论草稿" /></> });
    expect(await screen.findByRole("textbox", { name: "独立讨论草稿" })).toBeTruthy();
    await waitFor(() => expect(resolved).toHaveBeenCalledWith(discussion));
    expect(screen.queryByRole("button", { name: "返回 Threads" })).toBeNull();
    expect(screen.queryByRole("button", { name: "关闭 Threads" })).toBeNull();
    expect(rpc.getChatConversation).not.toHaveBeenCalled();
    expect(archiveChatProjectThread).not.toHaveBeenCalled();
  });
  it("标签讨论打开后首次绑定主会话，不重建正文或丢失连续草稿", async () => {
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, kind: "discussion", parentConversationId: "", overview: undefined });
    const renderChat = (_target: ChatProjectThread, header: ThreadChatHeader) => <>{header()}<textarea aria-label="等待主会话绑定的草稿" /></>;
    const { client, rerender } = mount({ tabbed: true, parentConversationId: "", view: "chat", renderChat });
    const input = await screen.findByRole("textbox", { name: "等待主会话绑定的草稿" });
    const user = userEvent.setup();
    await user.click(input); await user.keyboard("绑定前草稿");
    rerender(<QueryClientProvider client={client}><ProjectThreadDetail {...props} tabbed view="chat" renderChat={renderChat} /></QueryClientProvider>);
    expect(screen.getByRole("textbox", { name: "等待主会话绑定的草稿" })).toBe(input);
    expect(document.activeElement).toBe(input);
    await user.keyboard("继续编辑");
    expect((input as HTMLTextAreaElement).value).toBe("绑定前草稿继续编辑");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(archiveChatProjectThread).not.toHaveBeenCalled();
  });
  it.each([
    { label: "其他 Thread ID", changes: { id: "foreign" }, discussion: true, tabbed: true },
    { label: "其他 Workspace", changes: { workspaceId: "foreign" }, discussion: true, tabbed: true },
    { label: "其他 Project", changes: { projectId: "foreign" }, discussion: true, tabbed: true },
    { label: "仍绑定其他父会话的讨论", changes: { parentConversationId: "other-main" }, discussion: true, tabbed: true },
    { label: "执行 Thread 缺少父会话", changes: { parentConversationId: "" }, discussion: false, tabbed: true },
    { label: "执行 Thread 属于其他父会话", changes: { parentConversationId: "other-main" }, discussion: false, tabbed: true },
    { label: "非标签入口的无父会话讨论", changes: {}, discussion: true, tabbed: false },
  ])("$label 不得借 tabbed 的独立讨论许可打开聊天", async ({ changes, discussion, tabbed }) => {
    const candidate: ChatProjectThread = { ...thread, ...(discussion ? { kind: "discussion", parentConversationId: "" } as const : {}), ...changes };
    vi.mocked(api.getChatProjectThread).mockResolvedValue(candidate);
    const renderChat = vi.fn(); const resolved = vi.fn();
    mount({ tabbed, view: "chat", renderChat, onResolved: resolved });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(renderChat).not.toHaveBeenCalled();
    expect(resolved).not.toHaveBeenCalled();
    expect(rpc.getChatConversation).not.toHaveBeenCalled();
    expect(rpc.subscribeToChat).not.toHaveBeenCalled();
  });
  it("主会话绑定变化时，旧父会话的缓存元信息不能先于重新核验显示", () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(["chat-project-thread", "ws", "cloud", "project", "child"], { ...thread, parentConversationId: "old-main" });
    vi.mocked(api.getChatProjectThread).mockReturnValue(new Promise(() => {}));
    const renderChat = vi.fn(); const resolved = vi.fn();
    render(<QueryClientProvider client={client}><ProjectThreadDetail {...props} view="chat" tabbed onResolved={resolved} renderChat={renderChat} /></QueryClientProvider>);
    expect(renderChat).not.toHaveBeenCalled();
    expect(resolved).not.toHaveBeenCalled();
    expect(screen.queryByRole("heading", { name: thread.title })).toBeNull();
  });
  it("切换Thread后迟到HTTP与旧SSE epoch不能污染新详情或主会话", async () => {
    const detail = (id: string, text: string): ChatConversationDetail => ({ conversation: { id, threadId: id, workspaceId: "ws", projectId: "project", parentConversationId: "main", userId: "user", type: "agent_session", title: id, createdAt: "", updatedAt: "" }, messages: [{ id: `${id}-message`, conversationId: id, role: "assistant", text, createdAt: "" }], turns: [], events: [] });
    vi.mocked(api.getChatProjectThread).mockImplementation(async (_ws, _project, id) => ({ ...thread, id, title: id }));
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => detail(id, `${id} 的记录`));
    const unsubscribe = vi.fn();
    vi.mocked(rpc.subscribeToChat).mockReturnValue(unsubscribe);
    const { client, rerender } = mount({ view: "chat" });
    await screen.findByText("child 的记录");
    await waitFor(() => expect(rpc.subscribeToChat).toHaveBeenCalled());
    const oldReceive = vi.mocked(rpc.subscribeToChat).mock.calls[0][3];
    let resolveOld!: (value: ChatConversationDetail) => void;
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === "child" ? new Promise<ChatConversationDetail>(resolve => { resolveOld = resolve; }) : detail(id, `${id} 的记录`));
    void client.invalidateQueries({ queryKey: ["chat", "ws", "child"], exact: true });
    await waitFor(() => expect(resolveOld).toBeTypeOf("function"));
    client.setQueryData(["chat", "ws", "main"], { messages: ["主记录"] });
    rerender(<QueryClientProvider client={client}><ProjectThreadDetail {...props} threadId="child-b" view="chat" /></QueryClientProvider>);
    await screen.findByText("child-b 的记录");
    expect(unsubscribe).toHaveBeenCalled();
    const event: ChatConversationEvent = { cursor: 10, sequence: 10, type: "agent.acp", turnId: "turn", data: {}, occurredAt: "" };
    await act(async () => { oldReceive(event); resolveOld(detail("child", "迟到旧响应")); });
    expect(screen.queryByText("迟到旧响应")).toBeNull();
    expect(screen.getByText("child-b 的记录")).toBeTruthy();
    expect(client.getQueryData(["chat", "ws", "main"])).toEqual({ messages: ["主记录"] });
    expect(client.getQueryData<ChatConversationDetail>(["chat", "ws", "child-b"])?.events).toEqual([]);
    const newReceive = vi.mocked(rpc.subscribeToChat).mock.calls.find(call => call[1] === "child-b")![3];
    await act(async () => newReceive(event));
    expect(client.getQueryData<ChatConversationDetail>(["chat", "ws", "child-b"])?.events).toHaveLength(1);
  });
  it("子聊天回包身份失配时清缓存并隐藏内容，不能展示其他会话消息", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "other", threadId: "other", workspaceId: "ws", projectId: "project", parentConversationId: "main", userId: "user", type: "agent_session", title: "other", createdAt: "", updatedAt: "" }, messages: [{ id: "sensitive", conversationId: "other", role: "assistant", text: "其他会话敏感消息", createdAt: "" }] });
    const { client } = mount({ view: "chat" });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("其他会话敏感消息")).toBeNull();
    await waitFor(() => expect(client.getQueryData(["chat", "ws", "child"])).toBeUndefined());
    expect(rpc.subscribeToChat).not.toHaveBeenCalled();
  });
  it("概览显示当前代次业务进展与证据来源，不把updatedAt作为进展时间", async () => {
    const occurredAt = "2026-10-20T01:00:00Z";
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, updatedAt: "2026-10-20T10:00:00Z", overview: { ...thread.overview, progress: { summary: "交付证据已持久化", sourceRef: "delivery/current", kind: "delivery", occurredAt }, lastProgressAt: occurredAt } });
    mount();
    expect(await screen.findByText("交付证据已持久化")).toBeTruthy();
    expect(screen.getByLabelText("可信业务进展").querySelector("time")?.dateTime).toBe(occurredAt);
    expect(screen.getByText(/delivery\/current/)).toBeTruthy();
    expect(screen.queryByText("2026-10-20T10:00:00Z")).toBeNull();
  });
  it("执行和验收状态使用用户文案，协议码不作为详情正文", async () => {
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, overview: { ...thread.overview, executionState: "waiting_input", reviewState: "changes_requested" } });
    mount();
    expect(await screen.findByText("等待输入", { exact: true })).toBeTruthy();
    expect(screen.getByText("验收未通过", { exact: true })).toBeTruthy();
    expect(screen.queryByText("waiting_input", { exact: true })).toBeNull();
    expect(screen.queryByText("changes_requested", { exact: true })).toBeNull();
  });
  it("旧代次交付不冒充当前代次交付", async () => {
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, overview: { ...thread.overview, latestDelivery: { id: "stale", digest: "abc", threadId: thread.id, turnId: "turn", executionStatus: "succeeded", executionGeneration: 1, requirementsRevision: 3, verification: [], createdAt: "" } } });
    mount({ view: "delivery" });
    expect(await screen.findByText(/尚无当前代次的有效交付/)).toBeTruthy();
    expect(screen.queryByText("stale")).toBeNull();
  });
  it.each([false, true])("验收和证据采集都绑定当前交付，测试未运行不能伪装通过（运行实况=%s）", async runtime => {
    const delivery = { id: "delivery-2", digest: "digest-2", threadId: thread.id, turnId: "turn", executionStatus: "succeeded", executionGeneration: 2, requirementsRevision: 3, verification: [{ name: "tests", status: "not_run" as const }], createdAt: "" };
    const current = { ...thread, overview: { ...thread.overview, latestDelivery: delivery } };
    vi.mocked(api.getChatProjectThread).mockResolvedValue(current);
    vi.mocked(api.captureChatProjectDelivery).mockResolvedValue(delivery);
    vi.mocked(api.reviewChatProjectThread).mockResolvedValue(current);
    const { client } = mount({ view: "delivery", ...(runtime ? { renderChat: (value: ChatProjectThread, header: ThreadChatHeader) => <>{header()}<ProjectThreadRuntime thread={value} environment={{ kind: "cloud" }} /></> } : {}) });
    const user = userEvent.setup();
    expect(await screen.findByText("未执行验证")).toBeTruthy();
    for (const label of ["执行状态", "验收状态"]) expect(screen.getAllByText(label, { exact: true })).toHaveLength(1);
    expect(screen.getByText("delivery-2", { exact: true })).toBeTruthy();
    expect(screen.getByText("digest-2", { exact: true })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "验收备注" })).toBeTruthy();
    expect(screen.queryByText("not_run", { exact: true })).toBeNull();
    expect(screen.queryByText("succeeded", { exact: true })).toBeNull();
    expect(screen.queryByText("pending", { exact: true })).toBeNull();
    expect(screen.queryByText("已验证通过")).toBeNull();
    await user.click(screen.getByRole("button", { name: "采集工作区证据" }));
    await waitFor(() => expect(api.captureChatProjectDelivery).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "ws", projectId: "project", conversationId: "child", deliveryId: "delivery-2", idempotencyKey: expect.any(String) }), { kind: "cloud" }));
    await screen.findByText(/已采集新的不可变交付证据/);
    expect(screen.getByRole("button", { name: "接受此交付" }).hasAttribute("disabled")).toBe(false);
    expect(screen.getByRole("button", { name: "要求返工" }).hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "接受此交付" }));
    await waitFor(() => expect(api.reviewChatProjectThread).toHaveBeenCalledWith(expect.objectContaining({ conversationId: "child", status: "accepted", note: "", deliveryId: "delivery-2", deliveryDigest: "digest-2", requirementsRevision: 3, executionGeneration: 2, expectedRevision: 1 }), { kind: "cloud" }));
    await user.type(screen.getByRole("textbox", { name: "验收备注" }), "需要补充边界测试");
    expect(screen.getByRole("button", { name: "要求返工" }).hasAttribute("disabled")).toBe(false);
    await act(async () => client.setQueryData(["chat-project-thread", "ws", "cloud", "project", "child"], { ...current, revision: 2 }));
    await waitFor(() => expect(screen.getByRole("button", { name: "接受此交付" }).hasAttribute("disabled")).toBe(true));
    expect(screen.getByRole("button", { name: "核对最新提案" })).toBeTruthy();
  });
  it.each([new Error("offline"), new ApiClientError(502, "bad_gateway", "unavailable", null)])("后台临时故障保留已验证聊天的输入节点、焦点和草稿（%s）", async error => {
    const user = userEvent.setup();
    const { client } = mount({ view: "chat", renderChat: (_thread, header) => <>{header()}<textarea aria-label="Thread 输入" /></> });
    const input = await screen.findByRole("textbox", { name: "Thread 输入" });
    await user.click(input);
    await user.keyboard("a");
    vi.mocked(api.getChatProjectThread).mockRejectedValue(error);
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await screen.findByText("Thread 信息更新失败，已保留当前会话与草稿。请重试后再发送。");
    expect(screen.getByRole("textbox", { name: "Thread 输入" })).toBe(input);
    expect(document.activeElement).toBe(input);
    await user.keyboard("bc");
    expect((input as HTMLTextAreaElement).value).toBe("abc");
    vi.mocked(api.getChatProjectThread).mockResolvedValue(thread);
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(screen.getByRole("textbox", { name: "Thread 输入" })).toBe(input);
    expect(document.activeElement).toBe(input);
    expect((input as HTMLTextAreaElement).value).toBe("abc");
  });

  it.each([
    { status: 401, code: "unauthorized" }, { status: 403, code: "forbidden" }, { status: 404, code: "not_found" },
    { status: 502, code: "chat.thread_scope_mismatch" }, { status: 502, code: "chat.thread_execution_mismatch" },
  ])("资源不可访问（$status/$code）后隐藏详情并清除子会话缓存，保留主会话缓存", async ({ status, code }) => {
    const { client } = mount({ view: "chat", renderChat: (_thread, header) => <>{header()}<p>子会话聊天</p></> });
    await screen.findByRole("heading", { name: thread.title });
    client.setQueryData(["chat", "ws", "main"], { messages: ["主会话"] });
    client.setQueryData(["chat", "ws", "child"], { messages: ["敏感子会话"] });
    vi.mocked(api.getChatProjectThread).mockRejectedValue(new ApiClientError(status, code, "unavailable", null));
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread", "ws", "cloud", "project", "child"] }); });
    expect(await screen.findByRole("alert")).toBeTruthy();
    await waitFor(() => expect(client.getQueryData(["chat", "ws", "child"])).toBeUndefined());
    expect(client.getQueryData(["chat", "ws", "main"])).toEqual({ messages: ["主会话"] });
    expect(screen.queryByRole("heading", { name: thread.title })).toBeNull();
  });
  it("默认聊天可输入区由调用方渲染，信息浮层保留背景与工作空间且 Escape 回焦", async () => {
    const user = userEvent.setup();
    const renderChat = vi.fn((_thread: ChatProjectThread, header: (tools?: ReactNode) => ReactNode) => <>{header()}<textarea aria-label="Thread 输入" /></>);
    const onClose = vi.fn();
    mount({ view: "chat", renderChat, onClose });
    const input = await screen.findByRole("textbox", { name: "Thread 输入" });
    await user.type(input, "独立草稿");
    expect(renderChat).toHaveBeenCalledWith(expect.objectContaining({ id: "child" }), expect.anything(), expect.objectContaining({ open: false, onOpen: expect.any(Function) }));
    const trigger = screen.getByRole("button", { name: "Thread 信息" });
    await user.click(trigger);
    const info = screen.getByRole("dialog", { name: "Thread 信息" });
    expect(within(info).getByText("独立工作")).toBeTruthy();
    await user.click(within(info).getByRole("tab", { name: "工作空间" }));
    expect(within(info).getByText("/project/child")).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Thread 信息" })).toBeNull();
    expect(document.activeElement).toBe(trigger);
    expect((screen.getByRole("textbox", { name: "Thread 输入" }) as HTMLTextAreaElement).value).toBe("独立草稿");
    await user.click(screen.getByRole("button", { name: "关闭 Threads" }));
    expect(onClose).toHaveBeenCalledOnce();
  });
  it("信息卡保留 worktree 元信息，本轮指令由独立工具负责", async () => {
    const user = userEvent.setup();
    const longInstructions = "项目约定".repeat(120);
    const repositories = [{ path: "repositories/service", name: "service", worktreePath: "/project/child/repositories/service" }];
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, context: { ...thread.context, project: { ...thread.context.project, instructions: longInstructions } }, repositories });
    mount({ view: "chat", renderChat: (_thread, header) => <>{header()}<p>聊天正文</p></> });
    await user.click(await screen.findByRole("button", { name: "Thread 信息" }));
    const info = screen.getByRole("dialog", { name: "Thread 信息" });
    expect(info.className).toContain("max-h-[var(--radix-popover-content-available-height)]");
    await user.click(within(info).getByRole("tab", { name: "工作空间" }));
    expect(within(info).queryByText(longInstructions)).toBeNull();
    expect(within(info).getByText(repositories[0].worktreePath)).toBeTruthy();
    expect(screen.getByText("聊天正文")).toBeTruthy();
  });
  it("Thread 工具常驻第二行，信息卡只保留背景与工作区元信息", async () => {
    const user = userEvent.setup();
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, acceptanceCriteria: ["背景验收条件"], overview: { ...thread.overview, progress: { summary: "执行进度只在运行实况", sourceRef: "execution/2", kind: "execution", occurredAt: "2026-10-24T00:00:00Z" } } });
    mount({ view: "chat", renderChat: (_thread, header) => <>{header(<button type="button">本轮 Prompt</button>)}<textarea aria-label="Thread 输入" /></> });
    const tool = await screen.findByRole("button", { name: "本轮 Prompt" });
    expect(tool.closest('[data-slot="thread-toolbar"]')).toBeTruthy();
    expect(tool.closest("header")?.querySelector("h3")?.textContent).toBe(thread.title);
    await user.click(screen.getByRole("button", { name: "Thread 信息" }));
    const info = screen.getByRole("dialog", { name: "Thread 信息" });
    expect(within(info).getAllByRole("tab").map(tab => tab.textContent)).toEqual(["背景", "工作空间"]);
    expect(within(info).getByText(thread.objective)).toBeTruthy();
    expect(within(info).getByText("背景验收条件")).toBeTruthy();
    expect(within(info).queryByText("执行进度只在运行实况")).toBeNull();
    expect(within(info).queryByRole("button", { name: "本轮 Prompt" })).toBeNull();
    expect(api.listChatProjectDispatches).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    expect(screen.getByRole("button", { name: "本轮 Prompt" })).toBe(tool);
  });
  it.each(["delivery", "files", "diff"] as const)("旧 %s 意图交给聊天调用方处理，不展开信息卡", async view => {
    const user = userEvent.setup();
    const renderChat = vi.fn((_thread: ChatProjectThread, header: ThreadChatHeader, info: ThreadChatInfo) => <>{header()}<button type="button" onClick={info.onHandled}>已处理旧入口</button></>);
    mount({ view, renderChat });
    await screen.findByRole("heading", { name: thread.title });
    expect(screen.queryByRole("dialog", { name: "Thread 信息" })).toBeNull();
    expect(renderChat).toHaveBeenLastCalledWith(expect.anything(), expect.anything(), expect.objectContaining({ view, open: false, onHandled: expect.any(Function) }));
    await user.click(screen.getByRole("button", { name: "已处理旧入口" }));
    expect(renderChat).toHaveBeenLastCalledWith(expect.anything(), expect.anything(), expect.objectContaining({ view: "chat", open: false }));
  });
  it("运行实况保留完整派发审批与取消，版本变化后先重新核对", async () => {
    const user = userEvent.setup();
    const operation: api.ThreadDispatchOperation = { id: "dispatch", workspaceId: "ws", projectId: "project", parentConversationId: "main", threadId: thread.id, workItemId: "work", operationRevision: 2, revision: 3, requestSha256: "a".repeat(64), phase: "awaiting_approval", title: "待审批的派发", objective: "派发冻结范围", runtimeId: "codex" };
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([operation]);
    vi.mocked(api.decideChatProjectDispatch).mockResolvedValue({ ...operation, phase: "accepted" });
    vi.mocked(api.cancelChatProjectDispatch).mockResolvedValue({ ...operation, phase: "cancel_requested" });
    const { client } = mount({ view: "chat", renderChat: (value, header) => <>{header()}<ProjectThreadRuntime thread={value} environment={{ kind: "cloud" }} /></> });
    await user.click(await screen.findByRole("button", { name: "批准派发" }));
    await waitFor(() => expect(api.decideChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 3, operationRevision: 2, requestSha256: operation.requestSha256, decision: "approve" }), { kind: "cloud" }));
    const updated = { ...operation, revision: 4, phase: "accepted" as const, requestSha256: "b".repeat(64) };
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([updated]);
    await act(async () => client.setQueryData(["chat-project-dispatches", "ws", "cloud", "project", "main"], [updated]));
    await waitFor(() => expect(screen.queryByRole("button", { name: "取消派发" })).toBeNull());
    await user.click(screen.getByRole("button", { name: "核对最新提案" }));
    await user.click(screen.getByRole("button", { name: "取消派发" }));
    await waitFor(() => expect(api.cancelChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 4, requestSha256: "b".repeat(64) }), { kind: "cloud" }));
    expect(screen.queryByText(thread.objective)).toBeNull();
    expect(screen.queryByText(/尚无当前代次的有效交付/)).toBeNull();
  });
  it("旧独立详情仍展示冻结指令与完整视图", async () => {
    vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, context: { ...thread.context, project: { ...thread.context.project, instructions: "旧详情冻结指令" } } });
    mount({ view: "workspace" });
    const info = await screen.findByRole("dialog", { name: "Thread 信息" });
    expect(within(info).getByText("旧详情冻结指令")).toBeTruthy();
    expect(within(info).getAllByRole("tab")).toHaveLength(5);
  });

});


it("普通讨论保留聊天历史与项目资料，不展示交付、验收或执行调度", async () => {
  const discussion = { ...thread, kind: "discussion" as const, source: "user" as const, reviewStatus: undefined, overview: undefined, objective: "" };
  vi.mocked(api.getChatProjectThread).mockResolvedValue(discussion);
  vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: thread.id, workspaceId: "ws", projectId: "project", userId: "user", type: "agent_session", title: "普通讨论", createdAt: "", updatedAt: "" }, messages: [{ id: "reply", conversationId: thread.id, role: "assistant", text: "讨论历史", createdAt: "" }] });
  mount();
  await screen.findByText("讨论历史");
  expect(await screen.findByText("普通讨论")).toBeTruthy();
  expect(screen.getByText("用户发起")).toBeTruthy();
  expect(screen.queryByRole("tab", { name: "交付与验收" })).toBeNull();
  expect(screen.getByRole("tab", { name: "工作空间" })).toBeTruthy();
  expect(api.listChatProjectDispatches).not.toHaveBeenCalled();
});

it("运行中关闭仅归档并保留聊天输入，成功刷新详情、workbench与sidebar", async () => {
  const running = { ...thread, kind: "discussion" as const, activeTurnCount: 1, lastTurnStatus: "running" as const, overview: undefined };
  vi.mocked(api.getChatProjectThread).mockResolvedValue(running);
  vi.mocked(archiveChatProjectThread).mockResolvedValue({ ...running, archived: true, revision: 2 });
  const refreshed = vi.fn();
  const { client } = mount({ view: "chat", onLifecycleChanged: refreshed, renderChat: (_target, header) => <>{header()}<input aria-label="聊天草稿" defaultValue="保留草稿" /></> });
  const invalidate = vi.spyOn(client, "invalidateQueries");
  const input = await screen.findByRole("textbox", { name: "聊天草稿" });
  await userEvent.click(screen.getByRole("button", { name: "Thread 信息" }));
  await userEvent.click(screen.getByRole("button", { name: "关闭会话" }));
  await screen.findByRole("button", { name: "重新打开" });
  expect(screen.getByRole("textbox", { name: "聊天草稿" })).toBe(input);
  expect((input as HTMLInputElement).value).toBe("保留草稿");
  expect(archiveChatProjectThread).toHaveBeenCalledWith({ workspaceId: "ws", projectId: "project", conversationId: "child", archived: true, expectedRevision: 1, idempotencyKey: expect.any(String) }, { kind: "cloud" });
  expect(api.cancelChatProjectDispatch).not.toHaveBeenCalled();
  expect(refreshed).toHaveBeenCalledOnce();
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ["chat-project-workbench", "ws"] });
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ["chat-conversations", "ws"] });
});

it("关闭失败原位保留历史输入并复用命令重试，已关闭会话可重新打开", async () => {
  vi.mocked(archiveChatProjectThread).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ ...thread, archived: true, revision: 2 }).mockResolvedValueOnce({ ...thread, archived: false, revision: 3 });
  mount({ view: "chat", renderChat: (_target, header) => <>{header()}<input aria-label="历史草稿" defaultValue="继续讨论" /></> });
  const input = await screen.findByRole("textbox", { name: "历史草稿" });
  await userEvent.click(screen.getByRole("button", { name: "Thread 信息" }));
  await userEvent.click(screen.getByRole("button", { name: "关闭会话" }));
  await screen.findByRole("alert");
  expect(screen.getByRole("textbox", { name: "历史草稿" })).toBe(input);
  await userEvent.click(screen.getByRole("button", { name: "关闭会话" }));
  await screen.findByRole("button", { name: "重新打开" });
  expect(vi.mocked(archiveChatProjectThread).mock.calls[0][0].idempotencyKey).toBe(vi.mocked(archiveChatProjectThread).mock.calls[1][0].idempotencyKey);
  await userEvent.click(screen.getByRole("button", { name: "重新打开" }));
  await screen.findByRole("button", { name: "关闭会话" });
  expect(vi.mocked(archiveChatProjectThread).mock.calls[2][0]).toMatchObject({ archived: false, expectedRevision: 2 });
});

it("已关闭执行会话仍可查看交付证据，提示先恢复为活跃并隐藏验收与证据采集写操作", async () => {
  const delivery = { id: "archived-delivery", digest: "digest", threadId: thread.id, turnId: "turn", executionStatus: "succeeded", executionGeneration: 2, requirementsRevision: 3, verification: [], createdAt: "" };
  vi.mocked(api.getChatProjectThread).mockResolvedValue({ ...thread, archived: true, overview: { ...thread.overview, latestDelivery: delivery } });
  mount({ view: "delivery" });
  await screen.findByText("archived-delivery");
  expect(screen.getByText(/该 Thread 已归档/)).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "验收备注" })).toBeNull();
  expect(screen.queryByRole("button", { name: "采集工作区证据" })).toBeNull();
  expect(screen.queryByRole("button", { name: "接受此交付" })).toBeNull();
  expect(screen.getByRole("button", { name: "重新打开" })).toBeTruthy();
});

it("Thread 信息浮层右上角关闭按钮仅关闭浮层，不会误触发会话归档", async () => {
  const user = userEvent.setup();
  mount({ view: "chat", renderChat: (_target, header) => <>{header()}<div data-testid="chat-body" /></> });
  await user.click(await screen.findByRole("button", { name: "Thread 信息" }));
  const closeInfo = await screen.findByRole("button", { name: "关闭Thread 信息" });
  expect(screen.getByRole("button", { name: "关闭会话" })).toBeTruthy();
  await user.click(closeInfo);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Thread 信息" })).toBeNull());
  expect(archiveChatProjectThread).not.toHaveBeenCalled();
});

it("展示上游基线来源与关联 Task Flow 跳转入口", async () => {
  const withLinks = {
    ...thread,
    repositories: [{ path: "app", name: "app", baseBranch: "skybot/upstream-1", worktreePath: "/project/child/repositories/app" }],
    upstreamDeliveries: [{ workItemId: "up-1", threadId: "th-up", title: "上游接口改造", deliveryId: "del-up-1", inheritBaseline: true }],
    overview: {
      ...thread.overview,
      linkedTasks: [{ taskId: "task-wf-9", title: "云端端到端验证", status: "running", link: "/tasks/task-wf-9" }],
    },
  } as ChatProjectThread;
  vi.mocked(api.getChatProjectThread).mockResolvedValue(withLinks);
  const { rerender } = mount({ view: "overview" });
  const taskLink = await screen.findByRole("link", { name: "云端端到端验证" });
  expect(taskLink.getAttribute("href")).toBe("/tasks/task-wf-9");
  expect(screen.getByText("running")).toBeTruthy();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup();
  render(<QueryClientProvider client={client}><ProjectThreadDetail {...props} view="workspace" /></QueryClientProvider>);
  expect(await screen.findByText(/skybot\/upstream-1/)).toBeTruthy();
  expect(screen.getByText(/上游接口改造/)).toBeTruthy();
  expect(screen.getByText(/继承分支基线/)).toBeTruthy();
  void rerender;
});
