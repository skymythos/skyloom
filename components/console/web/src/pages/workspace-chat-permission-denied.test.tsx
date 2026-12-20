// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { WorkspaceChatDraftProvider } from "../components/workspace-chat-draft-provider";
import { purgeLocalChatStore } from "../lib/local-chat-store/client";
import type { ChatConversationDetail, ChatConversationEvent, DevelopmentEnvironment } from "../lib/types";
import { WorkspaceChatPage } from "./workspace-chat-page";

vi.mock("../components/sandbox-terminal", () => ({ SandboxTerminal: () => null }));
vi.mock("../api/generated/skybot-personal-runner/skybot-personal-runner", async (original) => ({
  ...await original<typeof import("../api/generated/skybot-personal-runner/skybot-personal-runner")>(),
  skybotPersonalRunnerStatus: vi.fn().mockResolvedValue({
    code: "ok", info: "", data: { enabled: false, paired: false, online: false, connected: false, pending: false, models: [] },
  }),
}));
vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof import("../lib/local-connector-api")>()),
  getLocalConnectorStatus: vi.fn().mockResolvedValue({ state: "disabled_workstation", paired: false, online: false, revision: 0, dispatchedDirectories: [] }),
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
  getChatEventHistory: vi.fn(),
  getChatActionModeSettings: vi.fn(),
  listChatSessionFiles: vi.fn(),
  listSessionRepositories: vi.fn(),
  listChatSessionRepositoryClones: vi.fn(),
  getRoleAgentState: vi.fn(),
  listChatQuestions: vi.fn(),
  listTaskQuestions: vi.fn(),
  subscribeToChat: vi.fn(() => () => {}),
}));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { get: vi.fn() }, listEmployeeCandidates: vi.fn() }));
vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn(), listProjectRepositoryClones: vi.fn() }));
vi.mock("../api/chat-conversation-preparation", () => ({ getChatConversationPreparation: vi.fn() }));
vi.mock("../api/composer-prediction", () => ({ predictComposer: vi.fn() }));
vi.mock("../api/chat-projects", () => ({ listChatProjects: vi.fn(), listChatProjectThreads: vi.fn(), listChatProjectDispatches: vi.fn() }));

const rpc = await import("../lib/http-api");
const projectAPI = await import("../api/chat-projects");
const preparationApi = await import("../api/chat-conversation-preparation");
const predictionAPI = await import("../api/composer-prediction");
const repositoryAPI = await import("../api/chat-project-repositories");
const { listEmployeeCandidates } = await import("../lib/colleague-api");

const STAMP = "2026-11-26T10:18:00Z";
const WORKSPACE_ENV: DevelopmentEnvironment = {
  id: "dev-workstation", ownerId: "member", name: "my-cloud", size: "standard", tier: "workstation",
  imageTemplateId: "ubuntu-24.04", operatingSystem: "linux", cpuMillis: 4000, memoryMiB: 16384, storageGiB: 100,
  pvcName: "pvc-member", storageClassName: "fusion-nfs", status: "running", desiredState: "running", ready: true,
  generation: 26, managedServices: [], createdAt: STAMP, updatedAt: STAMP, idleTimeoutMinutes: 60,
  lastActivityAt: STAMP, backupStatus: "not_configured", legacyMigrationStatus: "not_applicable",
};

function makeDetail(failureCode: string, events: ChatConversationEvent[]): ChatConversationDetail {
  return {
    conversation: { id: "conv-perm", userId: "member", workspaceId: "ws-1", type: "agent_session", runtimeId: "pi", title: "权限拒绝测试", createdAt: STAMP, updatedAt: STAMP },
    messages: [{ id: "m-user", conversationId: "conv-perm", role: "user", text: "尝试读取 .git/config", createdAt: STAMP }],
    turns: [{
      id: "turn-perm", conversationId: "conv-perm", workspaceId: "ws-1", userId: "member", messageId: "m-user",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "failed", failureCode, failureMessage: "Tool permission request was denied",
      model: { gatewayId: "managed-maas", logicalModel: "gpt-6.1-terra", modelId: "gpt-6.1-terra" },
      revision: 2, nextEventSequence: events.length + 1, createdAt: STAMP, updatedAt: STAMP,
    }],
    events,
  };
}

