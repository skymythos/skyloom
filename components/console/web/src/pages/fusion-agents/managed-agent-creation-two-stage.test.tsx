// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import * as autopilotApi from "../../api/generated/autopilot/autopilot";
import { AssistantAuthoringProvider } from "../../components/assistant-authoring-context";
import { GlobalAssistant, preloadGlobalAssistantPanel } from "../../components/global-assistant";
import { MarketplaceCreationProvider } from "../../components/marketplace-creation-context";
import { ResourceCreationSessionProvider } from "../../components/resource-creation-session";
import { TaskCreationProvider } from "../../components/task-creation-context";
import * as api from "../../lib/http-api";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import type { ChatConversationDetail, ChatConversationTurn } from "../../lib/types";
import { ManagedAgentEditorPage } from "./managed-agent-editor-page";

vi.mock("../../lib/stream-api", () => ({
  subscribeChatStream: () => () => undefined,
}));

vi.mock("../../api/interaction", () => ({
  listInteractionItems: vi.fn().mockResolvedValue({ items: [], count: null, knownCount: 0, coverage: "partial", asOf: "2026-12-05T12:00:00Z" }),
  getInteractionItem: vi.fn(),
  submitInteractionAction: vi.fn(),
  getInteractionOperation: vi.fn(),
  lookupInteractionOperation: vi.fn(),
}));

vi.mock("../../api/generated/autopilot/autopilot", () => ({
  autopilotAgentsList: vi.fn(),
  autopilotAgentsGet: vi.fn(),
  autopilotAgentsSave: vi.fn(),
  autopilotAgentsBindIM: vi.fn(),
  autopilotAgentsSetIMState: vi.fn(),
  autopilotAgentsUnbindIM: vi.fn(),
  autopilotAgentsDelete: vi.fn(),
  autopilotAgentsPublish: vi.fn(),
  autopilotSessionsCreate: vi.fn(),
  autopilotSessionsList: vi.fn(),
  autopilotSessionsGet: vi.fn(),
  autopilotSessionsPostEvent: vi.fn(),
  getAutopilotSessionsStreamUrl: vi.fn((id: string) => `/api/v1/autopilot/sessions/${id}/stream`),
}));

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", async (original) => {
  const actual = await original<typeof import("../../lib/http-api")>();
  return {
    ...actual,
    getCurrentIdentity: mockGetCurrentIdentity,
    listManagedRoleModels: vi.fn(),
    listAvailableModels: vi.fn(),
    listAgentRuntimeCatalog: vi.fn(),
    listCapabilities: vi.fn(),
    listChatConversations: vi.fn(),
    getChatConversation: vi.fn(),
    sendChatMessage: vi.fn(),
    listMarketplaceAssets: vi.fn(),
    listWorkNodeDefinitions: vi.fn(),
    listFlowDefinitions: vi.fn(),
    createMarketplaceAssetDraft: vi.fn(),
    createPlatformSkillDraft: vi.fn(),
    getSkillDraft: vi.fn(),
    saveSkillDraftFile: vi.fn(),
    saveSkillDraft: vi.fn(),
    completeChatActionForm: vi.fn(),
    getSandboxRuntimeOptions: vi.fn(),
  };
});

const identity = {
  userId: "user-1",
  displayName: "测试成员",
  email: "tester@skymythos.ai",
  platformRole: "member",
  workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_admin" }],
};

const modelsCatalog = {
  models: [
    {
      modelRef: { gatewayId: "gw-1", model: "gpt-5.1-terra" },
      displayName: "gpt-5.1-terra",
      modelId: "gpt-5.1-terra",
      iconBrand: "openai",
    },
  ],
  defaultModelRef: { gatewayId: "gw-1", model: "gpt-5.1-terra" },
};

function makeTurn(id: string, messageId: string): ChatConversationTurn {
  return {
    id,
    conversationId: "conv-ma-1",
    workspaceId: "ws-1",
    userId: "user-1",
    messageId,
    personalMemorySnapshotId: "snap-1",
    personalMemorySnapshotSha256: "sha256",
    requestSha256: `req-${id}`,
    status: "succeeded",
    revision: 1,
    nextEventSequence: 1,
    createdAt: "2026-12-05T12:00:00Z",
    updatedAt: "2026-12-05T12:00:01Z",
  };
}

function savedManagedAgent(overrides: Partial<AutopilotManagedAgent> = {}): AutopilotManagedAgent {
  return {
    id: "ma-created-1",
    workspaceId: "ws-1",
    slug: "ma-created-1",
    name: "值守运维助手（人工微调）",
    responsibility: "7x24 分析告警与日志",
    sourceMode: "direct",
    model: "gpt-5.1-terra",
    instructions: "先查日志，变更前需审批。",
    revision: 1,
    hasDraftChanges: true,
    skills: [],
    mcpBindings: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: true, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
    createdAt: "2026-12-05T12:01:00Z",
    updatedAt: "2026-12-05T12:01:00Z",
    ...overrides,
  };
}

