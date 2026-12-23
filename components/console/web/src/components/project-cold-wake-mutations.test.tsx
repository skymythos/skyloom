/** @vitest-environment jsdom */
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatProject, ChatProjectThread } from "../api/chat-projects";
import type { ChatConversation, DevelopmentEnvironment } from "../lib/types";
import { purgeLocalChatStore } from "../lib/local-chat-store/client";
import { ChatConversationRow } from "./chat-conversation-row";
import { ChatProjectNavigation } from "./chat-project-navigation";
import { SkybotArchivePage } from "../pages/skybot-archive-page";

function jsonResponse(data: unknown, status = 200, code = "ok", info = "") {
  return new Response(JSON.stringify({ code, info, data, ...(Array.isArray(data) ? { total: data.length } : {}) }), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function makeEnv(state: "stopped" | "starting" | "ready"): DevelopmentEnvironment {
  return {
    id: "env-wake-1",
    ownerId: "u-wake",
    name: "Personal Agent Sandbox",
    size: "small",
    imageTemplateId: "img-1",
    operatingSystem: "linux",
    cpuMillis: 2000,
    memoryMiB: 4096,
    storageGiB: 20,
    pvcName: "pvc-u-wake",
    storageClassName: "standard",
    status: state === "ready" ? "running" : state,
    desiredState: state === "stopped" ? "stopped" : "running",
    ready: state === "ready",
    generation: 1,
    idleTimeoutMinutes: 60,
    managedServices: state === "ready"
      ? [{
          id: "workspace-api",
          displayName: "Workspace API",
          port: 8081,
          protocol: "http",
          exposure: "internal",
          userVisible: true,
          health: { state: "healthy", checkedAt: new Date().toISOString() },
        }]
      : [],
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
    lastActivityAt: "2026-12-01T00:00:00Z",
    backupStatus: "none",
    legacyMigrationStatus: "none",
  };
}

type BackendState = {
  env: "stopped" | "starting" | "ready";
  startCalls: number;
  projects: ChatProject[];
  threads: ChatProjectThread[];
  conversations: ChatConversation[];
  idempotencyKeys: Record<string, string[]>;
  delayListOnFirstStartingPoll?: boolean;
  onStartHook?: () => void;
};

function installMockFetch(state: BackendState) {
  let startingPolls = 0;
  const fetchSpy = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const rawUrl = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const url = new URL(rawUrl, "http://localhost");
    const path = url.pathname;
    const method = (init?.method ?? "GET").toUpperCase();
    const headers = new Headers(init?.headers);
    const body = typeof init?.body === "string" && init.body ? JSON.parse(init.body) as Record<string, unknown> : {};
    const idem = headers.get("Idempotency-Key");
    if (idem) {
      state.idempotencyKeys[path] ??= [];
      state.idempotencyKeys[path].push(idem);
    }

    if (path === "/api/v1/development-environment/list") {
      if (state.env === "starting") {
        startingPolls += 1;
        if (startingPolls >= 2) {
          state.env = "ready";
        }
      }
      return jsonResponse([makeEnv(state.env)]);
    }
    if (path === "/api/v1/development-environment/start" && method === "POST") {
      state.startCalls += 1;
      state.env = "starting";
      startingPolls = 0;
      state.onStartHook?.();
      return jsonResponse(makeEnv("starting"));
    }
    if (path === "/api/v1/chat/projects") {
      return jsonResponse(state.projects);
    }
    if (path === "/api/v1/chat/project-threads") {
      const projectId = url.searchParams.get("projectId");
      return jsonResponse(state.threads.filter((th) => th.projectId === projectId));
    }
    if (path === "/api/v1/chat/conversation-list") {
      const archivedOnly = url.searchParams.get("archived") === "true";
      return jsonResponse(state.conversations.filter((c) => Boolean(c.archived) === archivedOnly));
    }
    if (path === "/api/v1/role-im-identity/status") {
      return jsonResponse({ bound: false });
    }
    if (path === "/api/v1/chat/project-repositories" || path === "/api/v1/chat/project-repository-clone-list") {
      return jsonResponse({ repositories: [], detachedRepositories: [], jobs: [] });
    }
    if (path === "/api/v1/git/connectors" || path === "/api/v1/user/git-credentials") {
      return jsonResponse([]);
    }

    // 所有写操作：非 ready 时真实模拟 Control Plane 返回 503 chat.agent_server_unavailable
    if (state.env !== "ready") {
      return jsonResponse(null, 503, "chat.agent_server_unavailable", "Agent 会话保存在你的云电脑中。请启动或恢复云电脑连接后重试。");
    }

    if (path === "/api/v1/chat/projects/update" && method === "POST") {
      const idx = state.projects.findIndex((p) => p.id === body.projectId);
      const current = state.projects[idx];
      const next: ChatProject = {
        ...current,
        name: String(body.name ?? current.name),
        instructions: String(body.instructions ?? current.instructions ?? ""),
        archived: Boolean(body.archived),
        revision: current.revision + 1,
      };
      state.projects[idx] = next;
      return jsonResponse(next);
    }
    if (path === "/api/v1/chat/projects/purge" && method === "POST") {
      state.projects = state.projects.filter((p) => p.id !== body.projectId);
      return jsonResponse({ projectId: body.projectId, purged: true });
    }
    if (path === "/api/v1/chat/projects/create" && method === "POST") {
      const created: ChatProject = {
        id: "proj-new",
        userId: "u-wake",
        workspaceId: String(body.workspaceId),
        name: String(body.name),
        rootPath: "/workspace/projects/proj-new",
        kind: "project",
        mainConversationId: "conv-new-main",
        instructions: "",
        revision: 1,
        archived: false,
        createdAt: "2026-12-01T00:00:00Z",
        updatedAt: "2026-12-01T00:00:00Z",
      };
      state.projects.push(created);
      return jsonResponse(created);
    }
    if (path === "/api/v1/chat/project-thread-archive" && method === "POST") {
      const idx = state.threads.findIndex((th) => th.id === body.conversationId);
      const next = { ...state.threads[idx], archived: Boolean(body.archived), revision: state.threads[idx].revision + 1 };
      state.threads[idx] = next;
      return jsonResponse(next);
    }
    if (path === "/api/v1/chat/conversation-rename" && method === "POST") {
      const idx = state.conversations.findIndex((c) => c.id === body.conversationId);
      if (idx >= 0) {
        const next = { ...state.conversations[idx], title: String(body.title) };
        state.conversations[idx] = next;
        return jsonResponse(next);
      }
      const thIdx = state.threads.findIndex((th) => th.id === body.conversationId);
      const nextConv: ChatConversation = {
        id: String(body.conversationId),
        userId: "u-wake",
        workspaceId: String(body.workspaceId),
        projectId: state.threads[thIdx]?.projectId,
        type: "agent_session",
        title: String(body.title),
        createdAt: "2026-12-01T00:00:00Z",
        updatedAt: "2026-12-01T00:00:00Z",
      };
      if (thIdx >= 0) {
        state.threads[thIdx] = { ...state.threads[thIdx], title: String(body.title) };
      }
      return jsonResponse(nextConv);
    }
    if (path === "/api/v1/chat/conversation-archive" && method === "POST") {
      const idx = state.conversations.findIndex((c) => c.id === body.conversationId);
      if (idx >= 0) {
        const next = { ...state.conversations[idx], archived: Boolean(body.archived) };
        state.conversations[idx] = next;
        return jsonResponse(next);
      }
      return jsonResponse(null, 404, "not_found", "missing conversation");
    }
    if (path === "/api/v1/chat/conversation-delete" && method === "POST") {
      state.conversations = state.conversations.filter((c) => c.id !== body.conversationId);
      return jsonResponse({ deleted: true });
    }

    return jsonResponse(null, 404, "not_found", `Unhandled mock fetch ${method} ${path}`);
  });
  vi.stubGlobal("fetch", fetchSpy);
  return fetchSpy;
}

