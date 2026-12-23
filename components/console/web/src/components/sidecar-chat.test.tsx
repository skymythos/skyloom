import { HTTPClientError } from "../lib/http-error";
// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { generativePartLoader } from "./assistant-ui/generative-ui/part-loader";
import { generativeRendererLoader } from "./assistant-ui/generative-ui/renderer-loader";
import { promptWithReferences } from "./session-editor-state";
import { SidecarChat, type SidecarChatSource } from "./sidecar-chat";
import { listChatModels, readNativeConfiguration, sendSidecarChat } from "../lib/http-api";

vi.mock("../lib/http-api", () => ({ listChatModels: vi.fn(), readNativeConfiguration: vi.fn(), sendSidecarChat: vi.fn() }));
vi.mock("./result-markdown", () => ({ ResultMarkdown: ({ content }: { content: string }) => <p>{content}</p> }));
const availableModels = { models: [{ modelRef: { gatewayId: "g", model: "a" }, displayName: "模型 A" }], defaultModelRef: { gatewayId: "g", model: "a" } };
const modelConfiguration = { availableModels, runtimes: [], runtimeConfigurations: [{ runtimeId: "codex", availableModels, configurations: [{ modelRef: availableModels.defaultModelRef, configuration: { workModes: [], currentWorkMode: "default" } }] }] };
const source: SidecarChatSource = { workspaceId: "w", conversationId: "main", messageId: "m", text: "被引用的主会话消息", conversationType: "agent_session", runtimeId: "codex", nonce: "one" };
beforeAll(async () => { await Promise.all([generativePartLoader.load(), generativeRendererLoader.load()]); });
beforeEach(() => {
  vi.mocked(listChatModels).mockResolvedValue(availableModels);
  vi.mocked(readNativeConfiguration).mockResolvedValue(modelConfiguration);
  vi.mocked(sendSidecarChat).mockResolvedValue({ text: "临时回答" });
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });
function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const onClose = vi.fn();
  const view = render(<QueryClientProvider client={client}><SidecarChat source={source} onClose={onClose} /></QueryClientProvider>);
  return { ...view, client, onClose };
}
function setupAutoSend(cached = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  if (cached) client.setQueryData(["chat-configuration", "w", "standalone", { kind: "cloud" }, "snapshot"], modelConfiguration);
  const view = render(<StrictMode><QueryClientProvider client={client}><SidecarChat source={{ ...source, initialText: "分析 pole-sidecar", autoSend: true }} onClose={() => {}} /></QueryClientProvider></StrictMode>);
  return { ...view, client };
}
async function submit(text: string) {
  const user = userEvent.setup();
  await user.type(screen.getByRole("textbox", { name: "侧聊输入" }), text);
  await waitFor(() => expect((screen.getByRole("button", { name: "发送侧聊" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "发送侧聊" }));
}

it("临时历史仅保留在当前挂载中，后续请求携带历史，Query 不缓存聊天内容", async () => {
  const view = setup();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("tab", { name: "侧栏聊天" })).toBeTruthy();
  expect(view.container.querySelector('[data-slot="sidecar-empty"]')).toBeTruthy();
  expect(screen.getByText("不参与经验沉淀")).toBeTruthy();
  await submit("第一问");
  expect(await screen.findByText("临时回答")).toBeTruthy();
  expect(view.container.querySelector('[data-slot="sidecar-empty"]')).toBeNull();
  await submit("第二问");
  expect(vi.mocked(sendSidecarChat).mock.calls[1][0]).toMatchObject({ parentConversationId: "main", parentMessageId: "m", text: "第二问", messages: [{ role: "user", text: "第一问" }, { role: "assistant", text: "临时回答" }] });
  expect(view.client.getQueryCache().getAll().every((query) => query.queryKey[0] === "chat-models" || query.queryKey[0] === "chat-configuration")).toBe(true);
  view.unmount();
  setup();
  expect(screen.queryByText("第一问")).toBeNull();
  expect(screen.queryByText("临时回答")).toBeNull();
  expect((screen.getByRole("textbox", { name: "侧聊输入" }) as HTMLTextAreaElement).value).toBe("");
});

it("发送失败保留草稿，重试不把失败请求加入历史", async () => {
  vi.mocked(sendSidecarChat).mockRejectedValueOnce(Object.assign(new Error("unsupported"), { code: "chat.sidecar_read_only_unsupported" }));
  setup();
  await submit("保留草稿");
  expect((await screen.findByRole("alert")).textContent).toContain("不支持临时只读侧聊");
  expect((screen.getByRole("textbox", { name: "侧聊输入" }) as HTMLTextAreaElement).value).toBe("保留草稿");
  await userEvent.click(screen.getByRole("button", { name: "发送侧聊" }));
  expect(await screen.findByText("临时回答")).toBeTruthy();
  expect(vi.mocked(sendSidecarChat).mock.calls[1][0].messages).toEqual([]);
});

it("侧聊等待和失败保留用户消息与助手状态语义", async () => {
  let reject!: (error: Error) => void;
  vi.mocked(sendSidecarChat).mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail; }));
  const view = setup();
  await submit("等待请求");
  expect(screen.getByText("等待请求", { selector: "p" }).closest("article")?.querySelector('[class*="bg-info"]')).toBeTruthy();
  expect(screen.getByRole("status").closest("article")?.getAttribute("data-chat-layout")).toBe("slack");
  await act(async () => reject(new Error("offline")));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect((screen.getByRole("textbox", { name: "侧聊输入" }) as HTMLTextAreaElement).value).toBe("等待请求");
  expect(view.container.querySelector('[data-chat-layout="slack"] time')).toBeNull();
});

