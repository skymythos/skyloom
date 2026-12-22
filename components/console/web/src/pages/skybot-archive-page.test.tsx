/** @vitest-environment jsdom */
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatProject } from "../api/chat-projects";
import type { ChatConversation } from "../lib/types";
import { ChatProjectNavigation } from "../components/chat-project-navigation";
import { WorkspaceChatPage } from "./workspace-chat-page";
import { purgeLocalChatStore } from "../lib/local-chat-store/client";

vi.mock("../api/chat-projects", () => ({
  listChatProjects: vi.fn(),
  listChatProjectThreads: vi.fn(),
  createChatProject: vi.fn(),
  updateChatProject: vi.fn(),
  purgeChatProject: vi.fn(),
  bindChatProjectMain: vi.fn(),
  listChatProjectMemories: vi.fn(),
  upsertChatProjectMemory: vi.fn(),
  deleteChatProjectMemory: vi.fn(),
  listChatProjectMemoryHistory: vi.fn(),
  restoreChatProjectMemory: vi.fn(),
}));
vi.mock("../api/chat-conversation-archive", async () => {
  const actual = await vi.importActual<typeof import("../api/chat-conversation-archive")>("../api/chat-conversation-archive");
  return {
    ...actual,
    archiveQuickChatConversation: vi.fn(),
    listArchivedQuickChats: vi.fn(),
  };
});
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn(),
  listChatConversations: vi.fn(),
  deleteChatConversation: vi.fn(),
  renameChatConversation: vi.fn(),
  listGitConnectors: vi.fn(),
  getUserGitCredentials: vi.fn(),
  listGitRepositories: vi.fn(),
  getRoleIMIdentityStatus: vi.fn(),
  listWorkspaceConnectorDefinitions: vi.fn(),
  prepareChatConversation: vi.fn(),
  getChatConversation: vi.fn(),
  listDevelopmentEnvironments: vi.fn(),
}));
vi.mock("../api/chat-project-repositories", () => ({
  listProjectRepositories: vi.fn(),
  listProjectRepositoryClones: vi.fn(),
  startProjectRepositoryClone: vi.fn(),
}));

import * as projectApi from "../api/chat-projects";
import * as archiveApi from "../api/chat-conversation-archive";
import * as httpApi from "../lib/http-api";

type HarnessState = {
  projects: Array<ChatProject & { purgeState?: "purging" | "failed"; purgeError?: string }>;
  conversations: ChatConversation[];
};

function makeConversation(overrides: Partial<ChatConversation>): ChatConversation {
  return {
    id: "qc-default",
    userId: "u-1",
    workspaceId: "w-1",
    type: "agent_session",
    title: "你知道这个仓库是做什么的吗？",
    archived: false,
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-02T10:00:00Z",
    ...overrides,
  };
}

function makeProject(overrides: Partial<ChatProject & { purgeState?: "purging" | "failed" }>): ChatProject & { purgeState?: "purging" | "failed" } {
  return {
    id: "proj-default",
    userId: "u-1",
    workspaceId: "w-1",
    name: "LocalVerify-67654",
    mainConversationId: "main-default",
    rootPath: "/workspace/projects/local-verify-67654",
    instructions: "",
    revision: 3,
    archived: true,
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-02T08:00:00Z",
    ...overrides,
  };
}

function ChatShellHarness() {
  const location = useLocation();
  return (
    <div className="flex">
      <ChatProjectNavigation workspaceId="w-1" userId="u-1" en={false} search={location.search} cloudEnvironmentAvailable />
      <Routes>
        <Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} />
      </Routes>
      <output data-testid="location">{location.pathname}{location.search}</output>
    </div>
  );
}

