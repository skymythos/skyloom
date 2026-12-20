// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { WorkspaceChatDraftProvider } from "../components/workspace-chat-draft-provider";
import * as lcApi from "../lib/local-connector-api";
import { purgeLocalChatStore } from "../lib/local-chat-store/client";
import type { DevelopmentEnvironment } from "../lib/types";
import { WorkspaceChatPage } from "./workspace-chat-page";

vi.mock("../components/sandbox-terminal", () => ({
  SandboxTerminal: () => null,
}));
vi.mock("../api/generated/skybot-personal-runner/skybot-personal-runner", async (original) => ({
  ...await original<typeof import("../api/generated/skybot-personal-runner/skybot-personal-runner")>(),
  skybotPersonalRunnerStatus: vi.fn().mockResolvedValue({
    code: "ok", info: "", data: { enabled: false, paired: false, online: false, connected: false, pending: false, models: [] },
  }),
}));
vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof import("../lib/local-connector-api")>()),
  getLocalConnectorStatus: vi.fn(),
}));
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
  getRoleIMIdentityStatus: vi.fn(),
  readNativeConfiguration: vi.fn(),
  listChatModels: vi.fn(),
  listAgentRuntimeCatalog: vi.fn(),
  getUserGitCredentials: vi.fn(),
  listGitConnectors: vi.fn(),
  listWorkspaceConnectorDefinitions: vi.fn(),
  listGitRepositories: vi.fn(),
  listDevelopmentEnvironments: vi.fn(),
  listWorkspaceResourceStates: vi.fn(),
  listTasks: vi.fn(),
  listServerlessFunctions: vi.fn(),
  listCapabilities: vi.fn(),
  listMarketplaceAssets: vi.fn(),
  listChatConversations: vi.fn(),
  getChatConversation: vi.fn(),
  prepareChatConversation: vi.fn(),
  getChatEventHistory: vi.fn(),
  getChatActionModeSettings: vi.fn(),
  cancelChatTurn: vi.fn(),
  controlChatQueue: vi.fn(),
  listChatSessionFiles: vi.fn(),
  readChatSessionFile: vi.fn(),
  listSessionRepositories: vi.fn(),
  listChatSessionRepositoryClones: vi.fn(),
  getRoleAgentState: vi.fn(),
  listChatQuestions: vi.fn(),
  listTaskQuestions: vi.fn(),
  subscribeToChat: vi.fn(() => () => {}),
}));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { get: vi.fn() }, listEmployeeCandidates: vi.fn() }));
vi.mock("../lib/session-file-commands", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/session-file-commands")>()),
  editSessionWorkspaceFile: vi.fn().mockResolvedValue({ path: "note.txt", phase: "completed", revision: "r1", requestId: "req-1", resourceId: "res-1", updatedAt: 1 }),
}));
vi.mock("../api/chat-project-repositories", () => ({
  listProjectRepositories: vi.fn(),
  listProjectRepositoryClones: vi.fn(),
}));
vi.mock("../api/chat-conversation-preparation", () => ({
  getChatConversationPreparation: vi.fn(),
}));
vi.mock("../api/composer-prediction", () => ({
  predictComposer: vi.fn(),
}));
vi.mock("../api/chat-projects", () => ({
  listChatProjects: vi.fn(),
  listChatProjectThreads: vi.fn(),
  listChatProjectDispatches: vi.fn(),
}));
vi.mock("../api/collaboration-runs", async (original) => ({
  ...(await original<typeof import("../api/collaboration-runs")>()),
  listCollaborationRuns: vi.fn().mockResolvedValue([]),
}));

const rpc = await import("../lib/http-api");
const projectAPI = await import("../api/chat-projects");
const preparationApi = await import("../api/chat-conversation-preparation");
const predictionAPI = await import("../api/composer-prediction");
const repositoryAPI = await import("../api/chat-project-repositories");
const { listEmployeeCandidates } = await import("../lib/colleague-api");

