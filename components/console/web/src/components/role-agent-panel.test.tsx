// @vitest-environment jsdom
import { useState } from "react";
import userEvent from "@testing-library/user-event";
import { listLogicalEnvironments, listArtifactEnvironmentTemplateReleases } from "../lib/environment-config-api";
import type { ArtifactConfigurationBinding } from "./environment-binding-select";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { RoleAgentPanel } from "./role-agent-panel";
import type { RoleAgentRecommendation } from "../lib/types";
import { getRoleContribution, getRoleMemories, getRoleMemorySettings } from "../api/role-memory";
vi.mock("../api/role-memory", () => ({
  getRoleMemories: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }),
  getRoleMemorySettings: vi.fn().mockResolvedValue({ autoLearningPaused: false, revision: 1 }),
  getRoleContribution: vi.fn().mockResolvedValue(null),
  putRoleMemory: vi.fn(),
  deleteRoleMemory: vi.fn(),
  saveRoleMemorySettings: vi.fn(),
}));
vi.mock("../lib/environment-config-api", () => ({
  listLogicalEnvironments: vi.fn().mockResolvedValue([]),
  listArtifactEnvironmentTemplateReleases: vi.fn().mockResolvedValue([]),
}));
afterEach(cleanup);
it("真实成员推荐卡直接使用个人参数，无环境或资源版本选择即可确认", async () => {
  const user = userEvent.setup();
  const decide = vi.fn();
  const recommendation = { id: "rec", status: "pending", workspaceId: "w", reason: "review", agent: { assetId: "saved-agent", releaseVersion: "0.0.0-saved.abc", displayName: "审查员", executionKind: "external_a2a", interfaceUrl: "https://{{artifact.HOST}}/a2a" } } as RoleAgentRecommendation;
  function Host() {
    const [configuration, setConfiguration] = useState<ArtifactConfigurationBinding>();
    return <RoleAgentPanel state={{ recommendations: [recommendation], sessions: [], events: [] }} configurations={{ rec: configuration }} onConfigurationChange={(_id, value) => setConfiguration(value)} onDecide={decide} onLeave={() => {}} />;
  }
  render(<Host />);
  expect(screen.getByRole("button", { name: "确认加入" }).hasAttribute("disabled")).toBe(true);
  await user.click(screen.getByRole("checkbox", { name: "使用个人参数" }));
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(screen.queryByText(/0\.0\.0-saved\.abc|请选择环境|已发布/)).toBeNull();
  expect(listLogicalEnvironments).not.toHaveBeenCalled();
  expect(listArtifactEnvironmentTemplateReleases).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "确认加入" }));
  expect(decide).toHaveBeenCalledExactlyOnceWith(recommendation, "confirmed", { environmentId: "default", artifacts: [{ kind: "agent", id: "saved-agent", version: "0.0.0-saved.abc", templateVersion: "current" }] }, undefined);
});

it.each([
  ["https://agent.example.com/a2a", false],
  ["https://{{artifact.HOST}}/a2a", true],
])("%s 按地址是否引用变量决定环境是否必需", (url, disabled) => {
  const recommendation = {
    id: "rec",
    status: "pending",
    workspaceId: "w",
    reason: "review",
    agent: {
      assetId: "a",
      releaseVersion: "1.0.0",
      displayName: "审查",
      executionKind: "external_a2a",
      interfaceUrl: url,
    },
  } as RoleAgentRecommendation;
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RoleAgentPanel
        state={{ recommendations: [recommendation], sessions: [], events: [] }}
        onConfigurationChange={() => {}}
        onDecide={() => {}}
        onLeave={() => {}}
      />
    </QueryClientProvider>,
  );
  expect(
    (screen.getByRole("button", { name: "确认加入" }) as HTMLButtonElement)
      .disabled,
  ).toBe(disabled);
});

