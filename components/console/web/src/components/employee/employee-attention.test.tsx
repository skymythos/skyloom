// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { EmployeeWorkOverview } from "../../pages/my-ai/employee-overview";
import { getChatConversation, listChatConversations, listChatQuestions } from "../../lib/http-api";
import type { ChatConversation, ChatConversationDetail } from "../../lib/types";
import type { ColleagueApi, Employee } from "../../store/colleague-store";

vi.mock("../../lib/http-api", () => ({ getChatConversation: vi.fn(), listChatConversations: vi.fn(), listChatQuestions: vi.fn() }));
afterEach(cleanup);
const conversation: ChatConversation = { id: "chat-1", workspaceId: "ws", userId: "alice", type: "agent_session", title: "发布评审", createdAt: "2026-10-23T01:00:00Z", updatedAt: "2026-10-23T02:00:00Z", originChannel: "im" };
const detail: ChatConversationDetail = { conversation, messages: [], proposals: [{ id: "proposal", workspaceId: "ws", conversationId: "chat-1", userId: "alice", turnId: "turn-1", kind: "task.create", summary: "请确认创建发布任务", payload: {}, status: "pending", revision: 1, createdAt: "", updatedAt: "" }] };
const root: Employee = { id: "root", name: "SkyBot", kind: "root", responsibility: "协调", revision: 1, lifecycle: "active", status: "ready", reasons: [] };
beforeEach(() => { vi.clearAllMocks(); vi.mocked(listChatConversations).mockResolvedValue([conversation]); vi.mocked(getChatConversation).mockResolvedValue(detail); vi.mocked(listChatQuestions).mockResolvedValue([]); });
function setup() {
  const api = { records: vi.fn().mockResolvedValue({ items: [], total: 0 }), experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }) } as unknown as ColleagueApi;
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter><EmployeeWorkOverview employee={root} scope={{ ownerId: "alice", workspaceId: "ws" }} api={api} /></MemoryRouter></QueryClientProvider>);
}
it("真实SkyBot概览聚合pending提案并回原轮次，不在概览确认", async () => {
  vi.mocked(getChatConversation).mockResolvedValue({ ...detail, proposals: [...detail.proposals!, { ...detail.proposals![0], id: "approved", summary: "已确认的任务", status: "approved" }] });
  setup();
  expect(await screen.findByText("请确认创建发布任务")).toBeTruthy();
  expect(screen.getByText("发布评审 · 来自企业 IM · 发起用户 alice")).toBeTruthy();
  expect(screen.getByRole("link", { name: "回到来源消息" }).getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=chat-1&turn=turn-1");
  expect(screen.queryByRole("button", { name: /确认创建/ })).toBeNull();
  expect(screen.queryByText("已确认的任务")).toBeNull();
  expect(listChatConversations).toHaveBeenCalledWith("ws", "agent_session");
});
it("仅聚合pending且waiting问题，未保存轮次只回会话", async () => {
  vi.mocked(getChatConversation).mockResolvedValue({ ...detail, proposals: [] });
  const question = { id: "question", workspaceId: "ws", conversationId: "chat-1", userId: "alice", turnId: "", message: "请选择发布窗口", schema: {}, state: "pending", waitState: "waiting", deliveryState: "pending", revision: 1, createdAt: "", expiresAt: "" } as Awaited<ReturnType<typeof listChatQuestions>>[number];
  vi.mocked(listChatQuestions).mockResolvedValue([question, { ...question, id: "answered", state: "answered", message: "已答复" }, { ...question, id: "returned", waitState: "returned", message: "已返回" }]);
  setup();
  await screen.findByText("请选择发布窗口");
  expect(screen.queryByText("已答复")).toBeNull(); expect(screen.queryByText("已返回")).toBeNull();
  expect(screen.getByRole("link", { name: "来源会话" }).getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=chat-1");
});
it("来源读取部分失败显示不完整，不能显示空成功", async () => {
  vi.mocked(getChatConversation).mockRejectedValue(new Error("unavailable"));
  setup();
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", "1 项来源读取失败，当前结果不完整，请刷新重试。");
  expect(screen.queryByText("已检查的会话中暂无待确认或待答复事项。")).toBeNull();
});
it("列表加载与失败都不伪装成空数据", async () => {
  let reject!: (error: Error) => void;
  vi.mocked(listChatConversations).mockImplementation(() => new Promise((_resolve, fail) => { reject = fail; }));
  setup();
  expect(screen.getByText("正在检查来源会话…")).toBeTruthy();
  expect(screen.queryByText("已检查的会话中暂无待确认或待答复事项。")).toBeNull();
  reject(new Error("offline"));
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", "无法读取来源会话，待处理事项尚未确认，请重试。");
});
it("只读取最近更新20个会话，并明确覆盖范围", async () => {
  vi.mocked(listChatConversations).mockResolvedValue(Array.from({ length: 21 }, (_, index) => ({ ...conversation, id: `chat-${index}`, updatedAt: new Date(Date.UTC(2026, 9, 23, index)).toISOString() })));
  vi.mocked(getChatConversation).mockImplementation(async (_workspace, id) => ({ conversation: { ...conversation, id }, messages: [], proposals: [] }));
  setup();
  await screen.findByText("已检查最近 20 / 21 个可读会话");
  expect(getChatConversation).toHaveBeenCalledTimes(20);
  expect(getChatConversation).not.toHaveBeenCalledWith("ws", "chat-0");
  expect(screen.getByText("已检查的会话中暂无待确认或待答复事项。")).toBeTruthy();
});

it("空态刷新后发现新待处理事项", async () => {
  vi.mocked(getChatConversation).mockResolvedValueOnce({ ...detail, proposals: [] }).mockResolvedValue(detail);
  setup();
  expect(await screen.findByText("已检查的会话中暂无待确认或待答复事项。")).toBeTruthy();
  await userEvent.setup().click(screen.getByRole("button", { name: "刷新待处理" }));
  expect(await screen.findByText("请确认创建发布任务")).toBeTruthy();
  expect(screen.queryByText("已检查的会话中暂无待确认或待答复事项。")).toBeNull();
});
it("提案读取失败时仍保留可读取的待答复问题", async () => {
  vi.mocked(getChatConversation).mockRejectedValue(new Error("unavailable"));
  vi.mocked(listChatQuestions).mockResolvedValue([{ id: "question", workspaceId: "ws", conversationId: "chat-1", userId: "alice", turnId: "turn-2", message: "请选择发布窗口", schema: {}, state: "pending", waitState: "waiting", deliveryState: "pending", revision: 1, createdAt: "", expiresAt: "" } as Awaited<ReturnType<typeof listChatQuestions>>[number]]);
  setup();
  expect(await screen.findByText("请选择发布窗口")).toBeTruthy();
  expect(screen.getByRole("alert").textContent).toContain("当前结果不完整");
  expect(screen.getByRole("link", { name: "回到来源消息" }).getAttribute("href")).toContain("turn=turn-2");
  expect(screen.queryByText("已检查的会话中暂无待确认或待答复事项。")).toBeNull();
});
it("个人 Sandbox 离线错误不渲染红色 alert，而是收敛为温和状态提示", async () => {
  vi.mocked(listChatConversations).mockRejectedValue({ status: 503, code: "chat.agent_server_unavailable" });
  setup();
  expect(await screen.findByRole("status")).toHaveProperty("textContent", "Agent 会话保存在你的云电脑中。请启动或恢复云电脑连接后重试。");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByText("无法读取来源会话，待处理事项尚未确认，请重试。")).toBeNull();
});