it("关闭会取消正在执行的请求并忽略迟到结果", async () => {
  let resolve!: (value: { text: string }) => void;
  vi.mocked(sendSidecarChat).mockImplementationOnce(() => new Promise((done) => { resolve = done; }));
  const view = setup();
  await submit("等待请求");
  const signal = vi.mocked(sendSidecarChat).mock.calls[0][1];
  await userEvent.click(screen.getByRole("button", { name: "关闭侧聊" }));
  expect(signal.aborted).toBe(true);
  expect(view.onClose).toHaveBeenCalledOnce();
  await act(async () => resolve({ text: "迟到回答" }));
  expect(screen.queryByText("迟到回答")).toBeNull();
});

it("内嵌侧聊不创建遮挡文件区的 Drawer，卸载会取消请求", async () => {
  vi.mocked(sendSidecarChat).mockImplementationOnce(() => new Promise(() => {}));
  const view = setup();
  expect(screen.queryByRole("dialog")).toBeNull();
  await submit("等待请求");
  view.unmount();
  expect(vi.mocked(sendSidecarChat).mock.calls[0][1].aborted).toBe(true);
});

it("引用文件以摘要显示，不直接暴露序列化上下文", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const text = promptWithReferences("解释这段代码", [{ workspaceId: "w", conversationId: "main", scope: "repositories", path: "main.ts", startLine: 2, endLine: 4, content: "selected source", unsaved: true }]);
  render(<QueryClientProvider client={client}><SidecarChat source={{ ...source, text }} onClose={() => {}} /></QueryClientProvider>);
  expect(screen.getByRole("button", { name: "查看 1 项引用" })).toBeTruthy();
  expect(screen.queryByText("解释这段代码")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "查看 1 项引用" }));
  expect(screen.getByText("解释这段代码")).toBeTruthy();
  expect(screen.getByText("main.ts:2–4 · 未保存快照")).toBeTruthy();
  expect(screen.queryByText(/JSON 数据/)).toBeNull();
  await submit("继续说明");
  expect(vi.mocked(sendSidecarChat).mock.calls[0][0]).toMatchObject({ parentMessageId: "m", text: "继续说明" });
});

