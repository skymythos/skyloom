// @vitest-environment jsdom

import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AssistantAuthoringProvider } from "../components/assistant-authoring-context";
import { GlobalAssistant } from "../components/global-assistant";
import { MarketplaceCreationProvider, useMarketplaceCreation } from "../components/marketplace-creation-context";
import { MarketplaceCreationEditor } from "../components/marketplace-creation-editor";
import { ResourceCreationSessionProvider } from "../components/resource-creation-session";
import { TaskCreationProvider } from "../components/task-creation-context";
import { AgentCreatePage } from "./agent-create-page";
import { MCPCreatePage } from "./mcp-create-page";
import "./workspace-chat-page";
import "../components/platform-resource-form";
import * as api from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
import * as mcpAssetsApi from "../lib/mcp-assets-api";
import * as envConfigApi from "../lib/environment-config-api";
import type { ChatConversationDetail, ChatConversationTurn } from "../lib/types";

vi.mock("../lib/stream-api", () => ({
  subscribeChatStream: () => () => undefined,
}));

vi.mock("../api/interaction", () => ({
  listInteractionItems: vi.fn().mockResolvedValue({ items: [], count: null, knownCount: 0, coverage: "partial", asOf: "2026-11-22T12:00:00Z" }),
  getInteractionItem: vi.fn(),
  submitInteractionAction: vi.fn(),
  getInteractionOperation: vi.fn(),
  lookupInteractionOperation: vi.fn(),
}));

vi.mock("../lib/mcp-assets-api", async (original) => ({
  ...(await original<typeof import("../lib/mcp-assets-api")>()),
  previewMCPTools: vi.fn(),
  publishMCPAsset: vi.fn(),
  beginMCPOAuth: vi.fn(),
}));

vi.mock("../lib/environment-config-api", () => ({
  listArtifactEnvironmentValues: vi.fn(),
  saveArtifactEnvironmentValue: vi.fn(),
}));

vi.mock("../lib/colleague-api", async (original) => {
  const actual = await original<typeof import("../lib/colleague-api")>();
  return {
    ...actual,
    colleagueApi: {
      ...actual.colleagueApi,
      save: vi.fn(),
      preview: vi.fn(),
    },
  };
});

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async (original) => {
  const actual = await original<typeof import("../lib/http-api")>();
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
  };
});

const FORBIDDEN_UI_COPY = /动态\s*\d+\s*轮|\d+\+\s*轮|0\s*追问|0\s*轮|skymythos_ask_user|prepare_resource_create|parentDraftId|AgentSession|fusion-[a-z-]+-authoring|status:\s*applied|status=cancelled|rev\.\d+/i;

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

function makeTurn(id: string, messageId: string, status: ChatConversationTurn["status"] = "succeeded"): ChatConversationTurn {
  return {
    id,
    conversationId: "conv-1",
    workspaceId: "ws-1",
    userId: "user-1",
    messageId,
    personalMemorySnapshotId: "snap-1",
    personalMemorySnapshotSha256: "sha256",
    requestSha256: `req-${id}`,
    status,
    revision: 1,
    nextEventSequence: 1,
    createdAt: "2026-11-22T12:00:00Z",
    updatedAt: "2026-11-22T12:00:01Z",
  };
}

let client: QueryClient;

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
  vi.mocked(envConfigApi.listArtifactEnvironmentValues).mockResolvedValue([]);
  vi.mocked(envConfigApi.saveArtifactEnvironmentValue).mockResolvedValue({ key: "KEY", configured: true, revision: 1 } as never);
  vi.mocked(mcpAssetsApi.previewMCPTools).mockResolvedValue({ tools: [] } as never);
  vi.mocked(api.createPlatformSkillDraft).mockResolvedValue({
    capabilityId: "skill-draft-1",
    name: "release-check",
    displayName: "release-check",
    scope: "workspace_private",
    revision: 1,
    files: [],
  } as never);
  vi.mocked(api.getSkillDraft).mockResolvedValue({
    capabilityId: "skill-draft-1",
    name: "release-check",
    displayName: "release-check",
    scope: "workspace_private",
    revision: 1,
    files: [],
  } as never);
  vi.mocked(api.saveSkillDraftFile).mockResolvedValue({ capabilityId: "skill-draft-1", revision: 2 } as never);
  vi.mocked(api.saveSkillDraft).mockResolvedValue({ capabilityId: "skill-draft-1", revision: 3 } as never);
  vi.mocked(api.createMarketplaceAssetDraft).mockResolvedValue({
    id: "asset-new",
    name: "new-resource",
    displayName: "New Resource",
    kind: "mcp",
    scope: "workspace",
    status: "active",
    authorUserId: "user-1",
    maintainerUserIds: [],
    releases: [],
    tagRevision: 0,
    revision: 1,
    createdAt: "2026-11-22T12:00:00Z",
    updatedAt: "2026-11-22T12:00:00Z",
  } as never);
  vi.mocked(colleagueApi.save).mockResolvedValue({
    id: "emp-1",
    name: "巡检专员",
    revision: 1,
  } as never);
});

