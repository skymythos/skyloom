// @vitest-environment jsdom

import { useState } from "react";
import { AssistantAuthoringProvider } from "./assistant-authoring-context";
import { AssistantTextarea } from "./assistant-textarea";
import { Dialog } from "./ui/dialog";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useNavigate } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { GlobalAssistant, preloadGlobalAssistantPanel } from "./global-assistant";
import { TaskCreationProvider, useRegisterTaskCreationBinding } from "./task-creation-context";
import type { EmbeddedAssistant } from "../pages/workspace-chat-page";

vi.mock("../lib/http-api", () => ({ listChatConversations: vi.fn(), getChatConversation: vi.fn() }));
vi.mock("../pages/workspace-chat-page", () => ({
  WorkspaceChatPage: ({ assistant }: { assistant?: EmbeddedAssistant }) => (
    <><output data-testid="embedded-assistant-chat">{assistant?.context?.title}:{assistant?.params.get("conversation") ?? "new"}</output>
      <output data-testid="embedded-assistant-context">{JSON.stringify({ workspaceId: assistant?.workspaceId, context: assistant?.context })}</output>
      {assistant?.pageGuide}
      {assistant?.context && <button onClick={assistant.onDetachContext}>取消关联</button>}</>
  ),
}));

const rpc = await import("../lib/http-api");

beforeAll(async () => {
  await preloadGlobalAssistantPanel();
});

beforeEach(() => {
  window.localStorage.clear();
  window.sessionStorage.clear();
  vi.mocked(rpc.listChatConversations).mockResolvedValue([]);
});
async function drainAssistantUi() {
  await act(async () => {
    for (const button of screen.queryAllByRole("button", { name: "关闭助手" })) {
      fireEvent.click(button);
    }
    await new Promise<void>((resolve) => {
      requestAnimationFrame(() => {
        requestAnimationFrame(() => resolve());
      });
    });
  });
}

afterEach(async () => {
  await drainAssistantUi();
  cleanup();
  vi.clearAllMocks();
});

function renderAssistant(workspaceId = "workspace-a", entry = "/w/workspace-a/tasks") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[entry]}><GlobalAssistant workspaceId={workspaceId} onPinnedChange={() => undefined} /></MemoryRouter></QueryClientProvider>);
}

function AutomationCreationSession() {
  const [source, setSource] = useState("initial");
  useRegisterTaskCreationBinding({ id: "automation-draft-a", kind: "automation", workspaceId: "workspace-a", read: () => ({ source, revision: 0, scope: "workspace_private", status: "editing", inventory: { status: "ready", publishedAgents: [] }, receipts: [] }), receive: () => undefined, consume: () => undefined, conversation: () => undefined, finish: () => undefined });
  return <button onClick={() => setSource("manual edit")}>编辑自动化草稿</button>;
}

it("Automation创建默认打开独立助手，关闭后手工修改不强行重开", async () => {
  const user = userEvent.setup();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/agents/flows/new-flow?create=1"]}><TaskCreationProvider>
    <AutomationCreationSession /><GlobalAssistant workspaceId="workspace-a" onPinnedChange={() => undefined} />
  </TaskCreationProvider></MemoryRouter></QueryClientProvider>);
  await screen.findByRole("dialog", { name: "助手" });
  const context = JSON.parse((await screen.findByTestId("embedded-assistant-context")).textContent!).context;
  expect(context.title).toBe("创建 Automation");
  expect(context.page.view).toMatchObject({ type: "automation", operation: "create", creationDraftId: "automation-draft-a" });
  expect(context.authoring.instruction).toContain("configurationInventory.publishedAgents");
  expect(context.authoring.instruction).toContain("managedAgentRef");
  expect(context.authoring.instruction).toContain("authoringVersion:2");
  expect(context.authoring.instruction).not.toContain("employeeRevision");
  expect(context.authoring.instruction).not.toContain("Skill → Employee");
  await user.click(screen.getByRole("button", { name: "关闭助手" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "助手" })).toBeNull());
  await user.click(screen.getByRole("button", { name: "编辑自动化草稿" }));
  expect(screen.queryByRole("dialog", { name: "助手" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "打开页面助手" }));
  await screen.findByRole("dialog", { name: "助手" });
  expect(JSON.parse(screen.getByTestId("embedded-assistant-context").textContent!).context.authoring.instruction).toContain("manual edit");
});