function renderChat(url: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <ConsolePreferencesProvider>
        <MemoryRouter initialEntries={[url]}>
          <WorkspaceChatDraftProvider>
            <Routes><Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} /></Routes>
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
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }] });
  vi.mocked(listEmployeeCandidates).mockResolvedValue([]);
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_member" }] });
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(projectAPI.listChatProjectDispatches).mockResolvedValue([]);
  vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(repositoryAPI.listProjectRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(rpc.listChatConversations).mockResolvedValue([]);
  vi.mocked(rpc.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(rpc.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(rpc.listChatModels).mockResolvedValue({ models: [{ modelRef: { gatewayId: "managed-maas", model: "gpt-6.1-terra" }, displayName: "gpt-6.1-terra" }], defaultModelRef: { gatewayId: "managed-maas", model: "gpt-6.1-terra" } });
  vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue([{ runtimeId: "pi", requiresTokenCapacities: true, displayName: "Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "0.84.2", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "默认模式" }] }]);
  vi.mocked(rpc.readNativeConfiguration).mockResolvedValue({ runtimes: [], availableModels: { models: [] }, runtimeConfigurations: [] });
  vi.mocked(rpc.getChatActionModeSettings).mockResolvedValue({ userDefault: { mode: "smart_approval", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" });
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([WORKSPACE_ENV]);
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
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "ok", info: "", data: [] }), { status: 200, headers: { "Content-Type": "application/json" } })));
});

afterEach(() => { cleanup(); vi.clearAllMocks(); window.localStorage.clear(); });

describe("WorkspaceChatPage permission_denied 展示合同", () => {
  it("含 ACP failed 帧的 permission_denied 仅显示一次状态回执且不渲染重复失败卡片", async () => {
    const events: ChatConversationEvent[] = [
      { cursor: 1, sequence: 1, turnId: "turn-perm", type: "agent.acp", occurredAt: STAMP, data: { kind: "tool", toolId: "call-1", title: "read", status: "failed", data: { kind: "read", input: '{"path":".git/config"}', content: "Fusion permission denied" } } },
      { cursor: 2, sequence: 2, turnId: "turn-perm", type: "agent.acp", occurredAt: STAMP, data: { kind: "failed", errorCode: "permission_denied" } },
    ];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(makeDetail("permission_denied", events));

    const view = renderChat("/w/ws-1/chat?mode=agent&conversation=conv-perm");
    expect(await screen.findAllByText("权限请求未获批准。")).toHaveLength(1);
    expect(screen.queryByRole("button", { name: /执行详情/ })).toBeNull();
    expect(screen.getByRole("button", { name: /read.*执行失败/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "编辑后重新发送" })).toBeTruthy();
    expect(view.container.querySelector('[data-slot="chat-turn-failure"]')).toBeNull();
    expect(screen.queryByText(/未记录出错环节/)).toBeNull();
    expect(screen.queryByText("Tool permission request was denied")).toBeNull();

    cleanup();
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    renderChat("/w/ws-1/chat?mode=agent&conversation=conv-perm");
    expect(await screen.findAllByText("权限请求未获批准。")).toHaveLength(1);
    expect(screen.getByRole("button", { name: /执行详情/ })).toBeTruthy();
  });

  it("冷历史缺少 ACP failed 帧时仍提供一次温和回执，普通 runtime_failed 保留失败卡片", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(makeDetail("permission_denied", []));
    const coldView = renderChat("/w/ws-1/chat?mode=agent&conversation=conv-perm");
    const notice = await coldView.findByText("权限请求未获批准。");
    expect(notice.getAttribute("role")).toBe("status");
    expect(coldView.container.querySelector('[data-slot="chat-turn-permission-denied"]')).toBeTruthy();
    expect(coldView.container.querySelector('[data-slot="chat-turn-failure"]')).toBeNull();
    expect(screen.queryByText(/未记录出错环节/)).toBeNull();

    cleanup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(makeDetail("runtime_failed", [
      { cursor: 1, sequence: 1, turnId: "turn-perm", type: "agent.acp", occurredAt: STAMP, data: { kind: "failed", errorCode: "runtime_failed" } },
    ]));
    const failedView = renderChat("/w/ws-1/chat?mode=agent&conversation=conv-perm");
    expect(await failedView.findByRole("button", { name: "失败详情" })).toBeTruthy();
    expect(failedView.container.querySelector('[data-slot="chat-turn-failure"]')).toBeTruthy();
  });
});
