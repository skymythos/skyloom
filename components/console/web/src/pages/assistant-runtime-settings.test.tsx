// @vitest-environment jsdom

import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import * as api from "../lib/http-api";
import * as assistantRuntimeAPI from "../lib/assistant-runtime-settings-api";
import type { LLMGateway } from "../lib/types";
import { PlatformSettingsSectionPage } from "./platform-settings-pages";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";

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
vi.mock("../lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  getLLMGateways: vi.fn(),
  getPlatformLLMCredentials: vi.fn(),
  getPlatformAgentModel: vi.fn(),
  getDeveloperAgentCLIProfiles: vi.fn(),
  selectPlatformAgentModel: vi.fn(),
}));

vi.mock("../lib/assistant-runtime-settings-api", () => ({
  getAssistantRuntimeSettings: vi.fn(),
  saveAssistantRuntimeSettings: vi.fn(),
}));

const gateway: LLMGateway = {
  id: "platform",
  name: "LLM Gateway",
  baseUrl: "https://api.apigo.ai",
  protocols: ["anthropic-messages"],
  revision: 1,
  models: [
    { logicalName: "fast", modelId: "fast", providerId: "openai", protocol: "anthropic-messages", supportedProtocols: ["anthropic-messages"], pricing: {} },
    { logicalName: "pro", modelId: "pro", providerId: "openai", protocol: "anthropic-messages", supportedProtocols: ["anthropic-messages"], pricing: {} },
  ],
};

const adminIdentity = {
  userId: "admin-1",
  email: "admin@example.com",
  displayName: "Admin",
  status: "active",
  isSystemAdmin: true,
  isAdmin: true,
  platformRole: "admin",
  workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_admin" }],
};

function renderChatAgentSection() {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(
    <QueryClientProvider client={client}>
      <ConsolePreferencesProvider>
        <MemoryRouter initialEntries={["/w/ws-1/settings?section=platform-chat-agent"]}>
          <PlatformSettingsSectionPage
            section="chat-agent"
            workspaceId="ws-1"
            identity={adminIdentity as never}
            organizations={[]}
          />
        </MemoryRouter>
      </ConsolePreferencesProvider>
    </QueryClientProvider>,
  );
  return { client, notify };
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.getCurrentIdentity).mockResolvedValue(adminIdentity as never);
  vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "platform", configured: true, revision: 1 }]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue({ gatewayId: "platform", model: "fast", revision: 2, updatedBy: "admin-1", updatedAt: "2026-12-05T00:00:00Z" });
  vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue([]);
  vi.mocked(api.selectPlatformAgentModel).mockResolvedValue({ gatewayId: "platform", model: "pro", revision: 3, updatedBy: "admin-1", updatedAt: "2026-12-05T00:01:00Z" });
  vi.mocked(assistantRuntimeAPI.getAssistantRuntimeSettings).mockResolvedValue({
    turnTimeoutMinutes: 15,
    defaultMinutes: 15,
    minMinutes: 1,
    maxMinutes: 60,
    revision: 0,
  });
  vi.mocked(assistantRuntimeAPI.saveAssistantRuntimeSettings).mockImplementation(async ({ turnTimeoutMinutes, expectedRevision }) => ({
    turnTimeoutMinutes,
    defaultMinutes: 15,
    minMinutes: 1,
    maxMinutes: 60,
    revision: expectedRevision + 1,
    updatedBy: "admin-1",
    updatedAt: "2026-12-05T00:01:00Z",
  }));
});

afterEach(() => {
  cleanup();
  localStorage.removeItem("fusion-language");
});