describe("GlobalAssistant", () => {
  it("顶栏移除待处理与交付页签并提供直达工作区 Inbox 的快捷入口", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/workspace-a/tasks"]}>
          <Routes>
            <Route path="/w/:workspaceId/tasks" element={<GlobalAssistant workspaceId="workspace-a" onPinnedChange={() => undefined} />} />
            <Route path="/w/:workspaceId/inbox" element={<h1>Inbox 工作台</h1>} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    const panel = await screen.findByRole("dialog", { name: "助手" });
    expect(within(panel).queryByRole("tab", { name: "待处理" })).toBeNull();
    expect(within(panel).queryByRole("tab", { name: "交付" })).toBeNull();
    expect(within(panel).queryByRole("tab", { name: "对话" })).toBeNull();
    expect(within(panel).getByRole("button", { name: "新建助手对话" })).toBeTruthy();
    expect(within(panel).getByRole("button", { name: "历史对话" })).toBeTruthy();
    expect(within(panel).getByRole("button", { name: "关闭助手" })).toBeTruthy();
    const inbox = within(panel).getByRole("link", { name: "Inbox" });
    expect(inbox.getAttribute("href")).toBe("/w/workspace-a/inbox");
    await user.click(inbox);
    expect(await screen.findByRole("heading", { name: "Inbox 工作台" })).toBeTruthy();
  });
  it("使用右侧贴边品牌徽标句柄且无拖动状态，支持键盘打开、面板头部展示品牌徽标并在 Escape 后恢复焦点", async () => {
    const user = userEvent.setup();
    renderAssistant();
    const launcher = screen.getByRole("button", { name: "打开页面助手" });
    expect(launcher.className).toContain("fixed right-0 top-1/2");
    expect(launcher.querySelector('img[src="/logo-mark.svg"]')).toBeTruthy();
    expect(window.localStorage.getItem("fusion-assistant-launcher-position-v1")).toBeNull();
    launcher.focus();
    await user.keyboard("{Enter}");
    const panel = await screen.findByRole("dialog", { name: "助手" });
    expect(panel.querySelector('img[src="/logo-mark.svg"]')).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(document.activeElement).toBe(launcher);
  });

  it("切页更新准确的资源语境，取消关联后切页仍保持取消", async () => {
    const user = userEvent.setup();
    function Navigation() {
      const navigate = useNavigate();
      return <><button onClick={() => navigate("/w/workspace-a/agents/flows/definition-a")}>切到编排</button><button onClick={() => navigate("/w/workspace-a/runtimes/task-a/terminal")}>切到终端</button><GlobalAssistant workspaceId="workspace-a" onPinnedChange={() => undefined} /></>;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/knowledge/bases/kb-a?tab=graph"]}><Navigation /></MemoryRouter></QueryClientProvider>);
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    const context = () => JSON.parse(screen.getByTestId("embedded-assistant-context").textContent!).context;
    expect(context().page.resources).toContainEqual({ kind: "knowledge_base", id: "kb-a" });
    await user.click(screen.getByRole("button", { name: "切到编排" }));
    expect(context().page.resources).toContainEqual({ kind: "cowork_definition", id: "definition-a" });
    expect(context().title).not.toBe("Flow Template");
    await user.click(screen.getByRole("button", { name: "取消关联" }));
    expect(context()).toBeUndefined();
    await user.click(screen.getByRole("button", { name: "切到终端" }));
    expect(context()).toBeUndefined();
    await user.click(screen.getByRole("button", { name: "关联页面" }));
    expect(context().page.resources).toContainEqual({ kind: "task", id: "task-a" });
    expect(context().title).not.toBe("平台设置");
  });

  it("员工创建页向真实助手外壳提供创建语境和指引", async () => {
    const user = userEvent.setup();
    renderAssistant("workspace-a", "/w/workspace-a/my-ai/agents/new");
    expect(await screen.findByRole("dialog", { name: "助手" })).toBeTruthy();
    await screen.findByTestId("embedded-assistant-context");
    const supplied = JSON.parse(screen.getByTestId("embedded-assistant-context").textContent!);
    expect(supplied.context.page.pageId).toBe("employees.create");
    expect(supplied.context.page.resources).toEqual([]);
    expect(supplied.context.title).toBe("创建员工");
    await user.click(screen.getByRole("button", { name: "查看当前页面使用指引" }));
    expect(screen.getByRole("list").textContent).toContain("填写名称和 Prompt");
    expect(screen.queryByText("未识别页面")).toBeNull();
  });

  it("员工经验入口不自动打开助手，切回自定义后打开且关闭后不被查询参数变化重开", async () => {
    const user = userEvent.setup();
    function Navigation() {
      const navigate = useNavigate();
      return <><button onClick={() => navigate("?method=form")}>自定义员工</button><button onClick={() => navigate("?method=form&scope=public")}>更新范围</button><GlobalAssistant workspaceId="workspace-a" onPinnedChange={() => undefined} /></>;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/my-ai/agents/new?method=experience"]}><Navigation /></MemoryRouter></QueryClientProvider>);
    expect(screen.queryByRole("dialog", { name: "助手" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "自定义员工" }));
    expect(await screen.findByRole("dialog", { name: "助手" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "关闭助手" }));
    await user.click(screen.getByRole("button", { name: "更新范围" }));
    expect(screen.queryByRole("dialog", { name: "助手" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    expect(await screen.findByRole("dialog", { name: "助手" })).toBeTruthy();
  });

  it("个人 AI 偏好页仍给嵌入聊天提供实际 Workspace，指引可用键盘展开", async () => {
    const user = userEvent.setup();
    renderAssistant("workspace-a", "/account/ai-work-preferences");
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    const supplied = JSON.parse(screen.getByTestId("embedded-assistant-context").textContent!);
    expect(supplied.workspaceId).toBe("workspace-a");
    expect(supplied.context.title).toContain("AI 工作偏好");
    const guide = screen.getByRole("button", { name: "查看当前页面使用指引" });
    guide.focus();
    await user.keyboard("{Enter}");
    expect(guide.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("navigation", { name: "页面帮助入口" })).toBeTruthy();
    expect(screen.getByText(/实时状态以查询结果为准/)).toBeTruthy();
  });

  it("uses an independent assistant history for each mounted Workspace", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listChatConversations).mockImplementation(async (workspaceId) => workspaceId === "workspace-a" ? [{
      id: "assistant-a", userId: "member", workspaceId, type: "assistant_chat", title: "A 的历史", assistantFeatures: ["workflow"], createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z",
    }] : [{
      id: "assistant-b", userId: "member", workspaceId, type: "assistant_chat", title: "B 的历史", assistantFeatures: ["knowledge"], createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z",
    }]);
    const rendered = renderAssistant();
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    await user.click(screen.getByRole("button", { name: "历史对话" }));
    expect(await screen.findByText("A 的历史")).toBeTruthy();
    rendered.unmount();

    renderAssistant("workspace-b", "/w/workspace-b/knowledge");
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    await user.click(screen.getByRole("button", { name: "历史对话" }));
    expect(await screen.findByText("B 的历史")).toBeTruthy();
    expect(screen.queryByText("A 的历史")).toBeNull();
    expect(rpc.listChatConversations).toHaveBeenCalledWith("workspace-a", "assistant_chat");
    expect(rpc.listChatConversations).toHaveBeenCalledWith("workspace-b", "assistant_chat");
  });

  it("filters persisted assistant features by current page or an explicit feature", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listChatConversations).mockResolvedValue([
      { id: "workflow", userId: "member", workspaceId: "workspace-a", type: "assistant_chat", title: "发布 Flow", assistantFeatures: ["workflow"], createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z" },
      { id: "knowledge", userId: "member", workspaceId: "workspace-a", type: "assistant_chat", title: "知识库问题", assistantFeatures: ["knowledge"], createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z" },
      { id: "legacy", userId: "member", workspaceId: "workspace-a", type: "assistant_chat", title: "旧记录", createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z" },
    ]);
    renderAssistant();
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    await user.click(screen.getByRole("button", { name: "历史对话" }));
    await user.click(screen.getByRole("tab", { name: "当前功能" }));
    expect(await screen.findByText("发布 Flow")).toBeTruthy();
    expect(screen.queryByText("知识库问题")).toBeNull();
    expect(screen.queryByText("旧记录")).toBeNull();

    await user.click(screen.getByRole("combobox", { name: "按功能筛选" }));
    await user.click(screen.getByRole("option", { name: "知识库" }));
    expect(await screen.findByText("知识库问题")).toBeTruthy();
    expect(screen.queryByText("发布 Flow")).toBeNull();
  });

  it("shows the history failure state and retries the same Workspace query", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listChatConversations).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce([]);
    renderAssistant();
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    await user.click(screen.getByRole("button", { name: "历史对话" }));
    expect((await screen.findByRole("alert")).textContent).toContain("历史对话读取失败");
    await user.click(within(screen.getByRole("alert")).getByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.listChatConversations).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("没有匹配的对话")).toBeTruthy();
  });

  it("点击直接打开侧栏，关闭后重新打开仍为侧栏并保留同一聊天", async () => {
    const user = userEvent.setup();
    const pinned = vi.fn();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/tasks"]}><GlobalAssistant workspaceId="workspace-a" onPinnedChange={pinned} /></MemoryRouter></QueryClientProvider>);
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    const panel = screen.getByRole("dialog", { name: "助手" });
    expect(panel.getAttribute("data-layout")).toBe("docked");
    expect(pinned).toHaveBeenLastCalledWith(true);
    expect(within(panel).queryByRole("button", { name: "固定到侧边" })).toBeNull();
    expect(within(panel).queryByRole("button", { name: "切换为悬浮卡片" })).toBeNull();
    await user.click(within(panel).getByRole("button", { name: "关闭助手" }));
    expect(pinned).toHaveBeenLastCalledWith(false);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "打开页面助手" }));
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    expect(screen.getByRole("dialog", { name: "助手" }).getAttribute("data-layout")).toBe("docked");
    expect(screen.getByTestId("embedded-assistant-chat").textContent).toContain("任务:new");
  });

  it("弹窗起草保持右侧布局与父表单焦点范围，Escape只关闭助手", async () => {
    const user = userEvent.setup();
    const pinned = vi.fn();
    function Form() {
      const [value, setValue] = useState("");
      return <AssistantAuthoringProvider><Dialog open title="填写任务" onClose={() => undefined}>
        <AssistantTextarea aria-label="弹窗诉求" value={value} onValueChange={setValue} assistanceLabel="弹窗诉求" purpose="requirements" />
      </Dialog><GlobalAssistant workspaceId="workspace-a" onPinnedChange={pinned} /></AssistantAuthoringProvider>;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter><Form /></MemoryRouter></QueryClientProvider>);
    await user.click(screen.getByRole("button", { name: "帮我起草：弹窗诉求" }));
    const parent = screen.getByRole("dialog", { name: "填写任务" });
    const assistant = screen.getByRole("dialog", { name: "助手" });
    expect(parent.contains(assistant)).toBe(true);
    expect(assistant.getAttribute("data-layout")).toBe("docked");
    expect(pinned).toHaveBeenLastCalledWith(false);
    within(assistant).getByRole("button", { name: "关闭助手" }).focus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "助手" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "填写任务" })).toBe(parent);
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "弹窗诉求" }));
  });

  it("opens from the global event without changing the current route", async () => {
    renderAssistant();
    fireEvent(window, new Event("fusion:open-assistant"));
    expect(await screen.findByRole("dialog", { name: "助手" })).toBeTruthy();
    expect(screen.getByTestId("embedded-assistant-chat").textContent).toContain("任务:new");
  });
});