function NavigationHarness() {
  const location = useLocation();
  const viewArchived = new URLSearchParams(location.search).get("view") === "archived";
  return (
    <>
      <ChatProjectNavigation
        workspaceId="ws-wake"
        userId="u-wake"
        en={false}
        search={location.search}
        cloudEnvironmentAvailable
      />
      {viewArchived && (
        <Routes>
          <Route path="/w/:workspaceId/chat" element={<SkybotArchivePage />} />
        </Routes>
      )}
      <div data-testid="location">{location.pathname}{location.search}</div>
    </>
  );
}

function renderWithRouter(ui: React.ReactElement, initialEntry = "/w/ws-wake/chat?mode=agent&project=proj-1&conversation=main-1") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["auth", "me"], { userId: "u-wake", username: "wake", displayName: "Wake" });
  client.setQueryData(["personal-development-environment"], [makeEnv("stopped")]);
  const view = render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry]}>
        {ui}
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { ...view, client };
}

beforeEach(async () => {
  window.localStorage.clear();
  await purgeLocalChatStore("u-wake");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("休眠态项目与会话写操作真实组合自动拉起", () => {
  it("侧栏冷态挂载零唤醒；归档与撤销归档自动拉起云电脑、同步环境缓存并保持同一幂等键", async () => {
    const user = userEvent.setup();
    const state: BackendState = {
      env: "stopped",
      startCalls: 0,
      projects: [{
        id: "proj-1",
        userId: "u-wake",
        workspaceId: "ws-wake",
        name: "LocalVerify-02516",
        rootPath: "/workspace/projects/localverify",
        kind: "project",
        mainConversationId: "main-1",
        instructions: "",
        revision: 4,
        archived: false,
        createdAt: "2026-12-01T00:00:00Z",
        updatedAt: "2026-12-01T00:00:00Z",
      }],
      threads: [],
      conversations: [],
      idempotencyKeys: {},
    };
    installMockFetch(state);
    const { client } = renderWithRouter(<NavigationHarness />);

    const projectLink = await screen.findByRole("link", { name: "LocalVerify-02516" });
    expect(projectLink).toBeTruthy();
    // 只读列表加载绝不能自动拉起云电脑
    expect(state.startCalls).toBe(0);

    await user.click(await screen.findByRole("button", { name: "更多操作: LocalVerify-02516" }));
    await user.click(screen.getByRole("menuitem", { name: "归档项目" }));
    const dialog = await screen.findByRole("alertdialog", { name: "归档项目“LocalVerify-02516”？" });
    await user.click(within(dialog).getByRole("button", { name: "归档项目" }));

    // 唤醒期间弹窗展示温和提示，随后自动完成归档并更新环境缓存
    expect(await screen.findByText(/正在后台无感唤醒个人云电脑/)).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull(), { timeout: 5_000 });
    expect(state.startCalls).toBe(1);
    expect(state.projects[0].archived).toBe(true);
    expect(state.idempotencyKeys["/api/v1/chat/projects/update"]).toHaveLength(2);
    expect(state.idempotencyKeys["/api/v1/chat/projects/update"][0]).toBe(
      state.idempotencyKeys["/api/v1/chat/projects/update"][1],
    );
    const cachedEnvs = client.getQueryData<DevelopmentEnvironment[]>(["personal-development-environment"]);
    expect(cachedEnvs?.[0]?.ready).toBe(true);

    // 再次进入休眠态，点击「撤销归档」同样自动拉起并恢复
    state.env = "stopped";
    state.idempotencyKeys["/api/v1/chat/projects/update"] = [];
    await user.click(await screen.findByRole("button", { name: "撤销归档：LocalVerify-02516" }));
    await waitFor(() => expect(screen.getByRole("link", { name: "LocalVerify-02516" })).toBeTruthy(), { timeout: 5_000 });
    expect(state.startCalls).toBe(2);
    expect(state.projects[0].archived).toBe(false);
    expect(state.idempotencyKeys["/api/v1/chat/projects/update"]).toHaveLength(2);
    expect(state.idempotencyKeys["/api/v1/chat/projects/update"][0]).toBe(
      state.idempotencyKeys["/api/v1/chat/projects/update"][1],
    );
  }, 15_000);

  it("已归档项目永久删除、新建项目、编辑项目设置与归档子讨论在休眠态均自动拉起并完成", async () => {
    const user = userEvent.setup();
    const state: BackendState = {
      env: "stopped",
      startCalls: 0,
      projects: [
        {
          id: "proj-active",
          userId: "u-wake",
          workspaceId: "ws-wake",
          name: "活跃项目",
          rootPath: "/workspace/projects/active",
          kind: "project",
          mainConversationId: "main-active",
          instructions: "",
          revision: 2,
          archived: false,
          createdAt: "2026-12-01T00:00:00Z",
          updatedAt: "2026-12-01T00:00:00Z",
        },
        {
          id: "proj-archived",
          userId: "u-wake",
          workspaceId: "ws-wake",
          name: "待清理项目",
          rootPath: "/workspace/projects/archived",
          kind: "project",
          mainConversationId: "main-archived",
          instructions: "",
          revision: 5,
          archived: true,
          createdAt: "2026-12-01T00:00:00Z",
          updatedAt: "2026-12-01T00:00:00Z",
        },
      ],
      threads: [{
        id: "th-1",
        workspaceId: "ws-wake",
        projectId: "proj-active",
        parentConversationId: "main-active",
        kind: "discussion",
        source: "user",
        name: "子讨论",
        title: "休眠子讨论",
        state: "active",
        archived: false,
        activeTurnCount: 0,
        repositories: [],
        revision: 1,
        createdAt: "2026-12-01T00:00:00Z",
        updatedAt: "2026-12-01T00:00:00Z",
      } as unknown as ChatProjectThread],
      conversations: [],
      idempotencyKeys: {},
    };
    installMockFetch(state);
    renderWithRouter(<NavigationHarness />, "/w/ws-wake/chat?mode=agent&project=proj-active&conversation=main-active");

    await screen.findByRole("link", { name: "活跃项目" });
    await screen.findByRole("link", { name: "休眠子讨论" });
    expect(state.startCalls).toBe(0);

    // 1. 归档子讨论自动拉起
    await user.click(await screen.findByRole("button", { name: "更多操作: 休眠子讨论" }));
    await user.click(screen.getByRole("menuitem", { name: "归档" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: "休眠子讨论" })).toBeNull(), { timeout: 5_000 });
    expect(state.startCalls).toBe(1);
    expect(state.threads[0].archived).toBe(true);

    // 2. 编辑项目设置自动拉起
    state.env = "stopped";
    await user.click(screen.getByRole("button", { name: "更多操作: 活跃项目" }));
    await user.click(screen.getByRole("menuitem", { name: "项目设置" }));
    const settingsDialog = await screen.findByRole("dialog", { name: /活跃项目/ });
    const nameInput = within(settingsDialog).getByLabelText("名称");
    await user.clear(nameInput);
    await user.type(nameInput, "活跃项目已更新");
    await user.click(within(settingsDialog).getByRole("button", { name: "保存设置" }));
    await screen.findByRole("dialog", { name: /活跃项目已更新/ });
    await user.click(within(screen.getByRole("dialog", { name: /活跃项目已更新/ })).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.getByRole("link", { name: "活跃项目已更新" })).toBeTruthy(), { timeout: 5_000 });
    expect(state.startCalls).toBe(2);

    // 3. 新建项目自动拉起
    state.env = "stopped";
    await user.click(screen.getByRole("button", { name: "新建项目" }));
    const createDialog = await screen.findByRole("dialog", { name: "新建项目" });
    await user.type(within(createDialog).getByRole("textbox", { name: "项目名称" }), "冷态新项目");
    await user.click(within(createDialog).getByRole("button", { name: "创建项目" }));
    await waitFor(() => expect(screen.getByRole("link", { name: "冷态新项目" })).toBeTruthy(), { timeout: 5_000 });
    expect(state.startCalls).toBe(3);

    // 4. 在统一归档页面无二次确认彻底删除已归档项目，自动拉起并持原幂等键完成
    state.env = "stopped";
    await user.click(screen.getByRole("button", { name: "已归档" }));
    await screen.findByRole("button", { name: "彻底删除：待清理项目" });
    await user.click(screen.getByRole("button", { name: "彻底删除：待清理项目" }));
    await waitFor(() => expect(state.projects.some((p) => p.id === "proj-archived")).toBe(false), { timeout: 5_000 });
    expect(state.startCalls).toBe(4);
    const purgeKeys = state.idempotencyKeys["/api/v1/chat/projects/purge"] ?? [];
    expect(purgeKeys).toHaveLength(2);
    expect(purgeKeys[0]).toBeTruthy();
    expect(purgeKeys[1]).toBe(purgeKeys[0]);
  }, 20_000);

  it("Quick Chat 重命名与归档在休眠态自动拉起并完成", async () => {
    const user = userEvent.setup();
    const conv: ChatConversation = {
      id: "quick-1",
      userId: "u-wake",
      workspaceId: "ws-wake",
      type: "agent_session",
      title: "旧快速会话",
      createdAt: "2026-12-01T00:00:00Z",
      updatedAt: "2026-12-01T00:00:00Z",
    };
    const state: BackendState = {
      env: "stopped",
      startCalls: 0,
      projects: [],
      threads: [],
      conversations: [conv],
      idempotencyKeys: {},
    };
    installMockFetch(state);
    renderWithRouter(<ChatConversationRow conversation={conv} en={false} mode="agent" />);

    await user.click(screen.getByRole("button", { name: "更多操作：旧快速会话" }));
    await user.click(screen.getByRole("menuitem", { name: "重命名" }));
    const renameDialog = await screen.findByRole("dialog", { name: "重命名会话" });
    const input = within(renameDialog).getByLabelText("会话名称");
    await user.clear(input);
    await user.type(input, "唤醒后重命名");
    await user.click(within(renameDialog).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull(), { timeout: 5_000 });
    expect(state.startCalls).toBe(1);
    expect(state.conversations[0].title).toBe("唤醒后重命名");

    // 再次进入休眠态，归档 Quick Chat 自动拉起并完成
    state.env = "stopped";
    await user.click(screen.getByRole("button", { name: "更多操作：旧快速会话" }));
    await user.click(screen.getByRole("menuitem", { name: "归档会话" }));
    await waitFor(() => expect(state.conversations[0].archived).toBe(true), { timeout: 5_000 });
    expect(state.startCalls).toBe(2);
  }, 15_000);
});