it.each([false, true])("自动提问在 StrictMode 及模型缓存变化后只发送一次（已有缓存=%s）", async (cached) => {
  let resolve!: (value: { text: string }) => void;
  vi.mocked(sendSidecarChat).mockImplementationOnce(() => new Promise((done) => { resolve = done; }));
  const view = setupAutoSend(cached);
  await waitFor(() => expect(sendSidecarChat).toHaveBeenCalledTimes(1));
  expect(screen.getByRole("status").textContent).toBe("正在思考…");
  expect(screen.getByLabelText("侧聊消息").textContent).toContain("分析 pole-sidecar");
  expect(vi.mocked(sendSidecarChat).mock.calls[0][1].aborted).toBe(false);
  await act(async () => resolve({ text: "自动侧聊回答" }));
  expect(await screen.findByText("自动侧聊回答")).toBeTruthy();
  await act(async () => { await view.client.invalidateQueries({ queryKey: ["chat-configuration"] }); });
  expect(sendSidecarChat).toHaveBeenCalledTimes(1);
  expect(screen.getByRole("textbox", { name: "侧聊输入" })).toHaveProperty("value", "");
});

it("自动提问失败保留原文，重绘不重试，手动重试成功", async () => {
  vi.mocked(sendSidecarChat).mockRejectedValueOnce(new Error("network"));
  const view = setupAutoSend();
  expect((await screen.findByRole("alert")).textContent).toContain("草稿已保留");
  expect(screen.getByRole("textbox", { name: "侧聊输入" })).toHaveProperty("value", "分析 pole-sidecar");
  await act(async () => { await view.client.invalidateQueries({ queryKey: ["chat-configuration"] }); });
  expect(sendSidecarChat).toHaveBeenCalledTimes(1);
  await userEvent.click(screen.getByRole("button", { name: "发送侧聊" }));
  expect(await screen.findByText("临时回答")).toBeTruthy();
  expect(sendSidecarChat).toHaveBeenCalledTimes(2);
  expect(vi.mocked(sendSidecarChat).mock.calls[1][0]).toMatchObject({ text: "分析 pole-sidecar", messages: [] });
});

it.each(["wait", "edit", "unmount"])("模型加载期间保留问题；就绪时遵循用户后续操作 %s", async (action) => {
  let resolve!: (value: Awaited<ReturnType<typeof readNativeConfiguration>>) => void;
  vi.mocked(readNativeConfiguration).mockImplementationOnce(() => new Promise((done) => { resolve = done; }));
  const view = setupAutoSend();
  expect(screen.getByRole("textbox", { name: "侧聊输入" })).toHaveProperty("value", "分析 pole-sidecar");
  expect(sendSidecarChat).not.toHaveBeenCalled();
  if (action === "edit") await userEvent.type(screen.getByRole("textbox", { name: "侧聊输入" }), "，先别发送");
  if (action === "unmount") view.unmount();
  await act(async () => resolve(modelConfiguration));
  if (action === "wait") await waitFor(() => expect(sendSidecarChat).toHaveBeenCalledTimes(1));
  else {
    await act(async () => { await view.client.invalidateQueries({ queryKey: ["chat-configuration"] }); });
    expect(sendSidecarChat).not.toHaveBeenCalled();
  }
});


it("环境阻塞时不自动发送，恢复后只发送一次并保留手动草稿", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const auto = { ...source, initialText: "待确认旁支问题", autoSend: true };
  const content = (disabled: boolean) => <QueryClientProvider client={client}><SidecarChat source={auto} disabled={disabled} onClose={() => {}} /></QueryClientProvider>;
  const view = render(content(true));
  await waitFor(() => expect(readNativeConfiguration).toHaveBeenCalled());
  expect(sendSidecarChat).not.toHaveBeenCalled();
  view.rerender(content(false));
  await screen.findByText("临时回答");
  expect(sendSidecarChat).toHaveBeenCalledOnce();
  await userEvent.type(screen.getByRole("textbox", { name: "侧聊输入" }), "未发送补充");
  view.rerender(content(true));
  view.rerender(content(false));
  expect((screen.getByRole("textbox", { name: "侧聊输入" }) as HTMLTextAreaElement).value).toBe("未发送补充");
  expect(sendSidecarChat).toHaveBeenCalledOnce();
});