function makeEnvironment(tier: "companion" | "workstation"): DevelopmentEnvironment {
  return {
    id: `dev-${tier}`,
    ownerId: "member",
    name: "my-cloud",
    size: tier === "companion" ? "companion-slim" : "standard",
    tier,
    imageTemplateId: "ubuntu-24.04",
    operatingSystem: "linux",
    cpuMillis: tier === "companion" ? 1000 : 2000,
    memoryMiB: tier === "companion" ? 2048 : 4096,
    storageGiB: tier === "companion" ? 10 : 50,
    pvcName: "pvc-member",
    storageClassName: "local-path",
    status: "running",
    desiredState: "running",
    ready: true,
    generation: 2,
    managedServices: [{
      id: "workspace-api",
      displayName: "会话服务",
      port: 8080,
      protocol: "http",
      exposure: "internal",
      userVisible: true,
      health: { state: "healthy", checkedAt: new Date().toISOString() },
    }],
    createdAt: "2026-11-01T00:00:00Z",
    updatedAt: "2026-11-01T00:00:00Z",
    idleTimeoutMinutes: tier === "companion" ? 30 : 60,
    lastActivityAt: "2026-11-01T00:00:00Z",
    backupStatus: "ready",
    legacyMigrationStatus: "not_applicable",
  };
}

function renderChat(url: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <ConsolePreferencesProvider>
        <MemoryRouter initialEntries={[url]}>
          <WorkspaceChatDraftProvider>
            <Routes>
              <Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} />
            </Routes>
          </WorkspaceChatDraftProvider>
        </MemoryRouter>
      </ConsolePreferencesProvider>
    </QueryClientProvider>,
  );
}

