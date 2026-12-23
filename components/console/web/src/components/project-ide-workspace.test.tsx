// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect, useState, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  createMemoryRouter,
  Outlet,
  RouterProvider,
  useLocation,
  useNavigate,
} from "react-router-dom";
import { ProjectIDEWorkspace } from "./project-ide-workspace";
import { projectIDEApi, type ProjectIDEAPI } from "../lib/project-ide-api";
import { SessionFilesPanel, type SessionFilesAccess } from "./session-files-panel";
import { SessionFileCommands } from "../lib/session-file-commands";
import { SettingsDraftNavigationProvider } from "./settings-draft-navigation";
import { clearSessionEditorState, useSessionEditor } from "./session-editor-state";

vi.mock("./session-files-panel", () => ({
  SessionFilesPanel: vi.fn((props: {
    workspaceId: string;
    conversationId: string;
    scope: string;
    active?: boolean;
    fixedScope?: boolean;
    readOnly?: boolean;
    embedded?: boolean;
    toolbarActions?: ReactNode;
    access?: unknown;
    revealReference?: { path: string; nonce: number };
    revealChanges?: number;
  }) => (
    <div
      data-testid={`session-files-${props.scope}`}
      data-workspace-id={props.workspaceId}
      data-conversation-id={props.conversationId}
      data-active={String(Boolean(props.active))}
      data-fixed-scope={String(Boolean(props.fixedScope))}
      data-readonly={String(Boolean(props.readOnly))}
      data-embedded={String(Boolean(props.embedded))}
      data-access={String(Boolean(props.access))}
      data-reveal-path={props.revealReference?.path ?? ""}
      data-reveal-changes={props.revealChanges ?? ""}
    >
      轻量文件面板：{props.scope}
      {props.toolbarActions}
    </div>
  )),
}));
vi.mock("../lib/project-ide-api", () => ({
  projectIDEApi: {
    status: vi.fn(),
    open: vi.fn(),
    command: vi.fn(),
    events: vi.fn(),
    listPreviews: vi.fn(),
    registerPreview: vi.fn(),
    revokePreview: vi.fn(),
  },
}));

const api = vi.mocked(projectIDEApi);

function injectedAPI() {
  return {
    status: vi.fn<ProjectIDEAPI["status"]>().mockResolvedValue({ running: false, generation: 1, previewAvailable: false }),
    open: vi.fn<ProjectIDEAPI["open"]>().mockResolvedValue({ clientId: "injected", rootPath: "/workspace/thread", generation: 1, launchPath: "/ide/injected" }),
    command: vi.fn<ProjectIDEAPI["command"]>().mockResolvedValue(undefined),
    events: vi.fn<ProjectIDEAPI["events"]>().mockResolvedValue({ connected: true, dirty: false, events: [] }),
    listPreviews: vi.fn<ProjectIDEAPI["listPreviews"]>().mockResolvedValue([]),
    registerPreview: vi.fn<ProjectIDEAPI["registerPreview"]>(),
    revokePreview: vi.fn<ProjectIDEAPI["revokePreview"]>().mockResolvedValue(undefined),
  };
}

function renderWorkspace(
  onReference = vi.fn(),
  active = true,
  revealReference?: Parameters<
    typeof ProjectIDEWorkspace
  >[0]["revealReference"],
  options?: { projectId?: string; initialScope?: Parameters<typeof ProjectIDEWorkspace>[0]["initialScope"] },
) {
  const projectId = options && "projectId" in options ? options.projectId : "project-1";
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <ProjectIDEWorkspace
        workspaceId="workspace-1"
        conversationId="conversation-1"
        projectId={projectId}
        initialScope={options?.initialScope}
        active={active}
        onReference={onReference}
        revealReference={revealReference}
      />
    </QueryClientProvider>,
  );
}

function WorkspaceRouterRoot({ client }: { client: QueryClient }) {
  return (
    <QueryClientProvider client={client}>
      <SettingsDraftNavigationProvider>
        <Outlet />
      </SettingsDraftNavigationProvider>
    </QueryClientProvider>
  );
}

function RoutedWorkspace() {
  const location = useLocation();
  const navigate = useNavigate();
  const [active, setActive] = useState(true);
  const conversationId =
    new URLSearchParams(location.search).get("conversation") ??
    "conversation-1";
  return (
    <>
      <ButtonForTest onClick={() => navigate("?conversation=conversation-2")}>
        切换会话
      </ButtonForTest>
      <ButtonForTest onClick={() => setActive((value) => !value)}>
        切换协作面板
      </ButtonForTest>
      <ProjectIDEWorkspace
        key={conversationId}
        workspaceId="workspace-1"
        conversationId={conversationId}
        active={active}
        onReference={vi.fn()}
      />
    </>
  );
}

function ButtonForTest({
  children,
  onClick,
}: {
  children: string;
  onClick: () => void;
}) {
  return <button onClick={onClick}>{children}</button>;
}

function renderRoutedWorkspace() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const router = createMemoryRouter(
    [
      {
        element: <WorkspaceRouterRoot client={client} />,
        children: [{ path: "/chat", element: <RoutedWorkspace /> }],
      },
    ],
    { initialEntries: ["/chat?conversation=conversation-1"] },
  );
  render(<RouterProvider router={router} />);
  return { router, client };
}

function DraftSeeder() {
  const state = useSessionEditor("workspace-1", "conversation-1");
  useEffect(() => {
    const doc = {
      instance: {},
      key: "repositories/draft.ts",
      scope: "repositories" as const,
      file: { path: "draft.ts", name: "draft.ts", kind: "file" as const, size: 4, modifiedAt: "", text: true },
      text: "draft",
      base: "base",
      revision: "revision-1",
      editable: true,
    };
    state.update((current) => ({ documents: [doc], active: doc.key }));
  }, []);
  return null;
}

