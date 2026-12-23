// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { generativePartLoader } from "./assistant-ui/generative-ui/part-loader";
import { generativeRendererLoader } from "./assistant-ui/generative-ui/renderer-loader";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import { TaskArchiveDetails, TaskArchiveFooter, useTaskConversationArchive } from "./task-conversation-archive";
import { downloadTaskConversationArchive, getTaskConversationArchive, type ArchivedConversation } from "../lib/task-conversation-archive";

vi.mock("../lib/task-conversation-archive", () => ({ getTaskConversationArchive: vi.fn(), downloadTaskConversationArchive: vi.fn() }));
let changeLanguage = () => {};
function Archive() {
  const { setLanguage } = useConsolePreferences();
  changeLanguage = () => setLanguage("en");
  const archive = useTaskConversationArchive("ws", "task", 12000, true, false);
  return <><TaskArchiveFooter archive={archive} onOpen={vi.fn()} /><TaskArchiveDetails archive={archive} workspaceId="ws" taskId="task" executionGeneration={12000} onBack={vi.fn()} /></>;
}
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><Archive /></QueryClientProvider></ConsolePreferencesProvider>);
  return client;
}
const document: ArchivedConversation = { version: 1, taskId: "task", workspaceId: "ws", executionGeneration: 12000, throughSequence: 13000, complete: true, exportedAt: "2026-10-08T00:00:00Z", messages: [{ id: "m1", sequence: 13000, role: "user", executionGeneration: 12000, text: "用户原文 raw payload", at: "2026-10-08T00:00:00Z" }] };
beforeAll(async () => { await Promise.all([generativePartLoader.load(), generativeRendererLoader.load()]); });
beforeEach(() => localStorage.removeItem("fusion-language"));
afterEach(() => { cleanup(); vi.clearAllMocks(); localStorage.removeItem("fusion-language"); });