import { fireEvent, waitFor } from "@testing-library/react";
import type { AgentRuntimeDescriptor, RoleAgentConversationState } from "../lib/types";
import { listAgentRuntimeCatalog, listChatModels } from "../lib/http-api";
vi.mock("../lib/http-api", () => ({
	listAgentRuntimeCatalog: vi.fn().mockResolvedValue([
		{ runtimeId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", adapterPackage: "codex-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Codex", agentVersion: "1", modelProtocols: ["openai-responses"] },
		{ runtimeId: "pi", requiresTokenCapacities: true, displayName: "Pi + SoL-Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "0.84.2", modelProtocols: ["openai-responses"] },
	]),
	listChatModels: vi
    .fn()
    .mockResolvedValue({
      models: [
        {
          modelRef: { gatewayId: "gateway", model: "model" },
          displayName: "兼容模型",
        },
      ],
    }),
  listMarketplaceAssets: vi.fn().mockResolvedValue([]),
  recommendRoleAgent: vi.fn(),
}));
it.each([true, false])("独立成员按身份显示，CLI 绑定和协调责任分别呈现（原生说明 %s）", (showNativeAgentInfo) => {
  const state = {
    recommendations: [],
    events: [],
    sessions: [
      {
        id: "codex-member",
        agent: {
          displayName: "测试专家",
          releaseVersion: "1.0.0",
          executionKind: "fusion_managed_role",
        },
        status: "ready",
        executionBinding: {
          runtimeId: "codex",
          gatewayId: "gateway",
          model: "model",
        },
      },
      {
        id: "claude-member",
        agent: {
          displayName: "测试专家",
          releaseVersion: "1.0.0",
          executionKind: "fusion_managed_role",
        },
        status: "working",
        executionBinding: {
          runtimeId: "claude",
          gatewayId: "gateway",
          model: "model",
        },
      },
    ],
  } as unknown as RoleAgentConversationState;
  const assign = vi.fn();
  render(
    <RoleAgentPanel
      state={state}
      runtimeId="codex"
      showNativeAgentInfo={showNativeAgentInfo}
      onAssign={assign}
      onDecide={() => {}}
      onLeave={() => {}}
    />,
  );
  expect(screen.getAllByText("测试专家")).toHaveLength(2);
  expect(screen.getByText("claude · model")).toBeTruthy();
  const buttons = screen.getAllByRole("button", { name: "让协调者安排任务" });
  fireEvent.click(buttons[0]);
  expect(assign).toHaveBeenCalledWith(state.sessions[0]);
  expect((buttons[1] as HTMLButtonElement).disabled).toBe(true);
  expect(Boolean(screen.queryByRole("region", { name: "原生子 Agent" }))).toBe(showNativeAgentInfo);
});
it.each([
  ["deepseek", "DeepSeek Harness"],
  ["codex", "目录中的 Codex"],
  ["claude", "Claude Code"],
  ["pi", "目录中的 Pi"],
  ["future-runtime", "Future Harness"],
])("主 Agent 和协作成员的 %s 名称随目录加载更新，缺项时保留 ID", (runtimeId, displayName) => {
  const props = {
    runtimeId,
    state: {
      recommendations: [], events: [],
      sessions: [{ id: "member", agent: { displayName: "测试成员", releaseVersion: "1.0.0", executionKind: "fusion_managed_role" }, status: "ready", executionBinding: { runtimeId, gatewayId: "gateway", model: "model" } }],
    } as unknown as RoleAgentConversationState,
    onDecide: vi.fn(), onLeave: vi.fn(),
  };
  const view = render(<RoleAgentPanel {...props} />);
  expect(screen.getByText(`SkyBot · ${runtimeId}`)).toBeTruthy();
  expect(screen.getByText(`${runtimeId} · model`)).toBeTruthy();
  const runtimes: AgentRuntimeDescriptor[] = [{ runtimeId, requiresTokenCapacities: runtimeId === "pi", displayName, adapterPackage: "adapter", adapterVersion: "1", acpProtocolVersion: 1, agentName: displayName, agentVersion: "1", modelProtocols: [] }];
  view.rerender(<RoleAgentPanel {...props} runtimes={runtimes} />);
  expect(screen.getByText(`SkyBot · ${displayName}`)).toBeTruthy();
  expect(screen.getByText(`${displayName} · model`)).toBeTruthy();
  view.rerender(<RoleAgentPanel {...props} runtimes={[]} />);
  expect(screen.getByText(`SkyBot · ${runtimeId}`)).toBeTruthy();
  expect(screen.getByText(`${runtimeId} · model`)).toBeTruthy();
});
it("成员卡只展示身份、运行绑定和工作状态，不回显任务或结果正文", () => {
  render(
    <RoleAgentPanel
      state={{
        recommendations: [],
        events: [],
        sessions: [
          {
            id: "failed-member",
            agent: {
              displayName: "代码审查员",
              releaseVersion: "1.0.0",
              executionKind: "fusion_managed_role",
            },
            status: "failed",
            lastInstruction: "检查 nacos-sdk-go 的缓存逻辑并输出完整报告",
            lastOutput: "这里是很长的审查报告正文，不应出现在协作成员面板中。",
            lastFailureCode: "remote executor timed out after 30 seconds",
          },
        ],
      } as unknown as RoleAgentConversationState}
      actionError="成员已离开，请刷新后重试。"
      onDecide={() => {}}
      onLeave={() => {}}
    />,
  );

  expect(screen.getByText("代码审查员")).toBeTruthy();
  expect(screen.getByText("失败")).toBeTruthy();
  expect(screen.getByRole("alert").textContent).toBe("成员已离开，请刷新后重试。");
  expect(screen.queryByText(/nacos-sdk-go/)).toBeNull();
  expect(screen.queryByText(/审查报告正文/)).toBeNull();
  expect(screen.queryByText(/remote executor timed out/)).toBeNull();
});
it("临时身份必须选择兼容运行时模型后才能确认", async () => {
  const recommendation = {
    id: "pending",
    status: "pending",
    workspaceId: "w",
    reason: "review",
    agent: {
      assetId: "",
      identitySource: "temporary",
      releaseVersion: "1.0.0",
      displayName: "审查",
      executionKind: "fusion_managed_role",
      interfaceUrl: "",
    },
  } as RoleAgentRecommendation;
  render(
    <RoleAgentPanel
      state={{ recommendations: [recommendation], sessions: [], events: [] }}
      onDecide={() => {}}
      onLeave={() => {}}
    />,
  );
  await waitFor(() =>
    expect(listChatModels).toHaveBeenCalledWith("w", "agent_session", "codex"),
  );
  expect(
    (screen.getByRole("button", { name: "确认加入" }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
  expect(screen.getByRole("combobox", { name: "成员运行时" })).toBeTruthy();
});
it("一次确认只提交仍待确认且已配置完成的成员", () => {
  const recommendations = ["开发", "测试"].map((displayName, index) => ({
    id: `pending-${index}`,
    conversationId: "c",
    workspaceId: "w",
    userId: "u",
    source: "main_agent" as const,
    reason: `${displayName}职责`,
    status: "pending" as const,
    revision: 1,
    createdAt: "2026-09-12T00:00:00Z",
    updatedAt: "2026-09-12T00:00:00Z",
    agent: {
      assetId: `asset-${index}`,
      assetName: displayName,
      displayName,
      releaseVersion: "1.0.0",
      interfaceUrl: "https://agent.example.com/a2a",
      executionKind: "external_a2a" as const,
    },
  }));
  const onConfirmAll = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RoleAgentPanel
        state={{ recommendations, sessions: [], events: [] } as unknown as RoleAgentConversationState}
        onDecide={() => {}}
        onConfirmAll={onConfirmAll}
        onLeave={() => {}}
      />
    </QueryClientProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "确认 2 位成员并开始协作" }));
  expect(onConfirmAll).toHaveBeenCalledWith([
    expect.objectContaining({ recommendation: recommendations[0] }),
    expect.objectContaining({ recommendation: recommendations[1] }),
  ]);
});
it("集中确认会等待全部待加入成员的必需运行配置", () => {
  const recommendation = {
    id: "pending-managed",
    conversationId: "c",
    workspaceId: "w",
    userId: "u",
    source: "main_agent" as const,
    reason: "开发职责",
    status: "pending" as const,
    revision: 1,
    createdAt: "2026-09-12T00:00:00Z",
    updatedAt: "2026-09-12T00:00:00Z",
    agent: {
      assetId: "developer",
      assetName: "开发",
      displayName: "开发",
      releaseVersion: "1.0.0",
      interfaceUrl: "",
      executionKind: "fusion_managed_role" as const,
    },
  };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RoleAgentPanel
        state={{ recommendations: [recommendation], sessions: [], events: [] } as unknown as RoleAgentConversationState}
        onDecide={() => {}}
        onConfirmAll={() => {}}
        onLeave={() => {}}
      />
    </QueryClientProvider>,
  );
  expect(
    (screen.getByRole("button", {
      name: "确认 1 位成员并开始协作",
    }) as HTMLButtonElement).disabled,
  ).toBe(true);
});
it("开始协作发送失败时只提供继续发送的重试", () => {
  const onRetryCollaborationStart = vi.fn();
  render(
    <RoleAgentPanel
      state={{ recommendations: [], sessions: [], events: [] } as RoleAgentConversationState}
      onDecide={() => {}}
      onLeave={() => {}}
      collaborationStartFailed
      onRetryCollaborationStart={onRetryCollaborationStart}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "重试开始协作" }));
  expect(onRetryCollaborationStart).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("button", { name: /确认.*成员并开始协作/ })).toBeNull();
});