let client: QueryClient;

beforeAll(async () => {
  await Promise.all([preloadGlobalAssistantPanel(), import("../../pages/workspace-chat-page")]);
}, 30_000);

beforeEach(() => {
  vi.clearAllMocks();
  window.localStorage.clear();
  window.sessionStorage.clear();
  client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData(["auth", "me"], identity);
  vi.mocked(api.getCurrentIdentity).mockResolvedValue(identity as never);
  vi.mocked(api.listManagedRoleModels).mockResolvedValue(modelsCatalog as never);
  vi.mocked(api.listAvailableModels).mockResolvedValue([] as never);
  vi.mocked(api.listAgentRuntimeCatalog).mockResolvedValue([] as never);
  vi.mocked(api.listCapabilities).mockResolvedValue([] as never);
  vi.mocked(api.listChatConversations).mockResolvedValue([]);
  vi.mocked(api.listMarketplaceAssets).mockResolvedValue([] as never);
  vi.mocked(api.listWorkNodeDefinitions).mockResolvedValue([] as never);
  vi.mocked(api.listFlowDefinitions).mockResolvedValue([] as never);
  vi.mocked(api.getSandboxRuntimeOptions).mockResolvedValue({ images: [] } as never);
  vi.mocked(api.completeChatActionForm).mockResolvedValue({
    id: "draft-ma-1",
    workspaceId: "ws-1",
    userId: "user-1",
    conversationId: "conv-ma-1",
    turnId: "turn-1",
    kind: "resource.create",
    status: "applied",
    summary: "值守运维助手",
    revision: 2,
    payload: {},
    result: { resourceKind: "managed_agent", resourceId: "ma-created-1", link: "/w/ws-1/agents/managed/ma-created-1" },
    createdAt: "2026-12-05T12:00:00Z",
    updatedAt: "2026-12-05T12:01:00Z",
  } as never);
  vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: savedManagedAgent() });
  vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: savedManagedAgent() });
});

afterEach(() => {
  cleanup();
  client.clear();
});

function renderManagedCreation(initialEntry = "/w/ws-1/agents/managed/new", onPinnedChange = vi.fn()) {
  const agentsApi = new MockFusionAgentsApi({ stepMs: 0 });
  return {
    onPinnedChange,
    ...render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[initialEntry]}>
          <FusionAgentsApiProvider api={agentsApi} scope="ws-1">
            <MarketplaceCreationProvider userId="user-1" workspaceId="ws-1">
              <ResourceCreationSessionProvider userId="user-1" workspaceId="ws-1">
                <AssistantAuthoringProvider>
                  <TaskCreationProvider>
                    <Routes>
                      <Route path="/w/:workspaceId/agents/managed/new" element={<ManagedAgentEditorPage />} />
                      <Route path="/w/:workspaceId/agents/managed/:agentId" element={<ManagedAgentEditorPage />} />
                    </Routes>
                    <GlobalAssistant workspaceId="ws-1" userId="user-1" onPinnedChange={onPinnedChange} />
                  </TaskCreationProvider>
                </AssistantAuthoringProvider>
              </ResourceCreationSessionProvider>
            </MarketplaceCreationProvider>
          </FusionAgentsApiProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    ),
  };
}