beforeEach(async () => {
  await purgeLocalChatStore("member");
  vi.mocked(predictionAPI.predictComposer).mockResolvedValue({ turnId: "", revision: 0, text: "" });
  vi.mocked(rpc.getRoleIMIdentityStatus).mockResolvedValue({ bound: false });
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
    state: "ready",
    resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }],
  });
  vi.mocked(listEmployeeCandidates).mockResolvedValue([]);
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({
    userId: "member",
    displayName: "Alex Chen",
    isAdmin: false,
    workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_member" }],
  });
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(projectAPI.listChatProjectDispatches).mockResolvedValue([]);
  vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(repositoryAPI.listProjectRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(rpc.listChatConversations).mockResolvedValue([]);
  vi.mocked(rpc.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(rpc.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(rpc.listChatModels).mockResolvedValue({
    models: [{ modelRef: { gatewayId: "gateway", model: "model-a" }, displayName: "gpt-5.3-codex" }],
    defaultModelRef: { gatewayId: "gateway", model: "model-a" },
  });
  vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue([{
    runtimeId: "pi",
    requiresTokenCapacities: true,
    displayName: "Pi",
    adapterPackage: "pi-acp",
    adapterVersion: "1",
    acpProtocolVersion: 1,
    agentName: "Pi",
    agentVersion: "0.84.2",
    modelProtocols: ["openai-responses"],
    workModes: [{ id: "default", name: "默认模式" }, { id: "plan", name: "规划模式" }],
  }]);
  vi.mocked(rpc.readNativeConfiguration).mockResolvedValue({
    runtimes: [],
    availableModels: { models: [{ modelRef: { gatewayId: "gateway", model: "model-a" }, displayName: "gpt-5.3-codex" }] },
    runtimeConfigurations: [],
  });
  vi.mocked(rpc.getChatActionModeSettings).mockResolvedValue({
    userDefault: { mode: "automatic", revision: 1 },
    workspaceMaximum: { mode: "automatic", revision: 1 },
    requestedMode: "automatic",
    effectiveMode: "automatic",
    limitedByWorkspace: false,
    policyRevision: "agent-action-policy.v1",
  });
  vi.mocked(rpc.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(rpc.listGitConnectors).mockResolvedValue([]);
  vi.mocked(rpc.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
  vi.mocked(rpc.listGitRepositories).mockResolvedValue([]);
  vi.mocked(rpc.listWorkspaceResourceStates).mockResolvedValue([]);
  vi.mocked(rpc.listTasks).mockResolvedValue([]);
  vi.mocked(rpc.listServerlessFunctions).mockResolvedValue([]);
  vi.mocked(rpc.listCapabilities).mockResolvedValue([]);
  vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(rpc.listChatSessionFiles).mockResolvedValue({ files: [] });
  vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [], sessions: [], events: [] });
  vi.mocked(rpc.listChatQuestions).mockResolvedValue([]);
  vi.mocked(rpc.listTaskQuestions).mockResolvedValue([]);
  vi.mocked(rpc.getChatEventHistory).mockResolvedValue({ events: [], turns: [], nextCursor: 0 } as never);
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "ok", info: "", data: [] }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  })));
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("WorkspaceChatPage Composer 外置底盘与双形态布局", () => {
  it("轻量云电脑新建会话将范围/仓库外置左上、环境/本机目录外置左下，卡片内零重复权限文本", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([makeEnvironment("companion")]);
    vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
      state: "online",
      environmentTier: "companion",
      paired: true,
      online: true,
      deviceId: "dev-mac",
      deviceName: "MacBook-Pro",
      revision: 1,
      dispatchedDirectories: [],
    });

    const view = renderChat("/w/ws-1/chat?mode=agent&new=1");
    await screen.findByRole("button", { name: "MacBook-Pro · 选择本机目录" });
    const envButton = screen.getByRole("button", { name: "轻量云电脑 · 1C2G" });
    const projectTrigger = await screen.findByRole("combobox", { name: "选择项目" });

    const scopeBar = view.container.querySelector('[data-slot="composer-scope-bar"]')!;
    const footerLeading = view.container.querySelector('[data-slot="composer-footer-leading"]')!;
    const composerForm = view.container.querySelector('[data-slot="conversation-composer"]')!;

    expect(scopeBar).toBeTruthy();
    expect(footerLeading).toBeTruthy();
    expect(scopeBar.contains(projectTrigger)).toBe(true);
    expect(screen.queryByRole("button", { name: "关联代码仓库" })).toBeNull();
    expect(screen.queryByText("本机授权目录")).toBeNull();
    expect(composerForm.contains(scopeBar)).toBe(false);
    expect(footerLeading.contains(envButton)).toBe(true);
    expect(composerForm.contains(footerLeading)).toBe(false);
    expect(screen.queryByText(/全自动（工程内变更直写直跑/)).toBeNull();
  });

  it("轻量云电脑已有会话隐藏项目选择器与顶栏目录重复，外置底部紧凑展示已下发目录", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([makeEnvironment("companion")]);
    vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
      state: "online",
      environmentTier: "companion",
      paired: true,
      online: true,
      deviceId: "dev-mac",
      deviceName: "MacBook-Pro",
      revision: 2,
      dispatchedDirectories: [{ id: "d1", path: "/Users/alice/Github/fusion-harness", label: "fusion-harness", branch: "main" }],
    });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "conv-1", userId: "member", workspaceId: "ws-1", type: "agent_session", runtimeId: "pi", title: "排查布局", createdAt: "", updatedAt: "" },
      messages: [{ id: "m1", conversationId: "conv-1", role: "user", text: "检查底部横线", createdAt: "2026-11-25T12:00:00Z" }],
    });

    const view = renderChat("/w/ws-1/chat?mode=agent&conversation=conv-1");
    const compactDirBtn = await screen.findByRole("button", { name: /fusion-harness\s*·\s*main/ });
    expect(compactDirBtn.getAttribute("title")).toContain("~/Github/fusion-harness");
    expect(screen.queryByRole("combobox", { name: "选择项目" })).toBeNull();
    expect(screen.queryByRole("button", { name: "关联代码仓库" })).toBeNull();
    expect(view.container.querySelector('[data-slot="composer-scope-bar"]')).toBeNull();

    const composerForm = view.container.querySelector('[data-slot="conversation-composer"]')!;
    const footerLeading = view.container.querySelector('[data-slot="composer-footer-leading"]')!;

    expect(footerLeading.contains(screen.getByRole("button", { name: "轻量云电脑 · 1C2G" }))).toBe(true);
    expect(footerLeading.contains(compactDirBtn)).toBe(true);
    expect(composerForm.contains(footerLeading)).toBe(false);
  });

  it("完全体云电脑在外置左下角仅展示云端工作站且不请求或渲染本机目录", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([makeEnvironment("workstation")]);
    const view = renderChat("/w/ws-1/chat?mode=agent&new=1");
    await waitFor(() => expect(screen.getByRole("button", { name: "云端工作站 · 2C4G" })).toBeTruthy());
    const footerLeading = view.container.querySelector('[data-slot="composer-footer-leading"]')!;
    expect(footerLeading.contains(screen.getByRole("button", { name: "云端工作站 · 2C4G" }))).toBe(true);
    expect(screen.queryByRole("button", { name: /选择本机目录|配对本机目录|恢复连接/ })).toBeNull();
    expect(lcApi.getLocalConnectorStatus).not.toHaveBeenCalled();
  });

  it("仅准备但未发消息（0 轮）的会话不锁定 Agent CLI，可继续切换后发送首轮", async () => {
    const runtimes = [
      {
        runtimeId: "pi",
        requiresTokenCapacities: true,
        displayName: "Pi",
        adapterPackage: "pi-acp",
        adapterVersion: "1",
        acpProtocolVersion: 1,
        agentName: "Pi",
        agentVersion: "0.84.2",
        modelProtocols: ["openai-responses"] as const,
        workModes: [{ id: "default", name: "默认模式" }],
      },
      {
        runtimeId: "codex",
        requiresTokenCapacities: false,
        displayName: "Codex",
        adapterPackage: "codex-acp",
        adapterVersion: "1",
        acpProtocolVersion: 1,
        agentName: "Codex",
        agentVersion: "1.0.0",
        modelProtocols: ["openai-responses"] as const,
        workModes: [{ id: "default", name: "默认模式" }],
      },
    ];
    vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue(runtimes as never);
    vi.mocked(rpc.readNativeConfiguration).mockResolvedValue({
      runtimes: runtimes as never,
      availableModels: { models: [{ modelRef: { gatewayId: "gateway", model: "model-a" }, displayName: "gpt-5.3-codex" }] },
      runtimeConfigurations: [],
    });
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([makeEnvironment("workstation")]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "conv-0-turns", userId: "member", workspaceId: "ws-1", type: "agent_session", runtimeId: "pi", title: "新会话", createdAt: "", updatedAt: "" },
      messages: [],
      turns: [],
    });

    renderChat("/w/ws-1/chat?mode=agent&conversation=conv-0-turns");
    const picker = await screen.findByRole("button", { name: "模型设置" });
    expect(picker.textContent).toContain("Pi");

    const user = userEvent.setup();
    await user.click(picker);
    const codexBtn = await screen.findByRole("button", { name: "Codex" });
    expect(codexBtn).toHaveProperty("disabled", false);
    await user.click(codexBtn);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Codex"));
  });

  it("停止轮次接口返回异常时自动恢复此前未暂停的消息队列", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([makeEnvironment("workstation")]);
    const runningTurn = {
      id: "turn-1",
      conversationId: "conv-stop",
      workspaceId: "ws-1",
      userId: "member",
      messageId: "m1",
      status: "running" as const,
      personalMemorySnapshotId: "snap-1",
      personalMemorySnapshotSha256: "a".repeat(64),
      requestSha256: "b".repeat(64),
      revision: 1,
      nextEventSequence: 2,
      createdAt: "",
      updatedAt: "",
    };
    const runningDetail = {
      conversation: { id: "conv-stop", userId: "member", workspaceId: "ws-1", type: "agent_session" as const, runtimeId: "pi", title: "运行中会话", createdAt: "", updatedAt: "" },
      messages: [{ id: "m1", conversationId: "conv-stop", turnId: "turn-1", role: "user" as const, text: "帮我运行", createdAt: "" }],
      turns: [runningTurn],
      queue: { revision: 3, paused: false },
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(runningDetail);
    vi.mocked(rpc.controlChatQueue).mockImplementation(async (input) => ({
      ...runningDetail,
      queue: { revision: (input.expectedQueueRevision ?? 3) + 1, paused: input.action === "pause" },
    }));
    vi.mocked(rpc.cancelChatTurn).mockRejectedValueOnce(new Error("internal error"));

    renderChat("/w/ws-1/chat?mode=agent&conversation=conv-stop");
    const stopButton = await screen.findByRole("button", { name: "停止" });
    await userEvent.setup().click(stopButton);

    await waitFor(() => {
      expect(rpc.controlChatQueue).toHaveBeenNthCalledWith(
        1,
        { workspaceId: "ws-1", conversationId: "conv-stop", action: "pause", expectedQueueRevision: 3 },
        undefined,
      );
      expect(rpc.controlChatQueue).toHaveBeenNthCalledWith(
        2,
        { workspaceId: "ws-1", conversationId: "conv-stop", action: "resume", expectedQueueRevision: 4 },
        undefined,
      );
    });
    expect(await screen.findByText("停止请求失败，请重试。")).toBeTruthy();
  });

  it("0 轮新会话切换 CLI 与模型后上传文件，消息流不重挂且保留已选 CLI 与模型", async () => {
    const runtimes = [
      {
        runtimeId: "pi",
        requiresTokenCapacities: true,
        displayName: "Pi",
        adapterPackage: "pi-acp",
        adapterVersion: "1",
        acpProtocolVersion: 1,
        agentName: "Pi",
        agentVersion: "0.84.2",
        modelProtocols: ["openai-responses"] as const,
        workModes: [{ id: "default", name: "默认模式" }],
      },
      {
        runtimeId: "codex",
        requiresTokenCapacities: false,
        displayName: "Codex",
        adapterPackage: "codex-acp",
        adapterVersion: "1",
        acpProtocolVersion: 1,
        agentName: "Codex",
        agentVersion: "1.0.0",
        modelProtocols: ["openai-responses"] as const,
        workModes: [{ id: "default", name: "默认模式" }],
      },
    ];
    const models = [
      { modelRef: { gatewayId: "gateway", model: "model-a" }, displayName: "Model A" },
      { modelRef: { gatewayId: "gateway", model: "model-b" }, displayName: "Model B" },
    ];
    vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue(runtimes as never);
    vi.mocked(rpc.readNativeConfiguration).mockResolvedValue({
      runtimes: runtimes as never,
      availableModels: { models, defaultModelRef: models[0].modelRef },
      runtimeConfigurations: runtimes.map(runtime => ({
        runtimeId: runtime.runtimeId,
        availableModels: { models, defaultModelRef: models[0].modelRef },
        configurations: models.map(item => ({
          modelRef: item.modelRef,
          configuration: { workModes: [{ id: "default", name: "默认模式" }], currentWorkMode: "default" },
        })),
      })),
    });
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
      state: "ready",
      resources: [
        { id: "environment", kind: "environment", name: "environment", state: "ready" },
        { id: "workspace", kind: "workspace", name: "workspace", state: "ready" },
      ],
    });
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([makeEnvironment("workstation")]);
    const preparedDetail = {
      conversation: { id: "conv-prepared", userId: "member", workspaceId: "ws-1", type: "agent_session" as const, runtimeId: "codex", title: "新会话", createdAt: "", updatedAt: "" },
      messages: [],
      turns: [],
    };
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(preparedDetail as never);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(preparedDetail as never);

    const view = renderChat("/w/ws-1/chat?mode=agent&new=1");
    const picker = await screen.findByRole("button", { name: "模型设置" });

    const user = userEvent.setup();
    await user.click(picker);
    await user.click(await screen.findByRole("radio", { name: "Model B" }));
    expect(picker.textContent).toContain("Model B");

    await user.click(await screen.findByRole("button", { name: "Codex" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Codex"));
    expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Model B");

    const composerBefore = view.container.querySelector('[data-slot="conversation-composer"]');
    const textboxBefore = screen.getByRole("textbox", { name: "描述要完成的工作" });
    expect(composerBefore).toBeTruthy();

    const fileInput = screen.getByLabelText("选择上传文件") as HTMLInputElement;
    expect(fileInput.disabled).toBe(false);
    await user.upload(fileInput, new File(["hello"], "note.txt", { type: "text/plain" }));

    await waitFor(() => expect(rpc.prepareChatConversation).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByRole("dialog")).toBeTruthy());
    expect(screen.queryByRole("heading", { name: "准备会话资源" })).toBeNull();
    expect(view.container.querySelector('[data-slot="conversation-composer"]')).toBe(composerBefore);
    expect(textboxBefore.isConnected).toBe(true);
    await user.click(await screen.findByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(textboxBefore);
    expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Codex");
    expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Model B");
  });
});