it("有角色建议的待确认成员自动就绪，批量确认由服务端解析模型绑定", async () => {
  const first = { runtimeId: "pi", gatewayId: "gateway", model: "model" };
  const second = { ...first, runtimeId: "codex" };
  const recommendations = [first, second].map((agentBot, index) => ({ id: `rec-${index}`, workspaceId: "w", conversationId: "c", status: "pending", reason: "协作", agent: { assetId: `a-${index}`, assetName: `role-${index}`, releaseVersion: "1.0.0", displayName: `角色 ${index}`, executionKind: "fusion_managed_role", managedRole: { defaultModel: { gatewayId: agentBot.gatewayId, model: agentBot.model } } } })) as RoleAgentRecommendation[];
  const onConfirmAll = vi.fn();
  render(<RoleAgentPanel state={{ recommendations, sessions: [], events: [] }} onDecide={() => {}} onLeave={() => {}} onConfirmAll={onConfirmAll} />);
  const confirm = await screen.findByRole("button", { name: "确认 2 位成员并开始协作" });
  await waitFor(() => expect((confirm as HTMLButtonElement).disabled).toBe(false));
  expect(screen.queryByRole("combobox", { name: "成员模型" })).toBeNull();
  fireEvent.click(confirm);
  expect(onConfirmAll.mock.calls[0][0].map((item: { executionBinding: unknown }) => item.executionBinding)).toEqual([undefined, undefined]);
});