function installStatefulMocks(state: HarnessState) {
  vi.mocked(httpApi.getCurrentIdentity).mockResolvedValue({ userId: "u-1", username: "u1", displayName: "User One" } as never);
  vi.mocked(httpApi.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(projectApi.listChatProjects).mockImplementation(async () => ({
    items: state.projects.map((p) => ({ ...p })),
    total: state.projects.length,
  }));
  vi.mocked(projectApi.listChatProjectThreads).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(httpApi.listChatConversations).mockImplementation(async () =>
    state.conversations.filter((c) => !c.archived).map((c) => ({ ...c })),
  );
  vi.mocked(archiveApi.listArchivedQuickChats).mockImplementation(async () => {
    const items = state.conversations.filter((c) => c.archived).map((c) => ({ ...c }));
    return { items, total: items.length };
  });
  vi.mocked(archiveApi.archiveQuickChatConversation).mockImplementation(async ({ conversationId, archived }) => {
    const idx = state.conversations.findIndex((c) => c.id === conversationId);
    const updated = { ...state.conversations[idx], archived };
    state.conversations[idx] = updated;
    return updated;
  });
  vi.mocked(projectApi.updateChatProject).mockImplementation(async (req) => {
    const idx = state.projects.findIndex((p) => p.id === req.projectId);
    const updated = { ...state.projects[idx], archived: Boolean(req.archived), revision: req.expectedRevision + 1 };
    state.projects[idx] = updated;
    return updated;
  });
  vi.mocked(httpApi.deleteChatConversation).mockImplementation(async (_ws, id) => {
    state.conversations = state.conversations.filter((c) => c.id !== id);
    return { deleted: true };
  });
  vi.mocked(projectApi.purgeChatProject).mockImplementation(async (req) => {
    state.projects = state.projects.filter((p) => p.id !== req.projectId);
    return { projectId: req.projectId, purged: true };
  });
}

function renderArchiveFlow(state: HarnessState, initialEntry = "/w/w-1/chat?mode=agent&new=1") {
  installStatefulMocks(state);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <ChatShellHarness />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { client, user: userEvent.setup() };
}

afterEach(async () => {
  cleanup();
  vi.clearAllMocks();
  await purgeLocalChatStore("u-1");
});

beforeEach(() => {
  window.localStorage.clear();
});

describe("SkyBot 统一已归档主画布工作台 (方案 A)", () => {
  it("从侧栏归档 Quick Chat，点底部统一入口进入方案 A，查看同名摘要并二次确认单删/清空", async () => {
    const state: HarnessState = {
      conversations: [
        makeConversation({ id: "qc-live", title: "活跃会话", archived: false, lastMessagePreview: "刚发的消息" }),
        makeConversation({
          id: "qc-same-1",
          title: "你知道这个仓库是做什么的吗？",
          archived: true,
          lastMessagePreview: "SkyBot：这是一个融合 Console 前端与 Go 控制面的仓库。",
          updatedAt: "2026-12-02T11:00:00Z",
        }),
        makeConversation({
          id: "qc-same-2",
          title: "你知道这个仓库是做什么的吗？",
          archived: true,
          lastMessagePreview: "SkyBot：该仓库仅包含 README.md 空模板。",
          updatedAt: "2026-12-02T10:30:00Z",
        }),
      ],
      projects: [
        makeProject({ id: "proj-arch-1", name: "LocalVerify-67654", archived: true }),
      ],
    };

    const { user } = renderArchiveFlow(state, "/w/w-1/chat?mode=agent&conversation=qc-live");

    // 1. 侧栏活跃会话点击“归档会话”
    await screen.findByRole("link", { name: "活跃会话" });
    await user.click(screen.getByRole("button", { name: "更多操作：活跃会话" }));
    await user.click(screen.getByRole("menuitem", { name: "归档会话" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: "活跃会话" })).toBeNull());

    // 2. 点击侧栏底部统一“已归档”按钮，合并角标为 4（3 Quick Chat + 1 Project）
    const entry = screen.getByRole("button", { name: "已归档" });
    await waitFor(() => expect(entry.textContent).toContain("4"));
    await user.click(entry);
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/w-1/chat?mode=agent&view=archived"));

    // 3. 方案 A 主画布：无右侧预览栏，同名会话通过最近消息摘要清晰区分
    expect(screen.getByRole("heading", { name: "已归档" })).toBeTruthy();
    expect(screen.getByText("SkyBot：这是一个融合 Console 前端与 Go 控制面的仓库。")).toBeTruthy();
    expect(screen.getByText("SkyBot：该仓库仅包含 README.md 空模板。")).toBeTruthy();
    expect(screen.getByText("/workspace/projects/local-verify-67654")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();

    // 4. 切换 Tab 与搜索栏测试 + 二次确认删除项目（取消不删除，确认才删除）
    await user.click(screen.getByRole("tab", { name: "Projects (1)" }));
    expect(screen.queryByText("活跃会话")).toBeNull();
    const deleteProjectBtn = screen.getByRole("button", { name: "彻底删除：LocalVerify-67654" });
    await user.click(deleteProjectBtn);
    let confirmDialog = await screen.findByRole("dialog");
    expect(within(confirmDialog).getByText(/LocalVerify-67654/)).toBeTruthy();
    expect(projectApi.purgeChatProject).toHaveBeenCalledTimes(0);
    await user.click(within(confirmDialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(projectApi.purgeChatProject).toHaveBeenCalledTimes(0);
    expect(screen.getByText("LocalVerify-67654")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "彻底删除：LocalVerify-67654" }));
    confirmDialog = await screen.findByRole("dialog");
    await user.click(within(confirmDialog).getByRole("button", { name: "确认彻底删除" }));
    await waitFor(() => expect(projectApi.purgeChatProject).toHaveBeenCalledTimes(1));
    await screen.findByText("暂无已归档内容");

    // 5. 切回 Quick Chat Tab 并执行“清空 Quick Chat (3)”——弹窗确认后清空
    await user.click(screen.getByRole("tab", { name: "Quick Chat (3)" }));
    const clearQuickBtn = await screen.findByRole("button", { name: "清空 Quick Chat (3)" });
    await user.click(clearQuickBtn);
    confirmDialog = await screen.findByRole("dialog");
    expect(within(confirmDialog).getByText(/3 项/)).toBeTruthy();
    expect(httpApi.deleteChatConversation).toHaveBeenCalledTimes(0);
    await user.click(within(confirmDialog).getByRole("button", { name: "确认彻底删除" }));
    await waitFor(() => expect(httpApi.deleteChatConversation).toHaveBeenCalledTimes(3));
    await screen.findByText("暂无已归档内容");
  });

  it("支持 Shift 区间连选、切换 Tab 清空选择、批量恢复回侧栏以及部分删除失败保留勾选", async () => {
    const state: HarnessState = {
      conversations: [
        makeConversation({ id: "qc-1", title: "会话 A", archived: true, lastMessagePreview: "摘要 A", updatedAt: "2026-12-02T12:00:00Z" }),
        makeConversation({ id: "qc-2", title: "会话 B", archived: true, lastMessagePreview: "摘要 B", updatedAt: "2026-12-02T11:00:00Z" }),
        makeConversation({ id: "qc-3", title: "会话 C", archived: true, lastMessagePreview: "", updatedAt: "2026-12-02T10:00:00Z" }),
      ],
      projects: [
        makeProject({ id: "proj-purging", name: "清理中项目", archived: true, purgeState: "purging", updatedAt: "2026-12-02T09:00:00Z" }),
      ],
    };

    const { user } = renderArchiveFlow(state, "/w/w-1/chat?mode=agent&view=archived");
    await screen.findByText("会话 A");
    expect(screen.getByText("暂无消息摘要")).toBeTruthy();

    // 1. Shift+点击 从 会话 A 连选到 会话 C
    await user.click(screen.getByRole("checkbox", { name: "选择 会话 A" }));
    await user.keyboard("{Shift>}");
    await user.click(screen.getByRole("checkbox", { name: "选择 会话 C" }));
    await user.keyboard("{/Shift}");
    expect(screen.getByText("已选 3 项")).toBeTruthy();

    // 2. 切换 Tab 自动清空选中态
    await user.click(screen.getByRole("tab", { name: "Quick Chat (3)" }));
    expect(screen.queryByText("已选 3 项")).toBeNull();

    // 3. 批量恢复 2 项回到侧栏 Quick Chat
    await user.click(screen.getByRole("checkbox", { name: "选择 会话 A" }));
    await user.click(screen.getByRole("checkbox", { name: "选择 会话 B" }));
    await user.click(screen.getByRole("button", { name: "批量恢复 (2)" }));
    await waitFor(() => expect(archiveApi.archiveQuickChatConversation).toHaveBeenCalledTimes(2));
    await screen.findByRole("link", { name: "会话 A" });
    await screen.findByRole("link", { name: "会话 B" });

    // 4. 全部 Tab 中 清理中项目 禁用恢复，且部分删除失败保留失败项勾选并提示 role="alert"
    await user.click(screen.getByRole("tab", { name: "全部 (2)" }));
    const restorePurging = screen.getByRole("button", { name: "恢复：清理中项目" }) as HTMLButtonElement;
    expect(restorePurging.disabled).toBe(true);

    vi.mocked(projectApi.purgeChatProject).mockRejectedValueOnce(new Error("容器删除中"));
    await user.click(screen.getByRole("checkbox", { name: "全选" }));
    await user.click(screen.getByRole("button", { name: "彻底删除 (2)" }));
    const batchDialog = await screen.findByRole("dialog");
    await user.click(within(batchDialog).getByRole("button", { name: "确认彻底删除" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("已完成 1 项，1 项删除失败并已保留勾选");
    expect(screen.getByText("已选 1 项")).toBeTruthy();
    expect(screen.getByText("清理中项目")).toBeTruthy();
  });

  it("返回当前会话链接优先回到来源聊天路由", async () => {
    const state: HarnessState = {
      conversations: [makeConversation({ id: "qc-live", title: "原会话", archived: false })],
      projects: [],
    };
    const { user } = renderArchiveFlow(state, "/w/w-1/chat?mode=agent&conversation=qc-live");
    await screen.findByRole("link", { name: "原会话" });
    await user.click(screen.getByRole("button", { name: "已归档" }));
    const back = await screen.findByRole("link", { name: "返回当前会话" });
    expect(back.getAttribute("href")).toBe("/w/w-1/chat?mode=agent&conversation=qc-live");
  });
});
