// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { chatQueryKey } from "../lib/execution-environment";
import { ChatConversationRow } from "./chat-conversation-row";
import { archiveQuickChatConversation } from "../api/chat-conversation-archive";
import { deleteChatConversation, renameChatConversation } from "../lib/http-api";
import type { ChatConversation } from "../lib/types";
vi.mock("../api/chat-conversation-archive", () => ({ archiveQuickChatConversation: vi.fn() }));
vi.mock("../lib/http-api", () => ({ deleteChatConversation: vi.fn(), renameChatConversation: vi.fn() }));
afterEach(() => { cleanup(); vi.resetAllMocks(); });
const conversation: ChatConversation = { id: "chat-1", workspaceId: "demo", userId: "me", title: "原会话", type: "agent_session", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" };
function Location() { const l = useLocation(); return <output data-testid="location">{l.pathname}{l.search}</output>; }
function setup(active = "chat-1", mode: "agent" | "assistant" = "agent", currentEnvironment?: string, item = conversation, onArchived?: (conv: ChatConversation) => void) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const environmentKey = currentEnvironment ? currentEnvironment : "cloud";
  const key = ["chat-conversations", "demo", environmentKey, mode === "agent" ? "agent_session" : "assistant_chat"];
  client.setQueryData(key, [item]);
  client.setQueryData(["chat-archived-conversations", "demo", environmentKey, "me"], { items: [], total: 0 });
  client.setQueryData(chatQueryKey("demo", "chat-1", environmentKey), { conversation: item, messages: [] });
  const navigated = vi.fn();
  const environmentQuery = currentEnvironment ? `&environment=${encodeURIComponent(currentEnvironment)}` : "";
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/demo/chat?mode=${mode}&conversation=${active}${environmentQuery}`]}><input aria-label="外部输入" /><nav onClick={navigated}><ChatConversationRow conversation={item} en={false} mode={mode} onArchived={onArchived} /></nav><Location /></MemoryRouter></QueryClientProvider>);
  return { client, key, navigated, user: userEvent.setup() };
}
async function open(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(screen.getByRole("button", { name: "更多操作：原会话" }));
  await user.click(screen.getByRole("menuitem", { name }));
  return screen.getByRole("dialog", { name: name + "会话" });
}
describe("会话侧栏管理", () => {
  it("三点菜单支持键盘导航、Escape 回焦与对话框焦点交接，且不触发导航", async () => {
    const { user, navigated } = setup();
    const trigger = screen.getByRole("button", { name: "更多操作：原会话" });
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("menu", { name: "会话操作" })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "重命名" }));
    await user.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "添加定时任务…" }));
    await user.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "归档会话" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    await user.keyboard("{ArrowDown}{Enter}");
    const dialog = screen.getByRole("dialog", { name: "重命名会话" });
    expect(document.activeElement).toBe(within(dialog).getByLabelText("会话名称"));
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    expect(navigated).not.toHaveBeenCalled();
    expect(renameChatConversation).not.toHaveBeenCalled();
    expect(archiveQuickChatConversation).not.toHaveBeenCalled();
    expect(deleteChatConversation).not.toHaveBeenCalled();
  });
  it("重命名校验空白与长度，并同步列表和正文缓存且不触发导航关闭", async () => {
    const { client, key, navigated, user } = setup();
    vi.mocked(renameChatConversation).mockResolvedValue({ ...conversation, title: "新名称" });
    const dialog = await open(user, "重命名");
    const input = within(dialog).getByLabelText("会话名称");
    await user.clear(input); await user.type(input, "   ");
    expect((within(dialog).getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
    await user.clear(input); await user.type(input, "字".repeat(121));
    expect((within(dialog).getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
    await user.clear(input); await user.type(input, "  新名称  {Enter}");
    await waitFor(() => expect(renameChatConversation).toHaveBeenCalledWith("demo", "chat-1", "新名称"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(client.getQueryData<ChatConversation[]>(key)?.[0].title).toBe("新名称");
    expect(client.getQueryData<{ conversation: ChatConversation }>(["chat", "demo", "chat-1"])?.conversation.title).toBe("新名称");
    expect(navigated).not.toHaveBeenCalled();
  });
  it("失败保留草稿与错误，提交时禁止关闭和重复提交", async () => {
    const { user } = setup();
    let reject!: (error: Error) => void;
    vi.mocked(renameChatConversation).mockReturnValue(new Promise((_, rejectFn) => { reject = rejectFn; }));
    const dialog = await open(user, "重命名");
    const input = within(dialog).getByLabelText("会话名称");
    await user.clear(input); await user.type(input, "重试名称");
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    expect((within(dialog).getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toBeTruthy();
    reject(new Error("服务暂不可用"));
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", "请求失败，请稍后重试。");
    expect(input).toHaveProperty("value", "重试名称");
    expect(renameChatConversation).toHaveBeenCalledTimes(1);
  });
  it("Quick Chat 点击归档会话无需确认弹窗，立即归档并跳转新会话", async () => {
    const archivedItem = { ...conversation, archived: true, lastMessagePreview: "最后消息" };
    const onArchived = vi.fn();
    vi.mocked(archiveQuickChatConversation).mockResolvedValue(archivedItem);
    const { user, client, key } = setup("chat-1", "agent", undefined, conversation, onArchived);
    await user.click(screen.getByRole("button", { name: "更多操作：原会话" }));
    expect(screen.queryByRole("menuitem", { name: "删除" })).toBeNull();
    await user.click(screen.getByRole("menuitem", { name: "归档会话" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(archiveQuickChatConversation).toHaveBeenCalledWith({
      workspaceId: "demo",
      conversationId: "chat-1",
      archived: true,
    }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/demo/chat?mode=agent&new=1"));
    expect(client.getQueryData(key)).toEqual([]);
    expect(client.getQueryData<{ items: ChatConversation[]; total: number }>(["chat-archived-conversations", "demo", "cloud", "me"])?.total).toBe(1);
    expect(onArchived).toHaveBeenCalledWith(archivedItem);
    expect(deleteChatConversation).not.toHaveBeenCalled();
  });
  it("归档非当前 Quick Chat 保留当前路由，失败保留会话列表", async () => {
    vi.mocked(archiveQuickChatConversation).mockRejectedValueOnce(new Error("网络异常"));
    const { user, client, key } = setup("chat-2", "agent");
    await user.click(screen.getByRole("button", { name: "更多操作：原会话" }));
    await user.click(screen.getByRole("menuitem", { name: "归档会话" }));
    await waitFor(() => expect(archiveQuickChatConversation).toHaveBeenCalledTimes(1));
    expect(client.getQueryData(key)).toEqual([conversation]);
    expect(screen.getByTestId("location").textContent).toBe("/w/demo/chat?mode=agent&conversation=chat-2");
  });
  it("assistant 会话删除需模态确认，成功清理缓存并保留会话类型", async () => {
    const { user, client, key } = setup("chat-1", "assistant");
    vi.mocked(deleteChatConversation).mockResolvedValue({ deleted: true });
    const dialog = await open(user, "删除");
    expect(deleteChatConversation).not.toHaveBeenCalled();
    expect(dialog.getAttribute("data-slot")).toBe("dialog-content");
    expect(document.querySelector('[data-slot="dialog-overlay"]')).not.toBeNull();
    expect(within(dialog).getByText(/个人云电脑/)).toBeTruthy();
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "取消" }));
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/demo/chat?mode=assistant&new=1"));
    expect(client.getQueryData(key)).toEqual([]);
    expect(client.getQueryData(["chat", "demo", "chat-1"])).toBeUndefined();
  });
  it("assistant 取消与执行中拒绝删除保留会话与路由", async () => {
    const { user, client, key } = setup("chat-2", "assistant");
    vi.mocked(deleteChatConversation).mockRejectedValueOnce(new Error("会话仍在执行，请结束后重试"));
    let dialog = await open(user, "删除");
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(deleteChatConversation).not.toHaveBeenCalled();
    dialog = await open(user, "删除");
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", "请求失败，请稍后重试。");
    expect(client.getQueryData(key)).toEqual([conversation]);
    expect(screen.getByTestId("location").textContent).toBe("/w/demo/chat?mode=assistant&conversation=chat-2");
  });
  it("assistant 删除提交期间禁止关闭和重复提交，失败后可重试", async () => {
    const { user, client, key } = setup("chat-1", "assistant");
    let reject!: (error: Error) => void;
    vi.mocked(deleteChatConversation).mockReturnValueOnce(new Promise((_, rejectFn) => { reject = rejectFn; }));
    vi.mocked(deleteChatConversation).mockResolvedValueOnce({ deleted: true });
    const dialog = await open(user, "删除");
    const cancel = within(dialog).getByRole("button", { name: "取消" });
    const submit = within(dialog).getByRole("button", { name: "删除" });
    await user.click(submit);
    expect((cancel as HTMLButtonElement).disabled).toBe(true);
    expect((submit as HTMLButtonElement).disabled).toBe(true);
    await user.keyboard("{Escape}");
    fireEvent.click(cancel);
    fireEvent.click(submit);
    expect(screen.getByRole("dialog", { name: "删除会话" })).toBe(dialog);
    expect(deleteChatConversation).toHaveBeenCalledTimes(1);
    reject(new Error("服务暂不可用"));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(client.getQueryData(key)).toEqual([conversation]);
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(deleteChatConversation).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/demo/chat?mode=assistant&new=1"));
  });
  it("项目会话删除仍使用模态对话框", async () => {
    const { user } = setup("chat-1", "agent", undefined, { ...conversation, projectId: "project-1" });
    const dialog = await open(user, "删除");
    expect(dialog.getAttribute("data-slot")).toBe("dialog-content");
    expect(document.querySelector('[data-slot="dialog-overlay"]')).not.toBeNull();
    expect(within(dialog).getByText(/个人云电脑/)).toBeTruthy();
  });
  it("历史机器会话以自身绑定跳转，并与当前云端缓存隔离", () => {
    const machineConversation = { ...conversation, machineId: "machine-1" };
    const { client } = setup("chat-2", "agent", undefined, machineConversation);
    const link = screen.getByRole("link", { name: "原会话" });
    expect(link.getAttribute("href")).toContain("environment=machine%3Amachine-1");
    expect(client.getQueryData(["chat-conversations", "demo", "cloud", "agent_session"])).toEqual([machineConversation]);
  });
  it("机器会话删除使用绑定环境并保留云端缓存", async () => {
    const item = { ...conversation, machineId: "machine-1" };
    const { user, client, key } = setup("chat-1", "agent", undefined, item);
    const machineKey = ["chat-conversations", "demo", "machine:machine-1", "agent_session"];
    client.setQueryData(machineKey, [item]);
    vi.mocked(deleteChatConversation).mockResolvedValue({ deleted: true });
    const dialog = await open(user, "删除");
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(deleteChatConversation).toHaveBeenCalledWith("demo", "chat-1", { kind: "machine", machineId: "machine-1" }));
    await waitFor(() => expect(client.getQueryData(machineKey)).toEqual([]));
    expect(client.getQueryData(key)).toEqual([item]);
    expect(screen.getByTestId("location").textContent).toContain("environment=machine%3Amachine-1");
  });
  it("assistant 会话操作固定 cloud，不继承外层机器 URL", async () => {
    const { user } = setup("chat-1", "assistant", "machine:machine-a");
    vi.mocked(renameChatConversation).mockResolvedValue({ ...conversation, type: "assistant_chat", title: "平台助手" });
    const dialog = await open(user, "重命名");
    await user.clear(within(dialog).getByLabelText("会话名称"));
    await user.type(within(dialog).getByLabelText("会话名称"), "平台助手");
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(renameChatConversation).toHaveBeenCalledWith("demo", "chat-1", "平台助手", { kind: "cloud" }));
  });

  it("侧栏模式展示对齐 Thread 的状态图标、右侧标签与相对时间，并保持链接与菜单可访问", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const rows: ChatConversation[] = [
      { ...conversation, id: "q-queued", title: "排队会话", executionState: "queued", runningTurnCount: 1, updatedAt: new Date(Date.now() - 120_000).toISOString() },
      { ...conversation, id: "q-running", title: "运行会话", executionState: "running", runningTurnCount: 1, updatedAt: new Date(Date.now() - 30_000).toISOString() },
      { ...conversation, id: "q-wait", title: "待答会话", executionState: "waiting_input" },
      { ...conversation, id: "q-approval", title: "审批会话", executionState: "awaiting_approval" },
      { ...conversation, id: "q-failed", title: "失败会话", lastTurnStatus: "failed" },
      { ...conversation, id: "q-stopped", title: "已停会话", lastTurnStatus: "canceled", updatedAt: new Date(Date.now() - 3_600_000).toISOString() },
      { ...conversation, id: "q-idle", title: "空闲会话", updatedAt: new Date(Date.now() - 7_200_000).toISOString() },
    ];
    const user = userEvent.setup();
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/demo/chat?mode=agent&conversation=q-idle"]}>
          <nav>
            {rows.map((item) => (
              <ChatConversationRow key={item.id} conversation={item} en={false} mode="agent" presentation="sidebar" />
            ))}
          </nav>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const rowFor = (title: string) => screen.getByRole("link", { name: title }).closest('[data-slot="chat-conversation-row"]') as HTMLElement;
    expect(within(rowFor("排队会话")).getByRole("img", { name: "排队中" })).toBeTruthy();
    expect(within(rowFor("排队会话")).getByText("2m")).toBeTruthy();

    expect(within(rowFor("运行会话")).getByRole("img", { name: "运行中" }).getAttribute("class")).toContain("animate-spin");
    expect(within(rowFor("运行会话")).getByText("刚刚")).toBeTruthy();

    expect(within(rowFor("待答会话")).getByRole("img", { name: "等待你输入" })).toBeTruthy();
    expect(within(rowFor("待答会话")).getByText("待答")).toBeTruthy();

    expect(within(rowFor("审批会话")).getByRole("img", { name: "待批准" })).toBeTruthy();
    expect(within(rowFor("审批会话")).getByText("审批")).toBeTruthy();

    expect(within(rowFor("失败会话")).getByRole("img", { name: "执行失败" })).toBeTruthy();
    expect(within(rowFor("失败会话")).getByText("失败")).toBeTruthy();

    expect(within(rowFor("已停会话")).getByRole("img", { name: "已停止" })).toBeTruthy();
    expect(within(rowFor("已停会话")).getByText("1h")).toBeTruthy();

    expect(within(rowFor("空闲会话")).queryByRole("img")).toBeNull();
    expect(within(rowFor("空闲会话")).getByText("2h")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "更多操作：运行会话" }));
    expect(screen.getByRole("menuitem", { name: "归档会话" })).toBeTruthy();
  });
});