afterEach(() => {
  cleanup();
  client.clear();
});

function MarketplaceHarness({ kind }: { kind: "skill" | "flow" | "worknode" }) {
  const creation = useMarketplaceCreation();
  return (
    <>
      <button type="button" onClick={() => creation?.start({ kind, scope: "workspace", workspaceId: "ws-1" })}>
        打开市场创建
      </button>
      {creation?.task && <MarketplaceCreationEditor />}
    </>
  );
}

function renderWithShell(
  initialEntry: string,
  onPinnedChange = vi.fn(),
) {
  return {
    onPinnedChange,
    ...render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[initialEntry]}>
          <MarketplaceCreationProvider userId="user-1" workspaceId="ws-1">
            <ResourceCreationSessionProvider userId="user-1" workspaceId="ws-1">
              <AssistantAuthoringProvider>
                <TaskCreationProvider>
                  <Routes>
                    <Route path="/w/:workspaceId/my-ai/agents/new" element={<AgentCreatePage />} />
                    <Route path="/w/:workspaceId/marketplace/mcps/new" element={<MCPCreatePage />} />
                    <Route path="/w/:workspaceId/marketplace/mcps/:assetId" element={<p>mcp-detail-created</p>} />
                    <Route path="/w/:workspaceId/my-ai" element={<p>employee-detail-created</p>} />
                    <Route path="/w/:workspaceId/marketplace/skill" element={<MarketplaceHarness kind="skill" />} />
                    <Route path="/w/:workspaceId/marketplace/flow" element={<MarketplaceHarness kind="flow" />} />
                    <Route path="/w/:workspaceId/marketplace/worknode" element={<MarketplaceHarness kind="worknode" />} />
                  </Routes>
                  <GlobalAssistant workspaceId="ws-1" userId="user-1" onPinnedChange={onPinnedChange} />
                </TaskCreationProvider>
              </AssistantAuthoringProvider>
            </ResourceCreationSessionProvider>
          </MarketplaceCreationProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    ),
  };
}