const sidecarContent = (text: string, card: string) => [{ type: "text" as const, text }, { type: "ui" as const, id: "presentation", format: "fusion.ui/1", candidate: { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "s", props: { title: "结果", text: card } }] } } }];

it("侧聊真实响应的正式内容绑定临时消息并回放", async () => {
  vi.mocked(sendSidecarChat).mockResolvedValueOnce({ content: sidecarContent("完成", "侧聊完整卡") });
  setup();
  await submit("展示结果");
  expect(await screen.findByText("侧聊完整卡")).toBeTruthy();
  expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
  expect(screen.getByText("侧聊完整卡").closest('[data-slot="chat-reply-content"]')).toBeTruthy();
});

it.each([401, 403, 404])("访问失效 %i 清除旧卡并保留草稿，恢复后显示新卡", async status => {
  vi.mocked(sendSidecarChat).mockResolvedValueOnce({ content: sidecarContent("第一回答", "旧卡内容") })
    .mockRejectedValueOnce(new HTTPClientError(status, `http.${status}`, "denied"))
    .mockResolvedValueOnce({ content: sidecarContent("恢复回答", "新卡内容") });
  setup();
  await submit("第一问");
  expect(await screen.findByText("旧卡内容")).toBeTruthy();
  await submit("第二问");
  expect((await screen.findByRole("alert")).textContent).toContain("可重试");
  expect(screen.queryByText("旧卡内容")).toBeNull();
  expect(screen.getByText("第一回答")).toBeTruthy();
  expect(screen.getByRole("textbox", { name: "侧聊输入" })).toHaveProperty("value", "第二问");
  await userEvent.click(screen.getByRole("button", { name: "发送侧聊" }));
  expect(await screen.findByText("新卡内容")).toBeTruthy();
  expect(screen.queryByText("旧卡内容")).toBeNull();
});

it("网络错误保留已显示的卡", async () => {
  vi.mocked(sendSidecarChat).mockResolvedValueOnce({ content: sidecarContent("回答", "网络错误前的卡") }).mockRejectedValueOnce(new Error("offline"));
  setup(); await submit("第一问"); await screen.findByText("网络错误前的卡"); await submit("第二问");
  await screen.findByRole("alert"); expect(screen.getByText("网络错误前的卡")).toBeTruthy();
});

it("切换侧聊来源会清除旧范围的卡", async () => {
  vi.mocked(sendSidecarChat).mockResolvedValueOnce({ content: sidecarContent("回答", "旧范围卡") });
  const view = setup(); await submit("第一问"); await screen.findByText("旧范围卡");
  view.rerender(<QueryClientProvider client={view.client}><SidecarChat source={{ ...source, nonce: "two" }} onClose={view.onClose} /></QueryClientProvider>);
  expect(screen.queryByText("旧范围卡")).toBeNull();
  expect(screen.queryByText("回答")).toBeNull();
});

it("agent_session 侧聊显示 SkyBot，assistant_chat 侧聊显示助手", async () => {
  const view = setup();
  await submit("Agent 侧聊问题");
  const agentReply = (await screen.findByText("临时回答")).closest("article");
  expect(agentReply?.textContent).toContain("SkyBot");
  view.unmount();

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><SidecarChat source={{ ...source, conversationType: "assistant_chat", nonce: "assistant" }} onClose={() => {}} /></QueryClientProvider>);
  await submit("助手侧聊问题");
  const assistantReply = (await screen.findByText("临时回答")).closest("article");
  expect(assistantReply?.textContent).toContain("助手");
  expect(assistantReply?.textContent).not.toContain("SkyBot");
});