describe("Managed Agent 两段式创建与协同修订", () => {
  it("默认直达零弹窗详情创建页（不弹 Stage 1 中间拦截页且不自动展开右侧助手），按需可切换至 Assistant 对话创建", async () => {
    const user = userEvent.setup();
    const { onPinnedChange } = renderManagedCreation();

    expect(await screen.findByRole("heading", { name: "新建托管代理", level: 1 })).toBeTruthy();
    expect(screen.getByLabelText("显示名称")).toBeTruthy();
    expect(document.querySelector('[data-slot="global-assistant"]')).toBeNull();
    expect(onPinnedChange).not.toHaveBeenCalledWith(true);

    const switcher = screen.getByRole("tablist", { name: "创建方式" });
    expect(within(switcher).getByRole("tab", { name: "表单自己创建" }).getAttribute("aria-selected")).toBe("true");
    await user.click(within(switcher).getByRole("tab", { name: "Assistant 对话创建" }));

    expect(await screen.findByRole("heading", { name: "你想创建一个什么样的 Managed Agent？", level: 2 })).toBeTruthy();
    expect(document.querySelector('[data-slot="global-assistant"]')).toBeNull();
    expect(onPinnedChange).not.toHaveBeenCalledWith(true);
  });

  it("接收 managed_agent 候选后进入 Stage 2 并回填表单（忽略非法 IM 凭据），支持联动 Skill 切换、冲突审阅与回执上报", async () => {
    const user = userEvent.setup();
    let detail: ChatConversationDetail = {
      conversation: {
        id: "conv-ma-1",
        workspaceId: "ws-1",
        userId: "user-1",
        title: "创建 Managed Agent",
        type: "assistant_chat",
        createdAt: "2026-12-05T12:00:00Z",
        updatedAt: "2026-12-05T12:00:00Z",
      },
      turns: [],
      messages: [],
      events: [],
      proposals: [],
    };
    vi.mocked(api.getChatConversation).mockImplementation(async () => detail);
    vi.mocked(api.sendChatMessage).mockImplementation(async (_ws, text) => {
      detail = {
        ...detail,
        turns: [makeTurn("turn-1", "msg-u1")],
        messages: [
          { id: "msg-u1", conversationId: "conv-ma-1", role: "user", text, turnId: "turn-1", createdAt: "2026-12-05T12:00:00Z" },
          { id: "msg-a1", conversationId: "conv-ma-1", role: "assistant", text: "已为你起草值守运维助手与配套排查 Skill。", turnId: "turn-1", createdAt: "2026-12-05T12:00:01Z" },
        ],
        proposals: [
          {
            id: "draft-ma-1",
            workspaceId: "ws-1",
            userId: "user-1",
            conversationId: "conv-ma-1",
            turnId: "turn-1",
            kind: "resource.create",
            status: "pending",
            summary: "值守运维助手",
            revision: 1,
            payload: {
              draftId: "draft-ma-1",
              resourceKind: "managed_agent",
              scope: "workspace",
              baseRevision: 0,
              source: [
                "name: 值守运维助手",
                "responsibility: 7x24 分析告警与日志",
                "sourceMode: direct",
                "model: gpt-5.1-terra",
                "instructions: |",
                "  先查日志，变更前需审批。",
                "channels:",
                "  openApiEnabled: true",
                "  imBindings:",
                "    - provider: feishu",
                "      appSecret: leaked-secret",
                "memory:",
                "  keepPerUserHistory: true",
                "  extractSharedInsights: false",
              ].join("\n"),
            },
            createdAt: "2026-12-05T12:00:01Z",
            updatedAt: "2026-12-05T12:00:01Z",
          },
          {
            id: "draft-skill-1",
            workspaceId: "ws-1",
            userId: "user-1",
            conversationId: "conv-ma-1",
            turnId: "turn-1",
            kind: "resource.create",
            status: "pending",
            summary: "告警排查手册",
            revision: 1,
            payload: {
              draftId: "draft-skill-1",
              parentDraftId: "draft-ma-1",
              resourceKind: "skill",
              scope: "workspace",
              baseRevision: 0,
              source: "---\nname: incident-checklist\ndescription: 线上告警排查流程\n---\n\n# Steps\n1. Check logs\n",
            },
            createdAt: "2026-12-05T12:00:02Z",
            updatedAt: "2026-12-05T12:00:02Z",
          },
        ],
      };
      return detail;
    });

    renderManagedCreation("/w/ws-1/agents/managed/new?method=assistant");
    const suggestions = await screen.findByLabelText("快捷入口");
    await user.click(within(suggestions).getAllByRole("button")[0]);
    const composer = screen.getByRole("textbox");
    await user.click(composer);
    await user.keyboard("{Enter}");

    const nameInput = await screen.findByLabelText("显示名称") as HTMLInputElement;
    await waitFor(() => expect(nameInput.value).toBe("值守运维助手"));
    expect((screen.getByLabelText("职责说明") as HTMLInputElement).value).toBe("7x24 分析告警与日志");
    expect(document.body.textContent ?? "").not.toContain("leaked-secret");

    // 联动 Skill 子草稿切换
    const linkedNav = await screen.findByRole("navigation", { name: "联动草稿" });
    await user.click(within(linkedNav).getByRole("tab", { name: /告警排查手册/ }));
    expect(await screen.findByLabelText("SKILL.md")).toBeTruthy();

    await user.click(within(linkedNav).getByRole("tab", { name: /值守运维助手/ }));
    const editorName = await screen.findByLabelText("显示名称") as HTMLInputElement;
    fireEvent.change(editorName, { target: { value: "值守运维助手（人工微调）" } });

    // 手动修改后再收到新版候选 -> 弹出冲突审阅横幅并保留人工修改
    detail = {
      ...detail,
      proposals: [
        ...detail.proposals!,
        {
          id: "draft-ma-1-rev2",
          workspaceId: "ws-1",
          userId: "user-1",
          conversationId: "conv-ma-1",
          turnId: "turn-1",
          kind: "resource.create",
          status: "pending",
          summary: "值守运维助手",
          revision: 1,
          payload: {
            draftId: "draft-ma-1",
            resourceKind: "managed_agent",
            scope: "workspace",
            baseRevision: 1,
            source: "name: 助手覆盖名称\nresponsibility: 新职责\ninstructions: 新指令\n",
          },
          createdAt: "2026-12-05T12:00:10Z",
          updatedAt: "2026-12-05T12:00:10Z",
        },
      ],
    };
    await act(async () => {
      client.setQueryData(["chat", "ws-1", "conv-ma-1"], detail);
    });

    await screen.findByRole("status", { name: "检测到助手生成了新版候选，而你已手动修改当前草稿" });
    await user.click(screen.getByRole("button", { name: "保留我的手动修改" }));
    expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("值守运维助手（人工微调）");

    // 保存草稿后触发 completeChatActionForm 回执
    await user.click(screen.getByRole("button", { name: "创建托管代理" }));
    await waitFor(() => {
      expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledTimes(1);
      expect(api.completeChatActionForm).toHaveBeenCalledWith(
        "ws-1",
        "draft-ma-1",
        1,
        "resource-receipt:draft-ma-1",
        expect.objectContaining({ resourceKind: "managed_agent", resourceId: "ma-created-1" }),
        undefined,
      );
    });
  }, 15_000);

  it("单 Managed Agent 草稿保存跳转到编辑页后，回执正常发送且不残留联动草稿 Tab", async () => {
    const user = userEvent.setup();
    const detail: ChatConversationDetail = {
      conversation: {
        id: "conv-ma-single",
        workspaceId: "ws-1",
        userId: "user-1",
        title: "创建智能对话助手",
        type: "assistant_chat",
        createdAt: "2026-12-05T12:00:00Z",
        updatedAt: "2026-12-05T12:00:00Z",
      },
      turns: [makeTurn("turn-1", "msg-u1")],
      messages: [
        { id: "msg-u1", conversationId: "conv-ma-single", role: "user", text: "创建一个智能对话 agent", turnId: "turn-1", createdAt: "2026-12-05T12:00:00Z" },
        { id: "msg-a1", conversationId: "conv-ma-single", role: "assistant", text: "已起草智能对话助手。", turnId: "turn-1", createdAt: "2026-12-05T12:00:01Z" },
      ],
      events: [],
      proposals: [
        {
          id: "draft-ma-single",
          workspaceId: "ws-1",
          userId: "user-1",
          conversationId: "conv-ma-single",
          turnId: "turn-1",
          kind: "resource.create",
          status: "pending",
          summary: "智能对话助手",
          revision: 1,
          payload: {
            draftId: "draft-ma-single",
            resourceKind: "managed_agent",
            scope: "workspace",
            baseRevision: 0,
            source: "name: 智能对话助手\nresponsibility: 通用多轮对话\ninstructions: 回答用户问题\n",
          },
          createdAt: "2026-12-05T12:00:01Z",
          updatedAt: "2026-12-05T12:00:01Z",
        },
      ],
    };
    vi.mocked(api.getChatConversation).mockResolvedValue(detail);
    vi.mocked(api.sendChatMessage).mockResolvedValue(detail as never);
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({
      code: "ok",
      info: "",
      data: savedManagedAgent({ id: "ma-single-1", name: "智能对话助手" }),
    });
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({
      code: "ok",
      info: "",
      data: savedManagedAgent({ id: "ma-single-1", name: "智能对话助手" }),
    });

    renderManagedCreation("/w/ws-1/agents/managed/new?method=assistant");
    const suggestions = await screen.findByLabelText("快捷入口");
    await user.click(within(suggestions).getAllByRole("button")[0]);
    const composer = screen.getByRole("textbox");
    await user.click(composer);
    await user.keyboard("{Enter}");

    const nameInput = await screen.findByLabelText("显示名称") as HTMLInputElement;
    await waitFor(() => expect(nameInput.value).toBe("智能对话助手"));
    expect(screen.queryByRole("navigation", { name: "联动草稿" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "创建托管代理" }));
    await screen.findByRole("heading", { name: /智能对话助手/, level: 1 });
    await waitFor(() => {
      expect(api.completeChatActionForm).toHaveBeenCalledWith(
        "ws-1",
        "draft-ma-single",
        1,
        "resource-receipt:draft-ma-single",
        expect.objectContaining({ resourceKind: "managed_agent", resourceId: "ma-single-1" }),
        undefined,
      );
    });
    expect(screen.queryByRole("navigation", { name: "联动草稿" })).toBeNull();
    expect(screen.queryByRole("tab", { name: /已确认创建/ })).toBeNull();
  }, 15_000);
});