describe("资源创建两段式渐进与动态问答闭环", () => {
  it.each([
    { entry: "/w/ws-1/my-ai/agents/new", title: "你想创建一位什么样的员工？", kind: "employee", clickOpen: false },
    { entry: "/w/ws-1/marketplace/skill", title: "你想沉淀一项什么样的 Skill？", kind: "skill", clickOpen: true },
    { entry: "/w/ws-1/marketplace/flow", title: "你想编排一条什么样的 Task Flow？", kind: "flow", clickOpen: true },
    { entry: "/w/ws-1/marketplace/worknode", title: "你想创建一个什么样的 Task Node？", kind: "worknode", clickOpen: true },
  ])("$kind 进入阶段 1 时居中展示引导提问器并关闭右侧面板，点击示例仅回填且文本纯净", async ({ entry, title, clickOpen }) => {
    const user = userEvent.setup();
    const { onPinnedChange } = renderWithShell(entry);
    if (clickOpen) {
      await user.click(screen.getByRole("button", { name: "打开市场创建" }));
    }

    const stageOne = await screen.findByRole("heading", { name: title, level: 2 }, { timeout: 5000 });
    expect(stageOne).toBeTruthy();
    expect(document.querySelector('[data-slot="global-assistant"]')).toBeNull();
    expect(onPinnedChange).not.toHaveBeenCalledWith(true);

    const suggestionsGroup = screen.getByLabelText("快捷入口");
    const buttons = within(suggestionsGroup).getAllByRole("button");
    expect(buttons).toHaveLength(3);
    const firstSuggestion = buttons[0].textContent ?? "";
    await user.click(buttons[0]);

    const textbox = screen.getByRole("textbox");
    expect((textbox as HTMLTextAreaElement).value).toBe(firstSuggestion);
    expect(api.sendChatMessage).not.toHaveBeenCalled();

    const switcher = screen.getByRole("tablist", { name: "创建方式" });
    expect(within(switcher).getByRole("tab", { name: "Assistant 对话创建" }).getAttribute("aria-selected")).toBe("true");
    expect(within(switcher).getByRole("tab", { name: "表单自己创建" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "直接手动填写空白表单" })).toBeNull();
    expect(FORBIDDEN_UI_COPY.test(document.body.textContent ?? "")).toBe(false);
  });

  it("支持多轮动态追问、多选复选框与折叠补充、跳过先出初稿、无缝展开阶段 2 保留同一会话与联动子草稿，并在确认创建后提交回执", async () => {
    const user = userEvent.setup();
    let activeDetail: ChatConversationDetail = {
      conversation: {
        id: "conv-1",
        workspaceId: "ws-1",
        userId: "user-1",
        title: "创建巡检员工",
        type: "assistant_chat",
        createdAt: "2026-11-22T12:00:00Z",
        updatedAt: "2026-11-22T12:00:00Z",
      },
      turns: [],
      messages: [],
      events: [],
      proposals: [],
    };
    vi.mocked(api.getChatConversation).mockImplementation(async () => activeDetail);
    vi.mocked(api.sendChatMessage).mockImplementation(async (_ws, text, _convId, _idem, _mentions, _actionMode, _convType, _refs, questionResponse) => {
      if (!questionResponse) {
        activeDetail = {
          ...activeDetail,
          turns: [makeTurn("turn-1", "msg-u1")],
          messages: [
            { id: "msg-u1", conversationId: "conv-1", role: "user", text, turnId: "turn-1", createdAt: "2026-11-22T12:00:00Z" },
            { id: "msg-a1", conversationId: "conv-1", role: "assistant", text: "需要先确认执行边界：\n- 只读检查\n- 写前确认", turnId: "turn-1", createdAt: "2026-11-22T12:00:01Z" },
          ],
          events: [
            { cursor: 1, turnId: "turn-1", sequence: 1, type: "question.requested", occurredAt: "2026-11-22T12:00:01Z", data: { id: "q-1", message: "需要先确认执行边界：", options: ["只读检查", "写前确认"] } },
          ],
          proposals: [],
        };
        return activeDetail;
      }
      if (questionResponse.questionId === "q-1" && questionResponse.action === "accept") {
        activeDetail = {
          ...activeDetail,
          turns: [...(activeDetail.turns ?? []), makeTurn("turn-2", "msg-u2")],
          messages: [
            ...activeDetail.messages,
            { id: "msg-u2", conversationId: "conv-1", role: "user", text, turnId: "turn-2", createdAt: "2026-11-22T12:00:10Z" },
            { id: "msg-a2", conversationId: "conv-1", role: "assistant", text: "是否需要配套发布规范 Skill？", turnId: "turn-2", createdAt: "2026-11-22T12:00:11Z" },
          ],
          events: [
            ...(activeDetail.events ?? []),
            { cursor: 2, turnId: "turn-2", sequence: 1, type: "turn.accepted", occurredAt: "2026-11-22T12:00:10Z", data: { questionResponse } },
            { cursor: 3, turnId: "turn-2", sequence: 2, type: "question.requested", occurredAt: "2026-11-22T12:00:11Z", data: { id: "q-2", message: "是否需要配套发布规范 Skill？", options: ["生成配套 Skill"] } },
          ],
        };
        return activeDetail;
      }
      if (questionResponse.questionId === "q-2" && questionResponse.action === "decline") {
        activeDetail = {
          ...activeDetail,
          turns: [...(activeDetail.turns ?? []), makeTurn("turn-3", "msg-u3")],
          messages: [
            ...activeDetail.messages,
            { id: "msg-u3", conversationId: "conv-1", role: "user", text, turnId: "turn-3", createdAt: "2026-11-22T12:00:20Z" },
            { id: "msg-a3", conversationId: "conv-1", role: "assistant", text: "已为你起草发布巡检专员与配套 Skill 草稿。", turnId: "turn-3", createdAt: "2026-11-22T12:00:21Z" },
          ],
          events: [
            ...(activeDetail.events ?? []),
            { cursor: 4, turnId: "turn-3", sequence: 1, type: "turn.accepted", occurredAt: "2026-11-22T12:00:20Z", data: { questionResponse } },
          ],
          proposals: [
            {
              id: "draft-emp-1",
              workspaceId: "ws-1",
              userId: "user-1",
              conversationId: "conv-1",
              turnId: "turn-3",
              kind: "resource.create",
              status: "pending",
              summary: "发布巡检专员",
              revision: 1,
              payload: {
                draftId: "draft-emp-1",
                resourceKind: "employee",
                scope: "workspace",
                baseRevision: 0,
                source: "displayName: 发布巡检专员\ndescription: 发布前只读核查配置与测试状态\ninstructions: |\n  只读检查并输出清单。\ncapabilityRefs: []\n",
              },
              createdAt: "2026-11-22T12:00:21Z",
              updatedAt: "2026-11-22T12:00:21Z",
            },
            {
              id: "draft-skill-1",
              workspaceId: "ws-1",
              userId: "user-1",
              conversationId: "conv-1",
              turnId: "turn-3",
              kind: "resource.create",
              status: "pending",
              summary: "release-check",
              revision: 1,
              payload: {
                draftId: "draft-skill-1",
                parentDraftId: "draft-emp-1",
                resourceKind: "skill",
                scope: "workspace",
                baseRevision: 0,
                source: "---\nname: release-check\ndescription: 发布前检查清单\n---\n\n# 检查清单\n",
              },
              createdAt: "2026-11-22T12:00:21Z",
              updatedAt: "2026-11-22T12:00:21Z",
            },
          ],
        };
        return activeDetail;
      }
      return activeDetail;
    });

    vi.mocked(api.completeChatActionForm).mockResolvedValue({
      ...activeDetail.proposals![0],
      status: "applied",
      result: { resourceKind: "employee", resourceId: "emp-1", link: "/w/ws-1/my-ai?section=employees&employee=emp-1" },
    } as never);

    const { onPinnedChange } = renderWithShell("/w/ws-1/my-ai/agents/new");
    await screen.findByRole("heading", { name: "你想创建一位什么样的员工？", level: 2 });

    const composer = screen.getByRole("textbox");
    await user.type(composer, "创建一个发布巡检专员");
    await user.keyboard("{Enter}");

    // 阶段 1b 第一轮追问在居中容器内渲染为交互卡片，且隐去重复纯文本气泡
    await screen.findByText("需要先确认执行边界：");
    await user.click(screen.getByRole("checkbox", { name: "只读检查" }));
    await user.click(screen.getByRole("checkbox", { name: "写前确认" }));
    await user.click(screen.getByRole("button", { name: "补充 / 自定义" }));
    await user.type(screen.getByRole("textbox", { name: "补充说明" }), "附带风险评级");
    await user.click(screen.getByRole("button", { name: "提交回答" }));

    await waitFor(() => {
      expect(vi.mocked(api.sendChatMessage).mock.calls.length).toBeGreaterThanOrEqual(2);
    });
    const secondCall = vi.mocked(api.sendChatMessage).mock.calls[1];
    expect(secondCall[0]).toBe("ws-1");
    expect(secondCall[1]).toContain("只读检查；写前确认；补充：附带风险评级");
    expect(secondCall[1]).toContain('"operation":"create"');
    expect(secondCall[2]).toBe("conv-1");
    expect(secondCall[6]).toBe("assistant_chat");
    expect(secondCall[8]).toEqual({
      turnId: "turn-1",
      questionId: "q-1",
      action: "accept",
      answer: "只读检查；写前确认；补充：附带风险评级",
    });

    // 第 1 轮已回答问题收起为摘要胶囊，第 2 轮追问出现并可跳过直接生成首版草稿
    await screen.findByRole("button", { name: /问题 · 已回答/ });
    await screen.findByText("是否需要配套发布规范 Skill？");
    await user.click(screen.getByRole("button", { name: "跳过并先出初稿" }));

    // 收到首份候选后自动展开阶段 2 右侧助手面板，同一会话历史保留，左侧表单已填充
    await waitFor(() => {
      expect(document.querySelector('[data-slot="global-assistant"]')).not.toBeNull();
    });
    expect(onPinnedChange).toHaveBeenCalledWith(true);
    expect(screen.getByText("已为你起草发布巡检专员与配套 Skill 草稿。")).toBeTruthy();
    expect((screen.getByDisplayValue("发布巡检专员") as HTMLInputElement).value).toBe("发布巡检专员");

    // 验证联动子草稿 Tabs（employee -> child skill）
    const linkedNav = screen.getByRole("navigation", { name: "联动草稿" });
    expect(within(linkedNav).getByRole("tab", { name: /release-check/ })).toBeTruthy();
    await user.click(within(linkedNav).getByRole("tab", { name: /release-check/ }));
    expect(await screen.findByDisplayValue("release-check")).toBeTruthy();

    // 切回主草稿并手动修改，触发候选冲突横幅并验证「保留我的手动修改」
    await user.click(within(linkedNav).getByRole("tab", { name: /发布巡检专员/ }));
    const nameInput = await screen.findByDisplayValue("发布巡检专员");
    fireEvent.change(nameInput, { target: { value: "发布巡检专员（人工微调）" } });

    activeDetail = {
      ...activeDetail,
      proposals: [
        ...activeDetail.proposals!,
        {
          id: "draft-emp-1-rev2",
          workspaceId: "ws-1",
          userId: "user-1",
          conversationId: "conv-1",
          turnId: "turn-3",
          kind: "resource.create",
          status: "pending",
          summary: "发布巡检专员",
          revision: 1,
          payload: {
            draftId: "draft-emp-1",
            resourceKind: "employee",
            scope: "workspace",
            baseRevision: 1,
            source: "displayName: 助手新版员工名\ndescription: 新版职责\ninstructions: |\n  新版工作指令。\ncapabilityRefs: []\n",
          },
          createdAt: "2026-11-22T12:00:25Z",
          updatedAt: "2026-11-22T12:00:25Z",
        },
      ],
    };
    await act(async () => {
      client.setQueryData(["chat", "ws-1", "conv-1"], activeDetail);
    });

    await screen.findByRole("status", { name: "检测到助手生成了新版候选，而你已手动修改当前草稿" });
    await user.click(screen.getByRole("button", { name: "保留我的手动修改" }));
    expect((screen.getByDisplayValue("发布巡检专员（人工微调）") as HTMLInputElement).value).toBe("发布巡检专员（人工微调）");

    // 文案纯净度校验（绝无轮次数字与内部协议词）
    expect(FORBIDDEN_UI_COPY.test(document.body.textContent ?? "")).toBe(false);

    // 显式点击确认创建员工，提交正式保存与服务端回执校验
    await user.click(screen.getByRole("button", { name: "确认创建员工" }));
    await waitFor(() => {
      expect(colleagueApi.save).toHaveBeenCalledTimes(1);
      expect(api.completeChatActionForm).toHaveBeenCalledWith(
        "ws-1",
        "draft-emp-1",
        1,
        "resource-receipt:draft-emp-1",
        expect.objectContaining({ resourceKind: "employee", resourceId: "emp-1" }),
        undefined,
      );
    });
  }, 15_000);

  it.each([
    { entry: "/w/ws-1/my-ai/agents/new", title: "你想创建一位什么样的员工？", kind: "employee", clickOpen: false, formField: () => screen.getByLabelText("员工名称") },
    { entry: "/w/ws-1/marketplace/skill", title: "你想沉淀一项什么样的 Skill？", kind: "skill", clickOpen: true, formField: () => screen.getByLabelText("SKILL.md") },
    { entry: "/w/ws-1/marketplace/flow", title: "你想编排一条什么样的 Task Flow？", kind: "flow", clickOpen: true, formField: () => screen.getByLabelText("Flow.yaml") },
    { entry: "/w/ws-1/marketplace/worknode", title: "你想创建一个什么样的 Task Node？", kind: "worknode", clickOpen: true, formField: () => screen.getByLabelText("WorkNode.yaml") },
  ])("$kind 点击“表单自己创建”直接进入全宽表单、不自动展开右侧助手，市场模板支持胶囊切回对话创建", async ({ entry, title, kind, clickOpen, formField }) => {
    const user = userEvent.setup();
    const { onPinnedChange } = renderWithShell(entry);
    if (clickOpen) {
      await user.click(screen.getByRole("button", { name: "打开市场创建" }));
    }
    await screen.findByRole("heading", { name: title, level: 2 });

    await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
    await waitFor(() => expect(formField()).toBeTruthy());
    expect(screen.queryByRole("button", { name: "回到对话引导" })).toBeNull();
    expect(document.querySelector('[data-slot="global-assistant"]')).toBeNull();
    expect(onPinnedChange).not.toHaveBeenCalledWith(true);

    expect(screen.getByRole("tab", { name: "表单自己创建" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("tab", { name: "Assistant 对话创建" }));
    await screen.findByRole("heading", { name: title, level: 2 });
  });

  it("MCP 创建页直接展示标准创建表单，不触发两段式对话引导或自动展开 Assistant", async () => {
    const { onPinnedChange } = renderWithShell("/w/ws-1/marketplace/mcps/new");

    await screen.findByRole("heading", { name: "添加 MCP 服务", level: 1 });
    expect(screen.getByLabelText("MCP 名称")).toBeTruthy();
    expect(document.querySelector('[data-slot="resource-creation-stage-one"]')).toBeNull();
    expect(screen.queryByRole("button", { name: "回到对话引导" })).toBeNull();
    expect(document.querySelector('[data-slot="global-assistant"]')).toBeNull();
    expect(onPinnedChange).not.toHaveBeenCalledWith(true);
  });

  it("取消追问会停留在阶段 1 而不改写草稿，且 Task Flow 支持联动子 WorkNode 切换", async () => {
    const user = userEvent.setup();
    let flowDetail: ChatConversationDetail = {
      conversation: {
        id: "conv-flow-1",
        workspaceId: "ws-1",
        userId: "user-1",
        title: "创建评审流程",
        type: "assistant_chat",
        createdAt: "2026-11-22T12:00:00Z",
        updatedAt: "2026-11-22T12:00:00Z",
      },
      turns: [],
      messages: [],
      events: [],
      proposals: [],
    };
    vi.mocked(api.getChatConversation).mockImplementation(async () => flowDetail);
    vi.mocked(api.sendChatMessage).mockImplementation(async (_ws, text, _convId, _idem, _mentions, _actionMode, _convType, _refs, questionResponse) => {
      if (!questionResponse) {
        flowDetail = {
          ...flowDetail,
          turns: [makeTurn("turn-f1", "msg-fu1")],
          messages: [
            { id: "msg-fu1", conversationId: "conv-flow-1", role: "user", text, turnId: "turn-f1", createdAt: "2026-11-22T12:00:00Z" },
          ],
          events: [
            { cursor: 1, turnId: "turn-f1", sequence: 1, type: "question.requested", occurredAt: "2026-11-22T12:00:01Z", data: { id: "qf-1", message: "需要并行审核还是串行门禁？", options: ["并行审核", "串行门禁"] } },
          ],
          proposals: [],
        };
        return flowDetail;
      }
      if (questionResponse.action === "cancel") {
        flowDetail = {
          ...flowDetail,
          turns: [...(flowDetail.turns ?? []), makeTurn("turn-f2", "msg-fu2")],
          messages: [
            ...flowDetail.messages,
            { id: "msg-fu2", conversationId: "conv-flow-1", role: "user", text, turnId: "turn-f2", createdAt: "2026-11-22T12:00:05Z" },
            { id: "msg-fa2", conversationId: "conv-flow-1", role: "assistant", text: "好的，请补充你期望的流程阶段。", turnId: "turn-f2", createdAt: "2026-11-22T12:00:06Z" },
          ],
          events: [
            ...(flowDetail.events ?? []),
            { cursor: 2, turnId: "turn-f2", sequence: 1, type: "turn.accepted", occurredAt: "2026-11-22T12:00:05Z", data: { questionResponse } },
          ],
          proposals: [],
        };
        return flowDetail;
      }
      return flowDetail;
    });

    const { client: _unused } = { client };
    void _unused;
    renderWithShell("/w/ws-1/marketplace/flow");
    await user.click(screen.getByRole("button", { name: "打开市场创建" }));
    await screen.findByRole("heading", { name: "你想编排一条什么样的 Task Flow？", level: 2 });

    await user.type(screen.getByRole("textbox"), "帮我编排一条变更评审流程");
    await user.keyboard("{Enter}");
    await screen.findByText("需要并行审核还是串行门禁？");

    await user.click(screen.getByRole("button", { name: "取消" }));
    await screen.findByText("好的，请补充你期望的流程阶段。");
    expect(document.querySelector('[data-slot="global-assistant"]')).toBeNull();

    // 注入 flow 主草稿 + worknode 联动子草稿后自动切至阶段 2，并支持联动切换 Tabs
    flowDetail = {
      ...flowDetail,
      proposals: [
        {
          id: "draft-flow-1",
          workspaceId: "ws-1",
          userId: "user-1",
          conversationId: "conv-flow-1",
          turnId: "turn-f2",
          kind: "resource.create",
          status: "pending",
          summary: "change-review-flow",
          revision: 1,
          payload: {
            draftId: "draft-flow-1",
            resourceKind: "flow",
            scope: "workspace",
            baseRevision: 0,
            source: "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: change-review-flow\nspec:\n  title: 变更评审流程\n  worknodes: []\n",
          },
          createdAt: "2026-11-22T12:00:10Z",
          updatedAt: "2026-11-22T12:00:10Z",
        },
        {
          id: "draft-node-1",
          workspaceId: "ws-1",
          userId: "user-1",
          conversationId: "conv-flow-1",
          turnId: "turn-f2",
          kind: "resource.create",
          status: "pending",
          summary: "risk-check-node",
          revision: 1,
          payload: {
            draftId: "draft-node-1",
            parentDraftId: "draft-flow-1",
            resourceKind: "worknode",
            scope: "workspace",
            baseRevision: 0,
            source: "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: risk-check-node\nspec:\n  title: 风险检查节点\n  prompt: 输出只读风险评估报告。\n",
          },
          createdAt: "2026-11-22T12:00:10Z",
          updatedAt: "2026-11-22T12:00:10Z",
        },
      ],
    };
    await act(async () => {
      client.setQueryData(["chat", "ws-1", "conv-flow-1"], flowDetail);
    });

    const linkedNav = await screen.findByRole("navigation", { name: "联动草稿" });
    await user.click(within(linkedNav).getByRole("tab", { name: /risk-check-node/ }));
    expect(await screen.findByDisplayValue("risk-check-node")).toBeTruthy();
    await user.click(within(linkedNav).getByRole("tab", { name: /change-review-flow/ }));
    expect(await screen.findByDisplayValue("change-review-flow")).toBeTruthy();
  });

  it("历史追问胶囊（已回答/已拒绝）留在所属轮次与工具活动内，绝不堆积到消息流末尾", async () => {
    const user = userEvent.setup();
    const stamp = (sec: number) => `2026-11-22T12:00:${String(sec).padStart(2, "0")}Z`;
    const toolEvents = (turnId: string, baseCursor: number, baseSec: number) => [
      { cursor: baseCursor, turnId, sequence: 1, type: "tool.activity" as const, occurredAt: stamp(baseSec), data: { callId: `${turnId}-c1`, toolName: "inspect_1", status: "completed" } },
      { cursor: baseCursor + 1, turnId, sequence: 2, type: "tool.activity" as const, occurredAt: stamp(baseSec + 1), data: { callId: `${turnId}-c2`, toolName: "inspect_2", status: "completed" } },
      { cursor: baseCursor + 2, turnId, sequence: 3, type: "tool.activity" as const, occurredAt: stamp(baseSec + 2), data: { callId: `${turnId}-c3`, toolName: "inspect_3", status: "completed" } },
    ];
    let timelineDetail: ChatConversationDetail = {
      conversation: {
        id: "conv-skill-timeline",
        workspaceId: "ws-1",
        userId: "user-1",
        title: "创建 API 核查技能会话",
        type: "assistant_chat",
        createdAt: stamp(0),
        updatedAt: stamp(0),
      },
      turns: [],
      messages: [],
      events: [],
      proposals: [],
    };
    vi.mocked(api.getChatConversation).mockImplementation(async () => timelineDetail);
    vi.mocked(api.sendChatMessage).mockImplementation(async (_ws, text, _convId, _idem, _mentions, _actionMode, _convType, _refs, questionResponse) => {
      if (!questionResponse) {
        timelineDetail = {
          ...timelineDetail,
          turns: [makeTurn("turn-m1", "msg-mu1")],
          messages: [
            { id: "msg-mu1", conversationId: "conv-skill-timeline", role: "user", text, turnId: "turn-m1", createdAt: stamp(1) },
            { id: "msg-ma1", conversationId: "conv-skill-timeline", role: "assistant", text: "请选择核查方式", turnId: "turn-m1", createdAt: stamp(5) },
          ],
          events: [
            ...toolEvents("turn-m1", 1, 2),
            { cursor: 4, turnId: "turn-m1", sequence: 4, type: "question.requested", occurredAt: stamp(5), data: { id: "qm-1", message: "请选择 Skill 核查方式", options: ["OpenAPI 规范对比", "手动配置检查项"] } },
          ],
        };
        return timelineDetail;
      }
      if (questionResponse.questionId === "qm-1") {
        timelineDetail = {
          ...timelineDetail,
          turns: [...(timelineDetail.turns ?? []), makeTurn("turn-m2", "msg-mu2")],
          messages: [
            ...timelineDetail.messages,
            { id: "msg-mu2", conversationId: "conv-skill-timeline", role: "user", text, turnId: "turn-m2", createdAt: stamp(10) },
            { id: "msg-ma2", conversationId: "conv-skill-timeline", role: "assistant", text: "请提供核查输出要求", turnId: "turn-m2", createdAt: stamp(15) },
          ],
          events: [
            ...(timelineDetail.events ?? []),
            { cursor: 10, turnId: "turn-m2", sequence: 1, type: "turn.accepted", occurredAt: stamp(10), data: { questionResponse } },
            ...toolEvents("turn-m2", 11, 12),
            { cursor: 14, turnId: "turn-m2", sequence: 5, type: "question.requested", occurredAt: stamp(15), data: { id: "qm-2", message: "请提供期望的输出格式与门禁边界" } },
          ],
        };
        return timelineDetail;
      }
      timelineDetail = {
        ...timelineDetail,
        turns: [...(timelineDetail.turns ?? []), makeTurn("turn-m3", "msg-mu3")],
        messages: [
          ...timelineDetail.messages,
          { id: "msg-mu3", conversationId: "conv-skill-timeline", role: "user", text, turnId: "turn-m3", createdAt: stamp(20) },
          { id: "msg-ma3", conversationId: "conv-skill-timeline", role: "assistant", text: "已准备 Skill 可编辑候选，供你继续修改。", turnId: "turn-m3", createdAt: stamp(25) },
        ],
        events: [
          ...(timelineDetail.events ?? []),
          { cursor: 20, turnId: "turn-m3", sequence: 1, type: "turn.accepted", occurredAt: stamp(20), data: { questionResponse } },
          ...toolEvents("turn-m3", 21, 22),
        ],
        proposals: [
          {
            id: "draft-skill-timeline",
            workspaceId: "ws-1",
            userId: "user-1",
            conversationId: "conv-skill-timeline",
            turnId: "turn-m3",
            kind: "resource.create",
            status: "pending",
            summary: "api-diff-check",
            revision: 1,
            payload: {
              draftId: "draft-skill-timeline",
              resourceKind: "skill",
              scope: "workspace",
              baseRevision: 0,
              source: "---\nname: api-diff-check\ndescription: 检查 API 变更兼容性\n---\n\n# 检查步骤\n",
            },
            createdAt: stamp(25),
            updatedAt: stamp(25),
          },
        ],
      };
      return timelineDetail;
    });

    renderWithShell("/w/ws-1/marketplace/skill");
    await user.click(screen.getByRole("button", { name: "打开市场创建" }));
    await screen.findByRole("heading", { name: "你想沉淀一项什么样的 Skill？", level: 2 });

    await user.type(screen.getByRole("textbox"), "沉淀一个 API 变更核查 Skill");
    await user.keyboard("{Enter}");
    await screen.findByText("请选择 Skill 核查方式");

    await user.click(screen.getByRole("checkbox", { name: "OpenAPI 规范对比" }));
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await screen.findByText("请提供期望的输出格式与门禁边界");

    await user.click(screen.getByRole("button", { name: "跳过并先出初稿" }));
    await screen.findByText("已准备 Skill 可编辑候选，供你继续修改。");

    const assistantPanel = document.querySelector('[data-slot="global-assistant"]') as HTMLElement;
    expect(assistantPanel).not.toBeNull();
    const u1 = within(assistantPanel).getByText("沉淀一个 API 变更核查 Skill", { selector: "p" });
    const q1 = within(assistantPanel).getByRole("button", { name: /问题 · 已回答/ });
    const q2 = within(assistantPanel).getByRole("button", { name: /问题 · 已拒绝/ });
    const a3 = within(assistantPanel).getByText("已准备 Skill 可编辑候选，供你继续修改。");

    expect(q1.textContent).toContain("OpenAPI 规范对比");
    expect(q2.textContent).toContain("请提供期望的输出格式与门禁边界");
    expect(within(assistantPanel).queryByText(/我拒绝回答此问题/)).toBeNull();
    expect(u1.compareDocumentPosition(q1) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(q1.compareDocumentPosition(q2) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(q2.compareDocumentPosition(a3) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const inspect1Buttons = within(assistantPanel).getAllByRole("button", { name: "inspect_1 · 已完成" });
    expect(inspect1Buttons).toHaveLength(3);
    expect(within(assistantPanel).getAllByRole("button", { name: "inspect_3 · 已完成" })).toHaveLength(3);
    expect(inspect1Buttons[0]!.compareDocumentPosition(q1) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(q1.compareDocumentPosition(inspect1Buttons[1]!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