describe("Task 会话归档的状态与恢复", () => {
  it("以只读消息保留角色、节点、时间与原文", async () => {
    vi.mocked(getTaskConversationArchive).mockResolvedValue({ status: "ready", document: { ...document, messages: [...document.messages, { id: "m2", sequence: 13001, role: "assistant", workNodeId: "node-1", executionGeneration: 12000, text: "助手原文", at: "2026-10-08T00:01:00Z" }, { id: "m3", sequence: 13002, role: "system", executionGeneration: 12000, text: "系统原文", at: "2026-10-08T00:02:00Z" }] } });
    mount();
    const user = (await screen.findByText("用户原文 raw payload")).closest("article")!;
    const assistant = screen.getByText("助手原文").closest("article")!;
    const system = screen.getByText("系统原文").closest("article")!;
    expect(user.classList.contains("justify-end")).toBe(true);
    expect(assistant.getAttribute("data-chat-layout")).toBe("slack");
    expect(assistant.textContent).toContain("node-1");
    expect(system.textContent).toContain("系统");
    for (const article of [user, assistant, system]) expect(article.querySelector("time")?.textContent).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(downloadTaskConversationArchive).not.toHaveBeenCalled();
  });
  it("归档中的正式 UI 只在所属消息正文展示", async () => {
    const candidate = { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "s", props: { title: "结果", text: "归档卡片" } }] } };
    vi.mocked(getTaskConversationArchive).mockResolvedValue({ status: "ready", document: { ...document, messages: [{ id: "m2", sequence: 13001, role: "assistant", workNodeId: "node-1", executionGeneration: 12000, contentRevision: 1, content: [{ type: "text", text: "归档正文" }, { type: "ui", id: "ui", format: "fusion.ui/1", candidate }], at: "2026-10-08T00:01:00Z" }] } });
    mount();
    const card = await screen.findByText("归档卡片");
    expect(card.closest('[data-slot="chat-reply-content"]')).toBeTruthy();
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
    expect(screen.queryByRole("textbox")).toBeNull();
  });
  it("不展示或下载其他工作区的归档", async () => {
    vi.mocked(getTaskConversationArchive).mockResolvedValue({ status: "ready", document: { ...document, workspaceId: "other" } });
    mount();
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("用户原文 raw payload")).toBeNull();
    expect(screen.queryByRole("button", { name: "下载 JSON" })).toBeNull();
  });
  it("访问失效后不再展示已缓存的归档内容", async () => {
    vi.mocked(getTaskConversationArchive).mockResolvedValueOnce({ status: "ready", document }).mockRejectedValueOnce(Object.assign(new Error("forbidden"), { status: 403 }));
    const client = mount();
    await screen.findByText("用户原文 raw payload");
    await act(async () => { await client.refetchQueries({ queryKey: ["task-conversation-archive", "ws", "task", 12000, "document"] }); });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByText("用户原文 raw payload")).toBeNull();
    expect(screen.queryByRole("button", { name: "下载 JSON" })).toBeNull();
  });
  it.each([[11999, 12000], [12000, 11999]])("归档代 %i、消息代 %i 与当前任务隔离", async (archiveGeneration, messageGeneration) => {
    const candidate = (text: string) => ({ schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "s", props: { title: "结果", text } }] } });
    const reply = { id: "same-message", sequence: 13001, role: "assistant", workNodeId: "node", executionGeneration: 12000, contentRevision: 2, content: [{ type: "ui" as const, id: "same-card", format: "fusion.ui/1", candidate: candidate("当前代卡片") }], at: "2026-10-08T00:01:00Z" };
    vi.mocked(getTaskConversationArchive).mockResolvedValue({ status: "ready", snapshotId: "same-snapshot", document: { ...document, messages: [reply] } });
    const client = mount();
    await screen.findByText("当前代卡片");
    const historical = { ...document, executionGeneration: archiveGeneration, messages: [{ ...reply, executionGeneration: messageGeneration, contentRevision: 1, content: [{ ...reply.content[0], candidate: candidate("历史代卡片") }] }] };
    act(() => client.setQueryData(["task-conversation-archive", "ws", "task", 12000, "document"], { status: "ready", snapshotId: "same-snapshot", document: historical }));
    expect(await screen.findByText("历史代卡片")).toBeTruthy();
    expect(screen.queryByText("当前代卡片")).toBeNull();
  });
  it("读取失败反馈换语，重试恢复后下载完整原文，不因换语重复查询", async () => {
    vi.mocked(getTaskConversationArchive).mockRejectedValueOnce(Object.assign(new Error("raw server diagnostic"), { code: "unavailable", status: 503 })).mockResolvedValue({ status: "ready", snapshotId: "snapshot-1", document });
    mount();
    const error = await screen.findByRole("alert");
    expect(error.textContent).toContain("服务暂不可用");
    act(changeLanguage);
    expect(screen.getByRole("alert").textContent).toContain("The service is unavailable");
    expect(screen.queryByText("raw server diagnostic")).toBeNull();
    expect(getTaskConversationArchive).toHaveBeenCalledTimes(1);
    await userEvent.click(screen.getByRole("button", { name: "Reload" }));
    expect(await screen.findByText("用户原文 raw payload")).toBeTruthy();
    expect(screen.getByText("1 conversation message")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(getTaskConversationArchive).toHaveBeenCalledTimes(2);
    expect(getTaskConversationArchive).toHaveBeenLastCalledWith("ws", "task", false);
    await userEvent.click(screen.getByRole("button", { name: "Download JSON" }));
    expect(downloadTaskConversationArchive).toHaveBeenCalledWith(document);
  });

  it.each([
    ["not_started", "任务尚未生成对话归档。", "This task has no conversation archive yet."],
    ["pending", "对话正在归档，完成后可查看和下载。", "The conversation is being archived."],
    ["failed", "对话归档失败，请稍后重新读取状态。", "Conversation archiving failed."],
    ["unavailable", "当前任务环境不支持对话归档。", "This task's environment does not support conversation archiving."],
    ["ready", "归档已就绪，但记录内容不可用。", "The archive is ready, but its content is unavailable."],
  ] as const)("%s 状态不会展示虚假的下载入口，状态反馈随语言更新", async (status, chinese, english) => {
    vi.mocked(getTaskConversationArchive).mockResolvedValue({ status });
    mount();
    expect(await screen.findByText(chinese)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "下载 JSON" })).toBeNull();
    act(changeLanguage);
    await waitFor(() => expect(screen.getByText(new RegExp(english.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")))).toBeTruthy());
    expect(screen.queryByRole("button", { name: "Download JSON" })).toBeNull();
    expect(getTaskConversationArchive).toHaveBeenCalledTimes(1);
  });
});