it("员工身份协作成员打开角色记忆弹窗时不请求 contribution，并使用 nested 图层", async () => {
  const user = userEvent.setup();
  vi.mocked(getRoleContribution).mockClear();
  vi.mocked(getRoleMemories).mockResolvedValue({ items: [], nextCursor: "" });
  vi.mocked(getRoleMemorySettings).mockResolvedValue({ autoLearningPaused: false, revision: 1 });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <RoleAgentPanel
        workspaceId="w"
        conversationId="c"
        state={{
          recommendations: [],
          events: [],
          sessions: [{
            id: "session-emp",
            userId: "alice",
            lastInvocationId: "inv-emp-1",
            status: "ready",
            agent: {
              assetId: "emp-copy-1",
              assetName: "employee-emp-copy-1",
              displayName: "可培养副本",
              releaseVersion: "1.0.0",
              executionKind: "fusion_managed_role",
              identitySource: "employee",
            },
          }],
        } as unknown as RoleAgentConversationState}
        onDecide={() => {}}
        onLeave={() => {}}
      />
    </QueryClientProvider>,
  );
  await user.click(screen.getByRole("button", { name: "角色记忆" }));
  const dialog = await screen.findByRole("dialog", { name: "可培养副本 · 我的记忆" });
  expect(dialog.closest('[data-slot="dialog-positioner"]')?.className).toContain("z-[130]");
  expect(getRoleContribution).not.toHaveBeenCalled();
  expect(getRoleMemories).toHaveBeenCalled();
});