function DraftProbe() {
  const { documents } = useSessionEditor("workspace-1", "conversation-1");
  return <output data-testid="draft-probe">{documents.map((doc) => doc.text).join("|")}</output>;
}

function renderWorkspaceWithDraft() {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <DraftSeeder />
      <DraftProbe />
      <ProjectIDEWorkspace workspaceId="workspace-1" conversationId="conversation-1" projectId="project-1" active onReference={vi.fn()} />
    </QueryClientProvider>,
  );
}

async function connectIDE() {
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "VS Code" }));
  const connect = screen.queryByRole("button", { name: "连接编辑器" }) ??
    screen.queryByRole("button", { name: "重新连接" });
  if (connect) await user.click(connect);
  return user;
}

describe("ProjectIDEWorkspace", () => {
  beforeEach(() => {
    api.status.mockResolvedValue({
      running: false,
      generation: 1,
      previewAvailable: false,
    });
    api.open.mockResolvedValue({
      clientId: "embedded",
      rootPath: "/workspace/demo",
      generation: 1,
      launchPath: "/ide/embedded",
    });
    api.events.mockResolvedValue({ connected: true, dirty: false, events: [] });
    api.listPreviews.mockResolvedValue([]);
  });
  afterEach(() => {
    cleanup();
    clearSessionEditorState();
    vi.restoreAllMocks();
    vi.resetAllMocks();
    vi.useRealTimers();
  });

  const embeddedPreview = (url: string, expiresAt = new Date(Date.now() + 60_000).toISOString()) => ({
    id: "preview-1",
    port: 5173,
    url,
    expiresAt,
    basePath: "/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/",
  });
  const embeddedURL = () => `${window.location.origin}/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/`;

  it("内嵌只读工作空间去掉重复页头和不可用页签，资料操作只进入资料区", async () => {
    const injected = injectedAPI();
    injected.status.mockResolvedValue({ running: false, rootPath: "/workspace/thread-a", generation: 1, previewAvailable: false });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const materialsActions = <button type="button">上传 Thread 资料</button>;
    const view = render(<QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="thread-a" active embedded readOnly api={injected} materialsActions={materialsActions} editorUnavailableReason="原型不连接远程编辑器" /></QueryClientProvider>);
    await waitFor(() => expect(injected.status).toHaveBeenCalled());
    expect(screen.queryByText("/workspace/thread-a")).toBeNull();
    expect(screen.queryByText("thread-a")).toBeNull();
    expect(screen.queryByText("原型不连接远程编辑器")).toBeNull();
    expect(screen.queryByRole("button", { name: "刷新项目状态" })).toBeNull();
    expect(screen.getAllByRole("button", { name: "在 VS Code 中打开会话工作区" })).toHaveLength(1);
    expect(screen.getByRole("button", { name: "在 VS Code 中打开会话工作区" })).toHaveProperty("disabled", true);
    expect(screen.queryByRole("tab", { name: "VS Code" })).toBeNull();
    expect(screen.queryByRole("button", { name: "项目全屏" })).toBeNull();
    const workspace = screen.getByRole("region", { name: "项目工作区" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "工作区更多操作" }));
    expect(screen.getByRole("menuitem", { name: "工作区信息" })).toBeTruthy();
    await user.click(screen.getByRole("menuitem", { name: "工作区信息" }));
    expect(screen.getByText("/workspace/thread-a")).toBeTruthy();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "工作区更多操作" }));
    const fullscreen = screen.getByRole("menuitem", { name: "项目全屏" });
    const requestFullscreen = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(workspace, "requestFullscreen", { configurable: true, value: requestFullscreen });
    await user.click(fullscreen);
    expect(requestFullscreen).toHaveBeenCalledTimes(1);
    for (const scope of ["repositories", "inputs", "artifacts"]) {
      const props = vi.mocked(SessionFilesPanel).mock.calls.filter(([value]) => value.scope === scope).at(-1)![0];
      expect(props).toMatchObject({ embedded: true, readOnly: true });
      expect(props.toolbarActions).toBe(scope === "inputs" ? materialsActions : undefined);
    }
    expect(screen.queryByRole("button", { name: "上传 Thread 资料" })).toBeNull();
    await user.click(screen.getByRole("tab", { name: "资料" }));
    expect(screen.getByRole("button", { name: "上传 Thread 资料" })).toBeTruthy();
    view.unmount(); client.clear();
  });

  it.each(["代码", "预览", "资料", "产物"])("内嵌%s页共用 VS Code 动作，外窗不改变当前页签", async (tab) => {
    const injected = injectedAPI();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const popup = { closed: false, close: vi.fn(), location: { assign: vi.fn() }, opener: window };
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const view = render(<QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="thread-a" active embedded api={injected} layoutActions={<button type="button">展开全宽</button>} /></QueryClientProvider>);
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: tab }));
    expect(injected.open).not.toHaveBeenCalled();
    expect(screen.getAllByRole("button", { name: "在 VS Code 中打开会话工作区" })).toHaveLength(1);
    const open = screen.getByRole("button", { name: "在 VS Code 中打开会话工作区" });
    const layout = screen.getByRole("button", { name: "展开全宽" });
    const more = screen.getByRole("button", { name: "工作区更多操作" });
    expect(open.textContent).toContain("VS Code");
    expect(open.querySelectorAll('svg[aria-hidden="true"]')).toHaveLength(2);
    expect(open.compareDocumentPosition(layout) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(layout.compareDocumentPosition(more) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(open);
    await waitFor(() => expect(popup.location.assign).toHaveBeenCalledWith("/ide/injected"));
    expect(injected.open).toHaveBeenCalledWith({ workspaceId: "workspace-1", conversationId: "thread-a" });
    expect(popup.opener).toBeNull();
    expect(screen.getByRole("tab", { name: tab }).getAttribute("data-state")).toBe("active");
    expect(screen.queryByRole("tab", { name: "VS Code" })).toBeNull();
    expect(screen.queryByTitle("项目编辑器")).toBeNull();
    view.unmount(); client.clear();
  });

  it("内嵌外窗启动失败可重试，pending 和权限变更不重复启动", async () => {
    const injected = injectedAPI();
    let resolveOpen: ((value: Awaited<ReturnType<ProjectIDEAPI["open"]>>) => void) | undefined;
    injected.open.mockImplementationOnce(() => new Promise((resolve) => { resolveOpen = resolve; }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (readOnly: boolean) => <QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="thread-a" active embedded readOnly={readOnly} api={injected} /></QueryClientProvider>;
    const firstPopup = { closed: false, close: vi.fn(), location: { assign: vi.fn() }, opener: window };
    const secondPopup = { closed: false, close: vi.fn(), location: { assign: vi.fn() }, opener: window };
    const thirdPopup = { closed: false, close: vi.fn(), location: { assign: vi.fn() }, opener: window };
    vi.spyOn(window, "open").mockReturnValueOnce(firstPopup as unknown as Window).mockReturnValueOnce(secondPopup as unknown as Window).mockReturnValueOnce(thirdPopup as unknown as Window);
    const view = render(panel(false));
    const user = userEvent.setup();
    const open = screen.getByRole("button", { name: "在 VS Code 中打开会话工作区" });
    await user.click(open);
    expect(open).toHaveProperty("disabled", true);
    fireEvent.click(open);
    expect(injected.open).toHaveBeenCalledTimes(1);
    view.rerender(panel(true));
    await act(async () => resolveOpen?.({ clientId: "late", rootPath: "/workspace/thread", generation: 1, launchPath: "/ide/late" }));
    expect(firstPopup.close).toHaveBeenCalledTimes(1);
    expect(firstPopup.location.assign).not.toHaveBeenCalled();
    expect(open).toHaveProperty("disabled", true);
    view.rerender(panel(false));
    injected.open.mockRejectedValueOnce(new Error("外窗服务失败"));
    await user.click(open);
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", "请求失败，请稍后重试。");
    expect(secondPopup.close).toHaveBeenCalledTimes(1);
    await user.click(open);
    await waitFor(() => expect(thirdPopup.location.assign).toHaveBeenCalledWith("/ide/injected"));
    expect(screen.queryByRole("alert")).toBeNull();
    view.unmount(); client.clear();
  });

  it("内嵌关闭动作回调父组件，刷新状态在更多操作中", async () => {
    const injected = injectedAPI();
    const onClose = vi.fn();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="thread-a" active embedded api={injected} onClose={onClose} /></QueryClientProvider>);
    await waitFor(() => expect(injected.status).toHaveBeenCalledTimes(1));
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "工作区更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "刷新项目状态" }));
    await waitFor(() => expect(injected.status).toHaveBeenCalledTimes(2));
    await user.click(screen.getByRole("button", { name: "关闭会话详情" }));
    expect(onClose).toHaveBeenCalledTimes(1);
    view.unmount(); client.clear();
  });

  it("无 Router 与引用回调时支持只读注入、本地预览和明确禁用外部编辑器", async () => {
    const injected = injectedAPI();
    const filesAccess: SessionFilesAccess = { list: vi.fn(), read: vi.fn(), commands: new SessionFileCommands("workspace-1", "thread-a") };
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const popup = vi.spyOn(window, "open");
    const view = render(<QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="thread-a" active api={injected} filesAccess={filesAccess} readOnly previewContent={<article aria-label="本地预览">只在页面内渲染</article>} editorUnavailableReason="此原型不连接真实 IDE" /></QueryClientProvider>);
    await waitFor(() => expect(injected.status).toHaveBeenCalledWith({ workspaceId: "workspace-1", conversationId: "thread-a" }));
    for (const scope of ["repositories", "inputs", "artifacts"]) {
      const props = vi.mocked(SessionFilesPanel).mock.calls.filter(([value]) => value.scope === scope).at(-1)![0];
      expect(props).toMatchObject({ access: filesAccess, readOnly: true, embedded: false, conversationId: "thread-a", fixedScope: true });
      expect(props.toolbarActions).toBeUndefined();
      expect(props.onReference).toBeUndefined();
    }
    expect(screen.getByText("此原型不连接真实 IDE")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "VS Code" })).toHaveProperty("disabled", true);
    const open = screen.getByRole("button", { name: "在新窗口打开编辑器" });
    expect(open).toHaveProperty("disabled", true);
    await userEvent.click(open);
    await userEvent.click(screen.getByRole("tab", { name: "预览" }));
    expect(screen.getByLabelText("本地预览")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "登记" })).toBeNull();
    expect(injected.listPreviews).not.toHaveBeenCalled();
    expect(injected.open).not.toHaveBeenCalled();
    expect(popup).not.toHaveBeenCalled();
    for (const method of Object.values(api)) expect(method).not.toHaveBeenCalled();
    popup.mockRestore(); view.unmount(); client.clear();
  });

  it("IDE 状态、连接、事件、选区命令和预览操作全部使用注入 API", async () => {
    const injected = injectedAPI();
    injected.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    injected.listPreviews.mockResolvedValue([embeddedPreview(embeddedURL())]);
    injected.registerPreview.mockResolvedValue(embeddedPreview(embeddedURL()));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const context = { workspaceId: "workspace-1", conversationId: "conversation-1" };
    const view = render(<QueryClientProvider client={client}><ProjectIDEWorkspace {...context} active api={injected} onReference={vi.fn()} /></QueryClientProvider>);
    const user = await connectIDE();
    await waitFor(() => expect(injected.events).toHaveBeenCalledWith(context, "injected", 0));
    await user.click(screen.getByRole("button", { name: "引用选区" }));
    expect(injected.command).toHaveBeenCalledWith(context, { clientId: "injected", type: "captureSelection" });
    await user.click(screen.getByRole("tab", { name: "预览" }));
    expect(await screen.findByTitle("项目预览")).toHaveProperty("src", embeddedURL());
    await user.type(screen.getByRole("textbox", { name: "预览端口" }), "5173");
    await user.click(screen.getByRole("button", { name: "登记" }));
    await waitFor(() => expect(injected.registerPreview).toHaveBeenCalledWith(context, 5173));
    await user.click(screen.getByRole("button", { name: "撤销当前预览" }));
    await waitFor(() => expect(injected.revokePreview).toHaveBeenCalledWith(context, "preview-1"));
    for (const method of Object.values(api)) expect(method).not.toHaveBeenCalled();
    view.unmount(); client.clear();
  });

  it("缺少引用回调时收到 IDE 选区事件不会报错或提供无效引用操作", async () => {
    const injected = injectedAPI();
    injected.events.mockResolvedValue({ connected: true, dirty: false, events: [{ id: 1, type: "selection", path: "src/thread.ts", scope: "repositories", content: "thread", startLine: 1, endLine: 1, unsaved: false }] });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="thread-a" active api={injected} /></QueryClientProvider>);
    await connectIDE();
    await waitFor(() => expect(injected.events).toHaveBeenCalled());
    expect(screen.getByRole("button", { name: "引用选区" })).toHaveProperty("disabled", true);
    expect(injected.command).not.toHaveBeenCalled();
    view.unmount(); client.clear();
  });

  it("只嵌入当前会话的可信入口，刷新仅重载预览 iframe", async () => {
    api.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    api.listPreviews.mockResolvedValue([embeddedPreview(embeddedURL())]);
    renderWorkspace();
    await userEvent.setup().click(screen.getByRole("tab", { name: "预览" }));
    const iframe = await screen.findByTitle("项目预览");
    expect(iframe.getAttribute("src")).toBe(embeddedURL());
    expect(screen.getAllByText("端口 5173").length).toBeGreaterThan(0);
    expect(screen.queryByText("端口 5,173")).toBeNull();
    expect(api.open).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("button", { name: "刷新预览" }));
    expect(screen.getByTitle("项目预览")).not.toBe(iframe);
    expect(api.open).not.toHaveBeenCalled();
  });

  it("预览填满页签剩余空间，forceMount 的非活动页签隐藏且保留 iframe", async () => {
    api.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    api.listPreviews.mockResolvedValue([embeddedPreview(embeddedURL())]);
    renderWorkspace();
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "预览" }));
    const iframe = await screen.findByTitle("项目预览");
    const panel = iframe.closest('[data-slot="tabs-content"]');
    expect(panel?.classList.contains("flex")).toBe(true);
    expect(panel?.classList.contains("flex-col")).toBe(true);
    expect(panel?.classList.contains("[&[hidden]]:hidden")).toBe(true);
    expect(iframe.classList.contains("flex-1")).toBe(true);
    expect(iframe.classList.contains("min-h-0")).toBe(true);
    await user.click(screen.getByRole("tab", { name: "资料" }));
    expect(panel?.hasAttribute("hidden")).toBe(true);
    expect(screen.getByTitle("项目预览")).toBe(iframe);
    await user.click(screen.getByRole("tab", { name: "预览" }));
    expect(panel?.hasAttribute("hidden")).toBe(false);
    expect(screen.getByTitle("项目预览")).toBe(iframe);
  });

  it.each([
    "https://evil.example/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/",
    "/__fusion_preview/workspaces/workspace-2/conversations/conversation-1/ports/5173/",
    "/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/?token=secret",
    "/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/ports/5173/#fragment",
  ])("拒绝非法同源入口 %s", async (url) => {
    api.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    api.listPreviews.mockResolvedValue([embeddedPreview(url)]);
    renderWorkspace();
    await userEvent.setup().click(screen.getByRole("tab", { name: "预览" }));
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", "预览地址不符合当前会话的访问合同。");
    expect(screen.queryByTitle("项目预览")).toBeNull();
  });

  it("授权到期时卸载 iframe", async () => {
    api.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    api.listPreviews.mockResolvedValue([embeddedPreview(embeddedURL(), new Date(Date.now() + 200).toISOString())]);
    renderWorkspace();
    await userEvent.setup().click(screen.getByRole("tab", { name: "预览" }));
    await screen.findByTitle("项目预览");
    await waitFor(() => expect(screen.queryByTitle("项目预览")).toBeNull(), { timeout: 2200 });
    expect(screen.getByRole("alert").textContent).toContain("已到期");
  });

  it("拒绝旧独立域和同源非会话地址", async () => {
    api.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    for (const url of ["https://preview.example/app/?__fusion_launch=ticket", `${window.location.origin}/app/`]) {
      api.listPreviews.mockResolvedValue([{ id: "legacy", port: 5173, url, expiresAt: new Date(Date.now() + 60_000).toISOString() }]);
      const { unmount } = renderWorkspace();
      await userEvent.setup().click(screen.getByRole("tab", { name: "预览" }));
      await screen.findByRole("alert");
      expect(screen.queryByTitle("项目预览")).toBeNull();
      unmount();
    }
  });

  it("登记只提交端口并校验端口", async () => {
    api.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    api.registerPreview.mockResolvedValue(embeddedPreview(embeddedURL()));
    renderWorkspace();
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "预览" }));
    const port = screen.getByRole("textbox", { name: "预览端口" });
    await user.type(port, "9090");
    expect(screen.getByRole("button", { name: "登记" }).hasAttribute("disabled")).toBe(true);
    await user.clear(port);
    await user.type(port, "5173");
    await user.click(screen.getByRole("button", { name: "登记" }));
    await waitFor(() => expect(api.registerPreview).toHaveBeenCalledWith(
      { workspaceId: "workspace-1", conversationId: "conversation-1" }, 5173,
    ));
  });

  it("新窗口续期只提交端口且严格校验同源会话地址", async () => {
    api.status.mockResolvedValue({ running: true, generation: 1, previewAvailable: true });
    api.listPreviews.mockResolvedValue([embeddedPreview(embeddedURL())]);
    api.registerPreview.mockResolvedValue(embeddedPreview(embeddedURL()));
    const popup = { close: vi.fn(), opener: window, location: { assign: vi.fn() } };
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    renderWorkspace();
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "预览" }));
    await user.click(screen.getByRole("button", { name: "在新窗口打开预览" }));
    await waitFor(() => expect(popup.location.assign).toHaveBeenCalledWith(embeddedURL()));
    expect(api.registerPreview).toHaveBeenCalledWith({ workspaceId: "workspace-1", conversationId: "conversation-1" }, 5173);
    expect(popup.opener).toBeNull();
  });

  it("代码页默认显示原生文件面板，状态就绪也不启动 IDE", async () => {
    renderWorkspace();
    await screen.findByText("轻量文件面板：project");
    expect(screen.getByRole("tab", { name: "代码" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByTestId("session-files-project").dataset).toMatchObject({
      workspaceId: "workspace-1", conversationId: "conversation-1", active: "true", fixedScope: "true",
    });
    expect(api.open).not.toHaveBeenCalled();
  });

  it("项目和仓库引用都交给原生代码面板，不启动 IDE", async () => {
    for (const scope of ["project", "repositories"] as const)
      for (const unsaved of [false, true]) {
        const { unmount } = renderWorkspace(vi.fn(), true, {
          workspaceId: "workspace-1", conversationId: "conversation-1", scope,
          path: "src/app.ts", startLine: 2, endLine: 3, content: "const app = 1", unsaved, nonce: Number(unsaved) + (scope === "project" ? 1 : 2),
        });
        await waitFor(() => expect(screen.getByTestId(`session-files-${scope}`).dataset.revealPath).toBe("src/app.ts"));
        expect(screen.getByRole("tab", { name: "代码" }).getAttribute("aria-selected")).toBe("true");
        expect(api.open).not.toHaveBeenCalled();
        expect(api.command).not.toHaveBeenCalled();
        unmount();
      }
  });

  it("新的变更定位 nonce 返回常驻代码面板，资料面板不接收变更意图", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const workspace = (revealChanges?: number) => <QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="conversation-1" initialScope="repositories" active revealChanges={revealChanges} /></QueryClientProvider>;
    const view = render(workspace());
    const codePanel = await screen.findByTestId("session-files-repositories");
    expect(codePanel.dataset.revealChanges).toBe("");
    await user.click(screen.getByRole("tab", { name: "资料" }));
    view.rerender(workspace(1));
    await waitFor(() => expect(screen.getByRole("tab", { name: "代码" }).getAttribute("aria-selected")).toBe("true"));
    expect(screen.getByTestId("session-files-repositories")).toBe(codePanel);
    expect(codePanel.dataset.revealChanges).toBe("1");
    expect(screen.getByTestId("session-files-inputs").dataset.revealChanges).toBe("");
    await user.click(screen.getByRole("tab", { name: "资料" }));
    view.rerender(workspace(1));
    expect(screen.getByRole("tab", { name: "资料" }).getAttribute("aria-selected")).toBe("true");
    view.rerender(workspace(2));
    await waitFor(() => expect(screen.getByRole("tab", { name: "代码" }).getAttribute("aria-selected")).toBe("true"));
    expect(screen.getByTestId("session-files-repositories")).toBe(codePanel);
    expect(codePanel.dataset.revealChanges).toBe("2");
    expect(api.open).not.toHaveBeenCalled();
  });

  it("代码 scope 优先采用 initialScope，否则按 projectId 选择", async () => {
    const initialized = renderWorkspace(vi.fn(), true, undefined, { initialScope: "repositories" });
    await screen.findByText("轻量文件面板：repositories");
    initialized.unmount();
    const noProject = renderWorkspace(vi.fn(), true, undefined, { projectId: undefined });
    await screen.findByText("轻量文件面板：repositories");
    noProject.unmount();
    renderWorkspace();
    await screen.findByText("轻量文件面板：project");
    expect(api.open).not.toHaveBeenCalled();
  });

  it("资料引用仍打开资料页，切到 IDE 也不启动直到显式点击", async () => {
    renderWorkspace(vi.fn(), true, {
      workspaceId: "workspace-1",
      conversationId: "conversation-1",
      scope: "inputs",
      path: "notes.txt",
      content: "",
      unsaved: false,
      nonce: 1,
    });
    await screen.findByText("轻量文件面板：inputs");
    expect(api.open).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("tab", { name: "VS Code" }));
    expect(api.open).not.toHaveBeenCalled();
    expect(screen.queryByTitle("项目编辑器")).toBeNull();
  });

  it("未保存引用直接定位原生代码草稿，不弹旧草稿对话框或启动 IDE", async () => {
    renderWorkspace(vi.fn(), true, {
      workspaceId: "workspace-1",
      conversationId: "conversation-1",
      scope: "repositories",
      path: "draft.ts",
      content: "unsaved",
      unsaved: true,
      nonce: 1,
    });
    await waitFor(() => expect(screen.getByTestId("session-files-repositories").dataset.revealPath).toBe("draft.ts"));
    expect(screen.queryByRole("dialog", { name: "旧代码草稿" })).toBeNull();
    expect(api.open).not.toHaveBeenCalled();
  });

  it("环境状态不可用时不启动编辑器", async () => {
    api.status.mockRejectedValue(new Error("环境未就绪"));
    renderWorkspace();
    await screen.findByText(/无法读取项目状态/);
    expect(api.open).not.toHaveBeenCalled();
  });

  it("切页不会自动重试失败 IDE，只有显式点击连接才请求", async () => {
    api.open.mockRejectedValueOnce(Object.assign(new Error("private diagnostic"), { code: "project_ide.unavailable" }));
    renderWorkspace();
    await userEvent.setup().click(screen.getByRole("tab", { name: "VS Code" }));
    expect(api.open).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("button", { name: "连接编辑器" }));
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "服务暂不可用，请稍后重试。",
    );
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "代码" }));
    await user.click(screen.getByRole("tab", { name: "VS Code" }));
    expect(api.open).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "重新连接" }));
    await screen.findByTitle("项目编辑器");
    expect(api.open).toHaveBeenCalledTimes(2);
  });

  it("切换到 IDE 页不启动连接，用户显式点击后才连接", async () => {
    let finish!: (
      value: Awaited<ReturnType<typeof projectIDEApi.open>>,
    ) => void;
    api.open.mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );
    renderWorkspace();
    await userEvent.setup().click(screen.getByRole("tab", { name: "VS Code" }));
    expect(api.open).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("button", { name: "连接编辑器" }));
    await waitFor(() => expect(api.open).toHaveBeenCalledTimes(1));
    expect(screen.getByRole("button", { name: "正在连接…" }).hasAttribute("disabled")).toBe(true);
    await userEvent.setup().click(screen.getByRole("tab", { name: "资料" }));
    await act(async () =>
      finish({
        clientId: "embedded",
        rootPath: "/workspace/demo",
        generation: 1,
        launchPath: "/ide/embedded",
      }),
    );
    expect(
      screen.getByRole("tab", { name: "资料" }).getAttribute("aria-selected"),
    ).toBe("true");
    expect(api.open).toHaveBeenCalledTimes(1);
  });

  it("原生草稿存在时显式打开 IDE 先确认，确认后仍保留草稿", async () => {
    renderWorkspaceWithDraft();
    await waitFor(() => expect(screen.getByTestId("draft-probe").textContent).toBe("draft"));
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "VS Code" }));
    await user.click(screen.getByRole("button", { name: "处理旧草稿" }));
    await screen.findByRole("dialog", { name: "先处理旧草稿" });
    expect(api.open).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "返回" }));
    expect(screen.getByTestId("draft-probe").textContent).toBe("draft");
    await user.click(screen.getByRole("button", { name: "处理旧草稿" }));
    await user.click(screen.getByRole("button", { name: "保留草稿并打开编辑器" }));
    await screen.findByTitle("项目编辑器");
    expect(screen.getByTestId("draft-probe").textContent).toBe("draft");
  });

  it("显式进入 IDE 后消费选区事件并仅把引用交给当前 Composer", async () => {
    const onReference = vi.fn();
    api.status.mockResolvedValue({
      running: true,
      rootPath: "/workspace/demo",
      generation: 4,
      previewAvailable: true,
    });
    api.open.mockResolvedValue({
      clientId: "client-1",
      rootPath: "/workspace/demo",
      generation: 4,
      launchPath: "/ide/client-1",
    });
    api.events.mockResolvedValue({
      connected: true,
      dirty: false,
      events: [
        {
          id: 9,
          type: "selection",
          path: "src/app.ts",
          startLine: 3,
          endLine: 5,
          content: "const app = 1",
          unsaved: false,
        },
      ],
    });
    renderWorkspace(onReference);
    await screen.findByText("轻量文件面板：project");
    const user = await connectIDE();
    await waitFor(() =>
      expect(api.open).toHaveBeenCalledWith({
        workspaceId: "workspace-1",
        conversationId: "conversation-1",
      }),
    );
    await waitFor(() =>
      expect(onReference).toHaveBeenCalledWith(
        expect.objectContaining({
          path: "src/app.ts",
          startLine: 3,
          endLine: 5,
          scope: "project",
        }),
      ),
    );
    expect(onReference).toHaveBeenCalledTimes(1);
    expect(screen.getByTitle("项目编辑器").getAttribute("src")).toBe(
      "/ide/client-1",
    );
  });

  it("代码页与资料页切换时保留已显式打开的 IDE iframe", async () => {
    api.status.mockResolvedValue({
      running: true,
      generation: 1,
      previewAvailable: false,
    });
    api.open.mockResolvedValue({
      clientId: "client-1",
      rootPath: "/workspace/demo",
      generation: 1,
      launchPath: "/ide/client-1",
    });
    api.events.mockResolvedValue({ connected: true, dirty: false, events: [] });
    renderWorkspace();
    const user = await connectIDE();
    const iframe = await screen.findByTitle("项目编辑器");
    await user.click(screen.getByRole("tab", { name: "资料" }));
    await user.click(screen.getByRole("tab", { name: "VS Code" }));
    expect(screen.getByTitle("项目编辑器")).toBe(iframe);
  });

  it("不可见工作区不查询状态或外部事件", async () => {
    renderWorkspace(vi.fn(), false);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(api.status).not.toHaveBeenCalled();
    expect(api.open).not.toHaveBeenCalled();
  });

  it("文档隐藏时不查询工作区状态", async () => {
    const hidden = Object.getOwnPropertyDescriptor(document, "hidden");
    Object.defineProperty(document, "hidden", {
      configurable: true,
      value: true,
    });
    renderWorkspace();
    await act(async () => Promise.resolve());
    expect(api.status).not.toHaveBeenCalled();
    expect(api.open).not.toHaveBeenCalled();
    if (hidden) Object.defineProperty(document, "hidden", hidden);
    else Reflect.deleteProperty(document, "hidden");
  });

  it("当前会话的代码引用定位到原生文件面板而不启动 IDE", async () => {
    renderWorkspace(vi.fn(), true, {
      workspaceId: "workspace-1",
      conversationId: "conversation-1",
      scope: "project",
      path: "src/app.ts",
      startLine: 2,
      endLine: 2,
      content: "",
      unsaved: false,
      nonce: 1,
    });
    expect(screen.getByTestId("session-files-project").dataset.revealPath).toBe("src/app.ts");
    expect(api.command).not.toHaveBeenCalled();
    expect(api.open).not.toHaveBeenCalled();
  });

  it("忽略上一会话引用并保留当前原生代码面板", async () => {
    api.status.mockResolvedValue({
      running: false,
      generation: 1,
      previewAvailable: false,
    });
    renderWorkspace(vi.fn(), true, {
      workspaceId: "workspace-1",
      conversationId: "conversation-old",
      scope: "project",
      path: "src/old.ts",
      startLine: 1,
      endLine: 1,
      content: "",
      unsaved: false,
      nonce: 9,
    });
    await screen.findByText("轻量文件面板：project");
    expect(api.open).not.toHaveBeenCalled();
    expect(api.command).not.toHaveBeenCalled();
  });

  it.each(["已保存", "尚未上报", "读取失败"])(
    "编辑器%s时切换会话不误报未保存",
    async (state) => {
      if (state === "尚未上报")
        api.events.mockReturnValue(new Promise(() => {}));
      if (state === "读取失败")
        api.events.mockRejectedValue(new Error("连接暂不可用"));
      const { router } = renderRoutedWorkspace();
      await connectIDE();
      await screen.findByTitle("项目编辑器");
      await waitFor(() => expect(api.events).toHaveBeenCalled());
      await userEvent
        .setup()
        .click(screen.getByRole("button", { name: "切换会话" }));
      expect(router.state.location.search).toBe("?conversation=conversation-2");
      expect(screen.queryByRole("dialog")).toBeNull();
    },
  );

  it("真实未保存修改保护会话切换与刷新，取消保留编辑器，保存后放行", async () => {
    api.events.mockResolvedValue({ connected: true, dirty: true, events: [] });
    const { router, client } = renderRoutedWorkspace();
    const user = await connectIDE();
    const iframe = await screen.findByTitle("项目编辑器");
    await screen.findByText("有未保存修改。");
    await waitFor(() => {
      const unload = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(unload);
      expect(unload.defaultPrevented).toBe(true);
    });
    await user.click(screen.getByRole("button", { name: "切换会话" }));
    await screen.findByRole("dialog", { name: "离开前确认代码已保存" });
    expect(router.state.location.search).toBe("?conversation=conversation-1");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByTitle("项目编辑器")).toBe(iframe);
    api.events.mockResolvedValue({ connected: true, dirty: false, events: [] });
    await act(async () => {
      await client.invalidateQueries({ queryKey: ["project-ide-events"] });
    });
    await waitFor(() => {
      const savedUnload = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(savedUnload);
      expect(savedUnload.defaultPrevented).toBe(false);
    });
    await user.click(screen.getByRole("button", { name: "切换会话" }));
    expect(router.state.location.search).toBe("?conversation=conversation-2");
  });

  it.each(["资料", "协作"])(
    "切到%s后仍同步保存状态，保留 iframe 并解除离开保护",
    async (panel) => {
      api.events.mockResolvedValue({
        connected: true,
        dirty: true,
        events: [],
      });
      const { router, client } = renderRoutedWorkspace();
      const user = await connectIDE();
      const iframe = await screen.findByTitle("项目编辑器");
      await screen.findByText("有未保存修改。");
      await user.click(
        panel === "资料"
          ? screen.getByRole("tab", { name: "资料" })
          : screen.getByRole("button", { name: "切换协作面板" }),
      );
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(screen.getByTitle("项目编辑器")).toBe(iframe);
      api.events.mockResolvedValue({
        connected: true,
        dirty: false,
        events: [],
      });
      await act(async () => {
        await client.invalidateQueries({ queryKey: ["project-ide-events"] });
      });
      await user.click(screen.getByRole("button", { name: "切换会话" }));
      expect(router.state.location.search).toBe("?conversation=conversation-2");
    },
  );

  it("消费选区后查询失败仍保留未保存状态和事件游标", async () => {
    api.events.mockResolvedValue({
      connected: true,
      dirty: true,
      events: [
        {
          id: 9,
          type: "selection",
          scope: "project",
          path: "draft.ts",
          startLine: 1,
          endLine: 1,
          content: "draft",
          unsaved: true,
        },
      ],
    });
    const { router, client } = renderRoutedWorkspace();
    await connectIDE();
    await screen.findByText("有未保存修改。");
    api.events.mockRejectedValue(new Error("断线"));
    await act(async () => {
      await client.invalidateQueries({ queryKey: ["project-ide-events"] });
    });
    expect(api.events).toHaveBeenLastCalledWith(
      { workspaceId: "workspace-1", conversationId: "conversation-1" },
      "embedded",
      9,
    );
    expect(api.command).not.toHaveBeenCalled();
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: "切换会话" }));
    await screen.findByRole("dialog", { name: "离开前确认代码已保存" });
    expect(router.state.location.search).toBe("?conversation=conversation-1");
  });

  it.each(["读取失败", "扩展断线"])(
    "已知未保存时%s不会清除保护，仍可显式离开",
    async (state) => {
      api.events.mockResolvedValue({
        connected: true,
        dirty: true,
        events: [],
      });
      const { router, client } = renderRoutedWorkspace();
      await connectIDE();
      await screen.findByText("有未保存修改。");
      if (state === "读取失败")
        api.events.mockRejectedValue(new Error("状态读取失败"));
      else
        api.events.mockResolvedValue({
          connected: false,
          dirty: true,
          events: [],
        });
      await act(async () => {
        await client.invalidateQueries({ queryKey: ["project-ide-events"] });
      });
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "切换会话" }));
      await screen.findByRole("dialog", { name: "离开前确认代码已保存" });
      await user.click(screen.getByRole("button", { name: "继续离开" }));
      expect(router.state.location.search).toBe("?conversation=conversation-2");
    },
  );

  it("外部窗口的未保存内容不阻止主会话离开，窗口继续保留", async () => {
    const popup = {
      closed: false,
      close: vi.fn(),
      location: { assign: vi.fn() },
      opener: null,
    };
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    api.open.mockResolvedValue({
        clientId: "outside",
        rootPath: "/workspace/demo",
        generation: 1,
        launchPath: "/ide/outside",
      });
    api.events.mockImplementation(async (_context, clientId) => ({
      connected: true,
      dirty: clientId === "outside",
      events: [],
    }));
    const { router } = renderRoutedWorkspace();
    expect(api.open).not.toHaveBeenCalled();
    const user = userEvent.setup();
    await user.click(
      screen.getByRole("button", { name: "在新窗口打开编辑器" }),
    );
    await waitFor(() =>
      expect(popup.location.assign).toHaveBeenCalledWith("/ide/outside"),
    );
    await user.click(screen.getByRole("button", { name: "切换会话" }));
    expect(router.state.location.search).toBe("?conversation=conversation-2");
    expect(popup.close).not.toHaveBeenCalled();
    expect(api.open).toHaveBeenCalledTimes(1);
  });

  it("默认代码页外窗启动失败可见且重试成功后清除错误", async () => {
    const popup = {
      closed: false,
      close: vi.fn(),
      location: { assign: vi.fn() },
      opener: null,
    };
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    api.open.mockRejectedValueOnce(new Error("外窗服务失败"));
    renderWorkspace();

    expect(await screen.findByTestId("session-files-project")).toBeTruthy();
    expect(api.open).not.toHaveBeenCalled();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "在新窗口打开编辑器" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByTestId("session-files-project")).toBeTruthy();
    expect(api.open).toHaveBeenCalledTimes(1);

    api.open.mockResolvedValueOnce({
      clientId: "outside-retry",
      rootPath: "/workspace/demo",
      generation: 1,
      launchPath: "/ide/outside-retry",
    });
    await user.click(screen.getByRole("button", { name: "在新窗口打开编辑器" }));
    await waitFor(() => expect(popup.location.assign).toHaveBeenCalledWith("/ide/outside-retry"));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(api.open).toHaveBeenCalledTimes(2);
  });

  it("外窗弹出被拦截时显示错误且不请求 IDE", async () => {
    vi.spyOn(window, "open").mockReturnValue(null);
    renderWorkspace();

    await userEvent.setup().click(screen.getByRole("button", { name: "在新窗口打开编辑器" }));

    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByTestId("session-files-project")).toBeTruthy();
    expect(api.open).not.toHaveBeenCalled();
  });

  it("两个外部编辑窗口各自消费相同事件编号的选区", async () => {
    const onReference = vi.fn();
    const firstWindow = {
      closed: false,
      close: vi.fn(),
      location: { assign: vi.fn() },
      opener: null,
    };
    const secondWindow = {
      closed: false,
      close: vi.fn(),
      location: { assign: vi.fn() },
      opener: null,
    };
    vi.spyOn(window, "open")
      .mockReturnValueOnce(firstWindow as unknown as Window)
      .mockReturnValueOnce(secondWindow as unknown as Window);
    api.status.mockResolvedValue({
      running: true,
      generation: 1,
      previewAvailable: false,
    });
    api.open
      .mockResolvedValueOnce({
        clientId: "outside-1",
        rootPath: "/workspace/demo",
        generation: 1,
        launchPath: "/ide/outside-1",
      })
      .mockResolvedValueOnce({
        clientId: "outside-2",
        rootPath: "/workspace/demo",
        generation: 1,
        launchPath: "/ide/outside-2",
      });
    api.events.mockImplementation(async (_context, clientId) => ({
      connected: true,
      dirty: false,
      events:
        clientId === "embedded"
          ? []
          : [
              {
                id: 1,
                type: "selection" as const,
                path: `${clientId}.ts`,
                startLine: 1,
                endLine: 1,
                content: "x",
                unsaved: false,
              },
            ],
    }));
    renderWorkspace(onReference);
    const user = userEvent.setup();
    await user.click(
      screen.getByRole("button", { name: "在新窗口打开编辑器" }),
    );
    await user.click(
      screen.getByRole("button", { name: "在新窗口打开编辑器" }),
    );
    await waitFor(() => expect(onReference).toHaveBeenCalledTimes(2));
    expect(firstWindow.location.assign).toHaveBeenCalledWith("/ide/outside-1");
    expect(secondWindow.location.assign).toHaveBeenCalledWith("/ide/outside-2");
  });

  it("关闭外部编辑窗口后停止该窗口的事件请求", async () => {
    vi.useFakeTimers();
    const popup = {
      closed: false,
      close: vi.fn(),
      location: { assign: vi.fn() },
      opener: null,
    };
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    api.status.mockResolvedValue({
      running: true,
      generation: 1,
      previewAvailable: false,
    });
    api.open.mockResolvedValue({
      clientId: "outside-1",
      rootPath: "/workspace/demo",
      generation: 1,
      launchPath: "/ide/outside-1",
    });
    api.events.mockResolvedValue({ connected: true, dirty: false, events: [] });
    api.status.mockReturnValue(new Promise(() => {}));
    renderWorkspace();
    fireEvent.click(screen.getByRole("button", { name: "在新窗口打开编辑器" }));
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(api.events).toHaveBeenCalledTimes(1);
    popup.closed = true;
    await act(async () => {
      vi.advanceTimersByTime(3_000);
      await Promise.resolve();
    });
    expect(api.events).toHaveBeenCalledTimes(1);
  });
});