describe("PlatformSettingsSectionPage chat-agent timeout configuration", () => {
  it("在真实平台设置父子组合中展示默认 15 分钟超时、支持单独保存并仅保留一个保存按钮", async () => {
    const user = userEvent.setup();
    const { notify } = renderChatAgentSection();

    const input = await screen.findByLabelText("单轮执行超时（分钟）");
    await waitFor(() => expect((input as HTMLInputElement).value).toBe("15"));

    // 真实父子组合：只有一个页面标题和一个主保存按钮
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    const footer = document.querySelector('[data-slot="chat-agent-save-footer"]') as HTMLElement;
    const saveButton = within(footer).getByRole("button", { name: "保存配置" });
    expect((saveButton as HTMLButtonElement).disabled).toBe(true);

    // 越界输入被阻止提交并显示校验提示
    await user.clear(input);
    await user.type(input, "61");
    expect(screen.getByText("请输入 1 至 60 之间的整数分钟数。")).toBeTruthy();
    expect((saveButton as HTMLButtonElement).disabled).toBe(true);

    // 合法值可单独保存超时，不触发模型保存接口
    await user.clear(input);
    await user.type(input, "25");
    expect((saveButton as HTMLButtonElement).disabled).toBe(false);
    await user.click(saveButton);

    await waitFor(() => {
      expect(assistantRuntimeAPI.saveAssistantRuntimeSettings).toHaveBeenCalledWith({
        turnTimeoutMinutes: 25,
        expectedRevision: 0,
      });
    });
    expect(api.selectPlatformAgentModel).not.toHaveBeenCalled();
    expect(notify.success).toHaveBeenCalledTimes(1);
    await waitFor(() => expect((saveButton as HTMLButtonElement).disabled).toBe(true));
  });

  it("版本冲突时原位报错并保留未保存草稿，不提示保存成功", async () => {
    vi.mocked(assistantRuntimeAPI.saveAssistantRuntimeSettings).mockRejectedValueOnce(
      new ApiClientError(409, "assistant_runtime_settings.revision_conflict", "conflict", {}),
    );
    const user = userEvent.setup();
    const { notify } = renderChatAgentSection();

    const input = await screen.findByLabelText("单轮执行超时（分钟）");
    await waitFor(() => expect((input as HTMLInputElement).value).toBe("15"));
    await user.clear(input);
    await user.type(input, "20");
    await user.click(screen.getByRole("button", { name: "保存配置" }));

    expect(await screen.findByText("单轮执行超时配置已被其他人修改，请刷新后重试。")).toBeTruthy();
    expect((input as HTMLInputElement).value).toBe("20");
    expect(notify.success).not.toHaveBeenCalled();
  });

  it("支持在平台设置中选择独立智能审批轻量模型并恢复跟随主模型", async () => {
    vi.mocked(assistantRuntimeAPI.saveAssistantRuntimeSettings).mockImplementation(async ({ turnTimeoutMinutes, smartApprovalModel, expectedRevision }) => ({
      turnTimeoutMinutes,
      smartApprovalModel: smartApprovalModel ?? undefined,
      defaultMinutes: 15,
      minMinutes: 1,
      maxMinutes: 60,
      revision: expectedRevision + 1,
      updatedBy: "admin-1",
      updatedAt: "2026-12-05T00:01:00Z",
    }));
    const user = userEvent.setup();
    renderChatAgentSection();

    const trigger = await screen.findByRole("combobox", { name: "智能审批独立轻量模型" });
    await waitFor(() => expect(trigger.textContent).toContain("跟随当前会话主模型（默认）"));

    await user.click(trigger);
    await user.click(await screen.findByRole("option", { name: /fast · LLM Gateway/ }));
    const footer = document.querySelector('[data-slot="chat-agent-save-footer"]') as HTMLElement;
    const saveButton = within(footer).getByRole("button", { name: "保存配置" });
    expect((saveButton as HTMLButtonElement).disabled).toBe(false);
    await user.click(saveButton);

    await waitFor(() => {
      expect(assistantRuntimeAPI.saveAssistantRuntimeSettings).toHaveBeenCalledWith({
        turnTimeoutMinutes: 15,
        smartApprovalModel: { gatewayId: "platform", model: "fast" },
        expectedRevision: 0,
      });
    });

    await user.click(trigger);
    await user.click(await screen.findByRole("option", { name: "跟随当前会话主模型（默认）" }));
    await user.click(saveButton);
    await waitFor(() => {
      expect(assistantRuntimeAPI.saveAssistantRuntimeSettings).toHaveBeenLastCalledWith({
        turnTimeoutMinutes: 15,
        expectedRevision: 1,
      });
    });
  });

  it("初始化引导模式下不展示超时字段且不请求超时配置接口", async () => {
    const client = createQueryClient();
    client.setDefaultOptions({ queries: { retry: false } });
    render(
      <QueryClientProvider client={client}>
        <ConsolePreferencesProvider>
          <MemoryRouter>
            <LLMGatewaySettingsPage embedded mode="onboarding" section="chat-agent" />
          </MemoryRouter>
        </ConsolePreferencesProvider>
      </QueryClientProvider>,
    );

    await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" });
    expect(screen.queryByLabelText("单轮执行超时（分钟）")).toBeNull();
    expect(assistantRuntimeAPI.getAssistantRuntimeSettings).not.toHaveBeenCalled();
  });
});
