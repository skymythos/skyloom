// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { createMemoryRouter, Outlet, RouterProvider, useLocation } from "react-router-dom";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";
import { createQueryClient } from "../lib/query-feedback";
import { configureDeveloperAgentCLIProfile, discoverLLMGatewayModels, getDeveloperAgentCLIProfiles, getLLMGateways, getPlatformAgentModel, getPlatformLLMCredentials, saveLLMGateway, selectPlatformAgentModel, setPlatformLLMCredential } from "../lib/http-api";
import { getMemoryDistillation } from "../lib/memory-distillation-api";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";

vi.mock("../lib/llm-gateway-key-management-api", () => ({
  getKeyManagement: vi.fn().mockImplementation(async (gatewayId: string) => ({ gatewayId, enabled: false, configured: false, revision: 0, ready: 0, pending: 0, failed: 0 })),
  saveKeyManagement: vi.fn(),
  verifyKeyManagement: vi.fn(),
}));

vi.mock("../lib/memory-distillation-api", () => ({
  getMemoryDistillation: vi
    .fn()
    .mockResolvedValue({
      enabled: false,
      revision: 0,
      source: "native",
      status: "disabled",
    }),
  saveMemoryDistillation: vi.fn(),
}));

vi.mock("../lib/assistant-runtime-settings-api", () => ({
  getAssistantRuntimeSettings: vi
    .fn()
    .mockResolvedValue({
      turnTimeoutMinutes: 15,
      defaultMinutes: 15,
      minMinutes: 1,
      maxMinutes: 60,
      revision: 0,
    }),
  saveAssistantRuntimeSettings: vi.fn(),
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
  getCurrentIdentity: vi
    .fn()
    .mockResolvedValue({
      userId: "admin-1",
      email: "admin@example.com",
      displayName: "Admin",
      status: "active",
      isSystemAdmin: true,
      isAdmin: true,
      platformRole: "admin",
      workspaceMemberships: [],
    }),
  getLLMGateways: vi.fn().mockResolvedValue([]),
  getPlatformAgentModel: vi.fn().mockResolvedValue(null),
  getPlatformLLMCredentials: vi
    .fn()
    .mockResolvedValue([
      { gatewayId: "openai-prod", configured: true, revision: 3 },
    ]),
  getDeveloperAgentCLIProfiles: vi.fn().mockResolvedValue([]),
  configureDeveloperAgentCLIProfile: vi.fn(),
  discoverLLMGatewayModels: vi.fn(),
  saveLLMGateway: vi.fn(),
  selectPlatformAgentModel: vi.fn(),
  setPlatformLLMCredential: vi.fn(),
}));

const configuredGateway = {
  id: "openai-prod",
  name: "OpenAI production",
  baseUrl: "https://gateway.example.com/v1",
  protocols: ["openai-responses" as const],
  models: [
    { logicalName: "coding", providerId: "openai", modelId: "gpt-5.6-sol", protocol: "openai-responses" as const, supportedProtocols: ["openai-responses" as const], contextWindowTokens: 16_000, maxOutputTokens: 4_096, pricing: { inputUsdPerMillion: 9 } },
    { logicalName: "fast", providerId: "openai", modelId: "gpt-5.6-luna", protocol: "openai-responses" as const, supportedProtocols: ["openai-responses" as const], contextWindowTokens: 16_000, maxOutputTokens: 4_096, pricing: {} },
  ],
  revision: 4,
};

function renderPage(mode?: "settings" | "onboarding", section?: "gateway" | "chat-agent" | "memory" | "agent-cli") {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const queryClient = createQueryClient({ notify });
  queryClient.setDefaultOptions({ queries: { retry: false } });
  const view = render(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded mode={mode} section={section} /></QueryClientProvider>);
  return { ...view, queryClient, notify };
}

async function openGatewayEditor(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByLabelText("LLM Gateway Key");
  if (!screen.queryByLabelText("LLM Gateway 地址")) await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
}

async function addCatalogModel(user: ReturnType<typeof userEvent.setup>, modelId: string) {
  const inline = screen.queryByRole("button", { name: "读取模型" });
  await user.click(inline ?? screen.getByRole("button", { name: "添加模型" }));
  await user.click(await screen.findByRole("checkbox", { name: `选择候选模型 ${modelId}` }));
  if (inline) await openAdvanced(user, modelId);
  else await user.click(screen.getByRole("button", { name: "添加已选 1 个模型" }));
}

async function refreshCatalog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "添加模型" }));
  await screen.findByLabelText("手动模型 ID");
  await user.click(screen.getByRole("button", { name: "返回已选模型" }));
}

async function openAdvanced(user: ReturnType<typeof userEvent.setup>, modelId: string) {
  const trigger = await screen.findByRole("button", { name: `编辑模型 ${modelId}` });
  if (trigger.getAttribute("aria-expanded") !== "true") await user.click(trigger);
}

async function chooseProtocol(user: ReturnType<typeof userEvent.setup>, modelId: string, label = "OpenAI Responses") {
  const checkbox = screen.getByRole("checkbox", { name: `模型 ${modelId} 支持 ${label}` });
  if (checkbox.getAttribute("aria-checked") !== "true") await user.click(checkbox);
}

afterEach(() => {
  cleanup();
  vi.mocked(getMemoryDistillation).mockReset();
  vi.mocked(getMemoryDistillation).mockResolvedValue({
    enabled: false,
    revision: 0,
    source: "native",
    status: "disabled",
  });
  vi.mocked(getLLMGateways).mockResolvedValue([]);
  vi.mocked(getPlatformAgentModel).mockResolvedValue(null);
  vi.mocked(getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "openai-prod", configured: true, revision: 3 }]);
  vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([]);
  vi.mocked(discoverLLMGatewayModels).mockReset();
  vi.mocked(saveLLMGateway).mockReset();
  vi.mocked(selectPlatformAgentModel).mockReset();
  vi.mocked(setPlatformLLMCredential).mockReset();
  vi.mocked(configureDeveloperAgentCLIProfile).mockReset();
});

describe("LLMGatewaySettingsPage", () => {
  it("自建网关的品牌覆盖即时预览、独立保存并可清空恢复自动", async () => {
    const gateway = { ...configuredGateway, models: [{ ...configuredGateway.models[0], modelId: "private-model" }] };
    vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway: saved }) => ({ ...saved, revision: 5 }));
    const user = userEvent.setup();
    const view = renderPage();
    const invalidations = vi.spyOn(view.queryClient, "invalidateQueries");
    await openGatewayEditor(user);
    const row = screen.getByRole("row", { name: "模型 private-model 配置" });
    expect(row.querySelector('[data-slot="model-icon"]')?.getAttribute("data-brand")).toBe("generic");
    await openAdvanced(user, "private-model");
    const field = screen.getByRole("combobox", { name: "模型 private-model 图标" });
    await user.click(field);
    await user.click(screen.getByRole("option", { name: "Claude" }));
    expect(row.querySelector('[data-slot="model-icon"]')?.getAttribute("data-brand")).toBe("claude");
    expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
    expect(saveLLMGateway).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    for (const key of ["chat-models", "managed-role-default-models", "task-composer-models", "thread-models"]) {
      expect(invalidations).toHaveBeenCalledWith({ queryKey: [key] });
    }
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0]).toMatchObject({ modelId: "private-model", iconBrand: "claude", providerId: "openai" });
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0].supportedProtocols).toEqual(["openai-responses"]);
    view.unmount();
    vi.mocked(getLLMGateways).mockResolvedValue([{ ...gateway, revision: 5, models: [{ ...gateway.models[0], iconBrand: "claude" }] }]);
    renderPage();
    await openGatewayEditor(user);
    await openAdvanced(user, "private-model");
    expect(screen.getByRole("combobox", { name: "模型 private-model 图标" }).textContent).toContain("Claude");
    await user.click(screen.getByRole("combobox", { name: "模型 private-model 图标" }));
    await user.click(screen.getByRole("option", { name: "自动识别" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledTimes(2));
    expect(vi.mocked(saveLLMGateway).mock.calls[1][0].gateway.models[0].iconBrand).toBeUndefined();
  });
  it("模型无需默认 CLI 即可保存，payload 不再携带两个旧默认字段", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([{ ...configuredGateway, models: [{ ...configuredGateway.models[0], defaultRuntimeId: "codex" }, configuredGateway.models[1]] }]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([
      { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex", supportedProtocols: ["openai-responses"], enabled: false, revision: 0, status: "disabled" },
      { cliId: "pi", requiresTokenCapacities: true, displayName: "Pi", supportedProtocols: ["openai-responses"], enabled: false, revision: 0, status: "disabled" },
    ]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    const row = screen.getByRole("row", { name: "模型 gpt-5.6-sol 配置" });
    expect(row.querySelector('[data-slot="model-icon"]')?.getAttribute("data-brand")).toBe("openai");
    expect(row.textContent).toContain("Codex");
    expect(row.textContent).toContain("Pi");
    await user.click(screen.getByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    expect(screen.queryByRole("combobox", { name: /默认 CLI|协议/ })).toBeNull();
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输出价格" }), "2");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    const saved = vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0];
    expect(saved).not.toHaveProperty("defaultRuntimeId");
    expect(saved).not.toHaveProperty("protocol");
    expect(saved.supportedProtocols).toEqual(["openai-responses"]);
    expect(configureDeveloperAgentCLIProfile).not.toHaveBeenCalled();
  });
  it("模型可保存优先运行器且不恢复旧默认 CLI", async () => {
    const gateway = {
      ...configuredGateway,
      protocols: ["openai-responses" as const, "anthropic-messages" as const],
      models: [{ ...configuredGateway.models[0], supportedProtocols: ["openai-responses" as const, "anthropic-messages" as const], preferredRuntimeId: "codex" }, configuredGateway.models[1]],
    };
    vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([
      { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex", supportedProtocols: ["openai-responses"], enabled: true, revision: 0, status: "available" },
      { cliId: "claude", requiresTokenCapacities: false, displayName: "Claude", supportedProtocols: ["anthropic-messages"], enabled: true, revision: 0, status: "available" },
    ]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway: saved }) => ({ ...saved, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await openAdvanced(user, "gpt-5.6-sol");
    const preferred = screen.getByRole("combobox", { name: "模型 gpt-5.6-sol 优先运行器" });
    expect(preferred.textContent).toContain("Codex");
    await user.click(preferred);
    await user.click(await screen.findByRole("option", { name: "Claude" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    const saved = vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0];
    expect(saved.preferredRuntimeId).toBe("claude");
    expect(saved).not.toHaveProperty("defaultRuntimeId");
  });
  it("选择优先运行器或点击配置区不改变已启用模型集合", async () => {
    const gateway = {
      ...configuredGateway,
      protocols: ["openai-responses" as const, "anthropic-messages" as const],
      models: [{ ...configuredGateway.models[0], supportedProtocols: ["openai-responses" as const, "anthropic-messages" as const] }, configuredGateway.models[1]],
    };
    vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([
      { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex", supportedProtocols: ["openai-responses"], enabled: true, revision: 0, status: "available" },
      { cliId: "claude", requiresTokenCapacities: false, displayName: "Claude", supportedProtocols: ["anthropic-messages"], enabled: true, revision: 0, status: "available" },
    ]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway: saved }) => ({ ...saved, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    const row = screen.getByRole("row", { name: "模型 gpt-5.6-sol 配置" });
    await user.click(within(row).getByText("gpt-5.6-sol"));
    await user.click(row);
    expect(screen.getAllByRole("row", { name: /模型 .* 配置/ })).toHaveLength(2);
    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(screen.getByRole("combobox", { name: "模型 gpt-5.6-sol 优先运行器" }));
    await user.click(await screen.findByRole("option", { name: "Claude" }));
    await user.click(screen.getByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    expect(screen.getAllByRole("row", { name: /模型 .* 配置/ })).toHaveLength(2);
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models.map((model) => model.modelId)).toEqual(["gpt-5.6-sol", "gpt-5.6-luna"]);
  });
  it("优先运行器容量不兼容时提示并阻止保存", async () => {
    const gateway = {
      ...configuredGateway,
      models: [{ ...configuredGateway.models[0], supportedProtocols: ["openai-chat-completions" as const], contextWindowTokens: 16_000, maxOutputTokens: undefined, preferredRuntimeId: "pi" }, configuredGateway.models[1]],
    };
    vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([
      { cliId: "pi", requiresTokenCapacities: true, displayName: "Pi", supportedProtocols: ["openai-chat-completions"], enabled: true, revision: 0, status: "available" },
    ]);
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await openAdvanced(user, "gpt-5.6-sol");
    expect(await screen.findByText("当前优先运行器与模型协议或容量不兼容，请重新选择。")).toBeTruthy();
    expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  });
  it("Memory 视图单独显示提炼配置，离开后保留挂载", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="memory" /></QueryClientProvider>);
    const toggle = await screen.findByRole("switch", { name: "启用 Memory 自动提炼" });
    await waitFor(() => expect(toggle.hasAttribute("disabled")).toBe(false));
    await user.click(toggle);
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="gateway" /></QueryClientProvider>);
    expect(getMemoryDistillation).toHaveBeenCalledOnce();
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="memory" /></QueryClientProvider>);
    expect(screen.getByRole("switch", { name: "启用 Memory 自动提炼" }).getAttribute("aria-checked")).toBe("true");
  });

  it.each(["loading", "error"])("Memory 草稿在 Gateway %s 状态往返后仍保留", async (state) => {
    if (state === "loading") vi.mocked(getLLMGateways).mockImplementation(() => new Promise(() => {}));
    else vi.mocked(getLLMGateways).mockRejectedValue(new Error("gateway unavailable"));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="memory" /></QueryClientProvider>);
    const user = userEvent.setup();
    const toggle = await screen.findByRole("switch", { name: "启用 Memory 自动提炼" });
    await waitFor(() => expect(toggle.hasAttribute("disabled")).toBe(false));
    await user.click(toggle);
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="gateway" /></QueryClientProvider>);
    if (state === "loading") expect(await screen.findByText("正在验证管理员身份…")).toBeTruthy();
    else await waitFor(() => expect(within(document.querySelector('[data-slot="gateway-view"]') as HTMLElement).getByText("无法读取 LLM Gateway 配置，请稍后重试。")).toBeTruthy());
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="memory" /></QueryClientProvider>);
    expect(screen.getByRole("switch", { name: "启用 Memory 自动提炼" }).getAttribute("aria-checked")).toBe("true");
  });

  it("直接显示已保存连接、只写凭据状态与已选模型", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: configuredGateway.id, configured: true, revision: 3 }]);
    renderPage();
    expect((await screen.findByLabelText("LLM Gateway 地址") as HTMLInputElement).value).toBe(configuredGateway.baseUrl);
    expect(await screen.findByText("已配置 · Key 不展示")).toBeTruthy();
    expect(screen.getByRole("row", { name: "模型 gpt-5.6-sol 配置" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "修改配置" })).toBeNull();
    expect(screen.queryByRole("button", { name: "选择候选模型 gpt-5.6-sol" })).toBeNull();
  });
  it("把目录刷新作为逐项建议，不覆盖已启用模型的人工配置", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: configuredGateway.id, configured: true, revision: 3 }]);
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "gpt-5.6-sol", supportedProtocols: ["anthropic-messages"], contextWindowTokens: 200_000, maxOutputTokens: 16_384, pricing: { inputUsdPerMillion: 1 } }]);
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await refreshCatalog(user);
    await user.click(await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    expect(screen.getByRole("checkbox", { name: "模型 gpt-5.6-sol 支持 OpenAI Responses" }).getAttribute("aria-checked")).toBe("true");
    expect((screen.getByRole("spinbutton", { name: "模型 gpt-5.6-sol 上下文容量" }) as HTMLInputElement).value).toBe("16000");
    expect((screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输入价格" }) as HTMLInputElement).value).toBe("9");
    await user.click(screen.getByRole("button", { name: /目录建议/ }));
    expect(screen.getByText(/当前 16,000 · 建议 200,000/)).toBeTruthy();
    expect(screen.getByText(/当前 9 · 建议 1/)).toBeTruthy();
    expect(saveLLMGateway).not.toHaveBeenCalled();
  });

  it("通用目录只返回模型 ID 时保持未配置，补齐协议和容量后才允许保存并启用", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "team-reasoner" }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 1 }));
    vi.mocked(setPlatformLLMCredential).mockResolvedValue({ gatewayId: "platform", configured: true, revision: 1 });
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://gateway.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "gateway-secret");
    await addCatalogModel(user, "team-reasoner");
    expect(screen.getByText("未保存")).toBeTruthy();
    expect(screen.getByText("请至少选择一种支持协议。")).toBeTruthy();
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    await chooseProtocol(user, "team-reasoner");
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    await openAdvanced(user, "team-reasoner");
    await user.type(screen.getByRole("spinbutton", { name: "模型 team-reasoner 上下文容量" }), "128000");
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByRole("spinbutton", { name: "模型 team-reasoner 最大输出能力" }), "16000");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ baseUrl: "https://gateway.example.com/v1", models: [expect.objectContaining({ modelId: "team-reasoner", supportedProtocols: ["openai-responses"] })] }), expectedRevision: 0 });
    expect(setPlatformLLMCredential).toHaveBeenCalledWith({ gatewayId: "platform", apiKey: "gateway-secret", expectedRevision: 0 });
  });

  it("支持逐项采用目录建议，未采用字段保持原值", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: configuredGateway.id, configured: true, revision: 3 }]);
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "gpt-5.6-sol", contextWindowTokens: 200_000, maxOutputTokens: 32_768 }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await refreshCatalog(user);
    await user.click(await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(screen.getByRole("button", { name: /目录建议/ }));
    const change = screen.getByText(/当前 16,000 · 建议 200,000/).parentElement?.parentElement;
    await user.click(within(change!).getByRole("button", { name: "采用此项" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0]).toMatchObject({ contextWindowTokens: 200_000 });
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0].maxOutputTokens).toBe(4_096);
  });

  it("视图内切换后保留未保存 Gateway Key 草稿", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="gateway" /></QueryClientProvider>);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("LLM Gateway Key"), "unsaved-secret");
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="chat-agent" /></QueryClientProvider>);
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="gateway" /></QueryClientProvider>);
    expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("unsaved-secret");
  });

  it("移除仍被用途引用的模型时转到用途视图并保留模型", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformAgentModel).mockResolvedValue({ gatewayId: "openai-prod", model: "coding", revision: 2, updatedBy: "admin", updatedAt: "2026-09-20T00:00:00Z" });
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await user.click(await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(screen.getAllByRole("button", { name: "移除模型 gpt-5.6-sol" })[0]);
    expect((await screen.findByRole("alert")).textContent).toContain("仍被以下用途引用");
    expect(screen.getByText("coding · openai-prod")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "返回已选模型" }));
    expect(screen.getByRole("row", { name: "模型 gpt-5.6-sol 配置" })).toBeTruthy();
  });

  it("原生记忆引擎独立调度，不阻止移除平台模型", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getMemoryDistillation).mockResolvedValue({
      enabled: true,
      revision: 2,
      source: "native",
      status: "ready",
    });
    const user = userEvent.setup();
    renderPage();
    await openGatewayEditor(user);
    await user.click(
      await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }),
    );
    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(
      screen.getAllByRole("button", { name: "移除模型 gpt-5.6-sol" })[0],
    );
    expect(screen.queryByText(/仍被以下用途引用/)).toBeNull();
    expect(screen.queryByRole("row", { name: "模型 gpt-5.6-sol 配置" })).toBeNull();
  });

  it("Gateway 已保存但 Key 保存失败时接受新 revision并允许重试", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: configuredGateway.id, configured: true, revision: 3 }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway, expectedRevision }) => ({ ...gateway, revision: expectedRevision + 1 }));
    vi.mocked(setPlatformLLMCredential).mockRejectedValueOnce(new Error("credential unavailable")).mockResolvedValueOnce({ gatewayId: configuredGateway.id, configured: true, revision: 4 });
    const user = userEvent.setup();
    const { queryClient, notify } = renderPage();
    const invalidations = vi.spyOn(queryClient, "invalidateQueries");
    await openGatewayEditor(user);
    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(screen.getByRole("combobox", { name: "模型 gpt-5.6-sol 图标" }));
    await user.click(screen.getByRole("option", { name: "Claude" }));
    await user.type(screen.getByLabelText("LLM Gateway Key"), "rotated-secret");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect((await screen.findByRole("alert")).textContent).toContain("Gateway 地址和模型已保存，但 Key 保存失败");
    expect(notify.success).not.toHaveBeenCalled();
    expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("rotated-secret");
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0].iconBrand).toBe("claude");
    for (const key of ["chat-models", "managed-role-default-models", "task-composer-models", "thread-models"]) {
      expect(invalidations).toHaveBeenCalledWith({ queryKey: [key] });
    }
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(setPlatformLLMCredential).toHaveBeenCalledTimes(2));
    expect(saveLLMGateway).toHaveBeenCalledOnce();
    expect(setPlatformLLMCredential).toHaveBeenLastCalledWith({ gatewayId: configuredGateway.id, apiKey: "rotated-secret", expectedRevision: 3 });
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  });

  it("Key 留空时沿用已保存凭据且目录查询不发送新 Key", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: configuredGateway.id, configured: true, revision: 3 }]);
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "gpt-5.6-sol" }]);
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    expect(await screen.findByPlaceholderText("已配置，留空将沿用当前 Key")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await waitFor(() => expect(discoverLLMGatewayModels).toHaveBeenCalledWith({ gatewayId: configuredGateway.id, baseUrl: configuredGateway.baseUrl, apiKey: undefined, catalogType: "custom" }));
    expect(setPlatformLLMCredential).not.toHaveBeenCalled();
  });

  it("目录拒绝 Key 时给出可恢复错误并保留输入", async () => {
    vi.mocked(discoverLLMGatewayModels).mockRejectedValue(Object.assign(new Error("private diagnostic"), { code: "llm_gateway.credentials_rejected" }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://gateway.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "rejected-key");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    expect(await screen.findByText(/凭据无效或已过期，请重新授权。/)).toBeTruthy();
    expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("rejected-key");
  });

  it("采用目录的长上下文价格并随模型保存", async () => {
    const longContext = { thresholdTokens: 272_000, inputUsdPerMillion: 8, outputUsdPerMillion: 30 };
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: configuredGateway.id, configured: true, revision: 3 }]);
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "gpt-5.6-sol", pricing: { inputUsdPerMillion: 9, longContext } }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await refreshCatalog(user);
    await user.click(await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(screen.getByRole("button", { name: /目录建议/ }));
    const change = screen.getByText("当前 无 · 建议 输入超过 272,000 tokens：输入 8 · 输出 30").parentElement?.parentElement;
    await user.click(within(change!).getByRole("button", { name: "采用此项" }));
    expect(screen.getByText("输入超过 272,000 tokens：输入 8 · 输出 30")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0].pricing).toEqual({ inputUsdPerMillion: 9, longContext });
  });

  it("修改基础价格时保留已保存的长上下文价格，清除后不再保存", async () => {
    const longContext = { thresholdTokens: 200_000, inputUsdPerMillion: 18 };
    vi.mocked(getLLMGateways).mockResolvedValue([{ ...configuredGateway, models: [{ ...configuredGateway.models[0], pricing: { inputUsdPerMillion: 9, longContext } }, configuredGateway.models[1]] }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await user.click(await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输出价格" }), "2");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0].pricing).toEqual({ inputUsdPerMillion: 9, outputUsdPerMillion: 2, longContext });
    await user.click(screen.getByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await user.click(screen.getByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(await screen.findByRole("button", { name: "清除模型 gpt-5.6-sol 的长上下文价格" }));
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输入价格" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledTimes(2));
    expect(vi.mocked(saveLLMGateway).mock.calls[1][0].gateway.models[0].pricing).toEqual({ inputUsdPerMillion: 9, outputUsdPerMillion: 2 });
  });

  it("保存五项价格和协议能力时保留未改模型并推导 Gateway 协议", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([{ ...configuredGateway, models: [{ ...configuredGateway.models[0], supportedProtocols: ["openai-responses" as const, "openai-chat-completions" as const] }, configuredGateway.models[1]] }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await user.click(await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    await user.clear(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输入价格" }));
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输入价格" }), "1.25");
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输出价格" }), "2.5");
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 推理价格" }), "3.75");
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 缓存读取价格" }), "0.1");
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 缓存写入价格" }), "0.2");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    const saved = vi.mocked(saveLLMGateway).mock.calls[0][0].gateway;
    expect(saved.models).toHaveLength(2);
    expect(saved.models[0]).toMatchObject({ supportedProtocols: ["openai-responses", "openai-chat-completions"], pricing: { inputUsdPerMillion: 1.25, outputUsdPerMillion: 2.5, reasoningUsdPerMillion: 3.75, cacheReadUsdPerMillion: 0.1, cacheWriteUsdPerMillion: 0.2 } });
    expect(saved.protocols).toEqual(["openai-responses", "openai-chat-completions"]);
  });

  it.each([
    { protocol: "anthropic-messages" as const, supportedProtocols: ["anthropic-messages" as const, "openai-responses" as const] },
    { protocol: "openai-responses" as const, supportedProtocols: ["openai-responses" as const] },
  ])("开发机 CLI 按全部支持协议展示模型并使用独立 revision 保存（$protocol）", async (capabilities) => {
    vi.mocked(getLLMGateways).mockResolvedValue([{ ...configuredGateway, models: [{ ...configuredGateway.models[0], ...capabilities }, { logicalName: "claude", providerId: "anthropic", modelId: "claude-sonnet-4", protocol: "anthropic-messages" as const, supportedProtocols: ["anthropic-messages" as const], pricing: {} }] }]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([{ cliId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", supportedProtocols: ["openai-responses"], enabled: false, revision: 2, status: "disabled" }]);
    vi.mocked(configureDeveloperAgentCLIProfile).mockResolvedValue({ cliId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", supportedProtocols: ["openai-responses"], enabled: true, gatewayId: configuredGateway.id, model: "coding", revision: 3, status: "available" });
    const user = userEvent.setup(); renderPage("settings", "agent-cli");

    await user.click(await screen.findByRole("combobox", { name: "Codex CLI 模型" }));
    expect(screen.getByRole("option", { name: /coding.*OpenAI production/ })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /claude.*OpenAI production/ })).toBeNull();
    await user.keyboard("{Enter}");
    const selector = screen.getByRole("combobox", { name: "Codex CLI 模型" });
    expect(selector.textContent).toContain("coding");
    expect(document.activeElement).toBe(selector);
    await user.click(screen.getByRole("checkbox", { name: "启用" }));
    expect(configureDeveloperAgentCLIProfile).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledWith({ cliId: "codex", enabled: true, gatewayId: configuredGateway.id, model: "coding", expectedRevision: 2 }));
  });

  it("CAS 冲突后保留模型草稿并以原 revision 重试", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(saveLLMGateway).mockRejectedValueOnce(Object.assign(new Error("private diagnostic"), { code: "llm_gateway.revision_conflict" })).mockImplementationOnce(async ({ gateway }) => ({ ...gateway, revision: 5 }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await user.click(await screen.findByRole("button", { name: "编辑模型 gpt-5.6-sol" }));
    await openAdvanced(user, "gpt-5.6-sol");
    await user.clear(screen.getByRole("spinbutton", { name: "模型 gpt-5.6-sol 上下文容量" }));
    await user.type(screen.getByRole("spinbutton", { name: "模型 gpt-5.6-sol 上下文容量" }), "200000");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect((await screen.findByRole("alert")).textContent).toContain("资源已更新");
    expect((screen.getByRole("spinbutton", { name: "模型 gpt-5.6-sol 上下文容量" }) as HTMLInputElement).value).toBe("200000");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledTimes(2));
    expect(saveLLMGateway).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 4 }));
  });

  it("保存期间冻结模型、连接和关闭动作", async () => {
    let resolveSave!: (gateway: typeof configuredGateway) => void;
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(saveLLMGateway).mockImplementation(() => new Promise((resolve) => { resolveSave = resolve as typeof resolveSave; }));
    const user = userEvent.setup(); renderPage(); await openGatewayEditor(user);
    await openAdvanced(user, "gpt-5.6-sol");
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输出价格" }), "2");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect((screen.getByLabelText("LLM Gateway 地址") as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "编辑模型 gpt-5.6-sol" }) as HTMLButtonElement).disabled).toBe(true);
    resolveSave({ ...configuredGateway, revision: 5 });
    await waitFor(() => expect((screen.getByLabelText("LLM Gateway 地址") as HTMLInputElement).disabled).toBe(false));
  });

  it("平台 Agent 模型保存继续使用独立 revision", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(selectPlatformAgentModel).mockResolvedValue({ gatewayId: "openai-prod", model: "coding", revision: 1, updatedBy: "admin-1", updatedAt: "2026-09-20T00:00:00Z" });
    const user = userEvent.setup(); renderPage("settings", "chat-agent");

    await user.click(await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" }));
    await user.click(screen.getByRole("option", { name: /coding.*OpenAI production/ }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(selectPlatformAgentModel).toHaveBeenCalledWith({ gatewayId: "openai-prod", model: "coding", expectedRevision: 0 }));
  });

  it("默认助手模型变化后更新 revision 0 自动 CLI 的未修改模型草稿", async () => {
    const gateway = {
      ...configuredGateway,
      models: [
        { logicalName: "model-a", providerId: "openai", modelId: "model-a", protocol: "openai-responses" as const, supportedProtocols: ["openai-responses" as const], pricing: {} },
        { logicalName: "model-b", providerId: "openai", modelId: "model-b", protocol: "openai-responses" as const, supportedProtocols: ["openai-responses" as const], pricing: {} },
      ],
    };
    const profileA = { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", supportedProtocols: ["openai-responses" as const], enabled: true, gatewayId: gateway.id, model: "model-a", revision: 0, status: "available" as const };
    const profileB = { ...profileA, model: "model-b" };
    vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(getPlatformAgentModel).mockResolvedValue({ gatewayId: gateway.id, model: "model-a", revision: 2, updatedBy: "admin", updatedAt: "2026-09-20T00:00:00Z" });
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValueOnce([profileA]).mockResolvedValueOnce([profileB]);
    vi.mocked(selectPlatformAgentModel).mockResolvedValue({ gatewayId: gateway.id, model: "model-b", revision: 3, updatedBy: "admin", updatedAt: "2026-09-21T00:00:00Z" });
    const user = userEvent.setup();
    const { queryClient } = renderPage("settings", "chat-agent");
    const invalidateQueries = vi.spyOn(queryClient, "invalidateQueries");


    await user.click(await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" }));
    await user.click(screen.getByRole("option", { name: /model-b.*OpenAI production/ }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(invalidateQueries).toHaveBeenCalledWith(expect.objectContaining({ queryKey: ["admin", "developer-agent-cli-profiles"] })));
    await waitFor(() => expect(queryClient.getQueryData(["admin", "developer-agent-cli-profiles"])).toEqual([profileB]));
    await user.keyboard("{Escape}");


    await waitFor(() => expect(screen.getByRole("combobox", { name: "Codex CLI 模型" }).textContent).toContain("model-b"));
  });

  it("revision 0 自动 CLI 刷新绑定时保留用户未保存的模型草稿", async () => {
    const gateway = { ...configuredGateway, models: [...configuredGateway.models, { logicalName: "review", providerId: "openai", modelId: "gpt-5.6-astra", protocol: "openai-responses" as const, supportedProtocols: ["openai-responses" as const], pricing: {} }] };
    const profileA = { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", supportedProtocols: ["openai-responses" as const], enabled: true, gatewayId: gateway.id, model: "coding", revision: 0, status: "available" as const };
    const profileB = { ...profileA, model: "review" };
    vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([profileA]);
    const user = userEvent.setup();
    const { queryClient } = renderPage();


    await user.click(await screen.findByRole("combobox", { name: "Codex CLI 模型" }));
    await user.click(screen.getByRole("option", { name: /fast.*OpenAI production/ }));
    queryClient.setQueryData(["admin", "developer-agent-cli-profiles"], [profileB]);

    await waitFor(() => expect(screen.getByRole("combobox", { name: "Codex CLI 模型" }).textContent).toContain("fast"));
  });

  it("自动 CLI 绑定不阻止移除未被平台默认模型使用的模型", async () => {
    const automaticProfile = { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", supportedProtocols: ["openai-responses" as const], enabled: true, gatewayId: configuredGateway.id, model: "coding", revision: 0, status: "available" as const };
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(getPlatformAgentModel).mockResolvedValue({ gatewayId: configuredGateway.id, model: "fast", revision: 2, updatedBy: "admin", updatedAt: "2026-09-20T00:00:00Z" });
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([automaticProfile]);
    const user = userEvent.setup();

    renderPage("onboarding");
    await openGatewayEditor(user);
    await user.click(await screen.findByRole("checkbox", { name: "选择候选模型 gpt-5.6-sol" }));

    expect(screen.getByRole("checkbox", { name: "选择候选模型 gpt-5.6-sol" }).getAttribute("aria-checked")).toBe("false");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("服务端刷新不覆盖未保存的 Gateway 草稿", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 6 }));
    const { queryClient } = renderPage();
    const user = userEvent.setup();
    const url = await screen.findByLabelText("LLM Gateway 地址");
    await user.clear(url);
    await user.type(url, "https://draft.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "draft-key");
    queryClient.setQueryData(["admin", "llm-gateways"], [{ ...configuredGateway, baseUrl: "https://remote.example.com/v1", revision: 5 }]);
    expect((screen.getByLabelText("LLM Gateway 地址") as HTMLInputElement).value).toBe("https://draft.example.com/v1");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 4 })));
  });

  it("无编辑时接纳服务端新版本并用新 revision 保存", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 6 }));
    const { queryClient } = renderPage();
    const user = userEvent.setup();
    expect((await screen.findByLabelText("LLM Gateway 地址") as HTMLInputElement).value).toBe(configuredGateway.baseUrl);
    queryClient.setQueryData(["admin", "llm-gateways"], [{ ...configuredGateway, baseUrl: "https://remote.example.com/v1", revision: 5 }]);
    await waitFor(() => expect((screen.getByLabelText("LLM Gateway 地址") as HTMLInputElement).value).toBe("https://remote.example.com/v1"));
    expect(within(document.querySelector('[data-slot="gateway-save-footer"]') as HTMLElement).getByText(/无未保存的修改/)).toBeTruthy();
    await user.type(screen.getByLabelText("LLM Gateway Key"), "new-key");
    await openAdvanced(user, "gpt-5.6-sol");
    await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输出价格" }), "2");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 5 })));
  });

  it("Operations 不读取仅 Admin 可见的记忆提炼用途", async () => {
    const api = await import("../lib/http-api");
    vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "operations-1", displayName: "Operations", isAdmin: false, isSystemAdmin: false, platformRole: "operations", workspaceMemberships: [] });
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="gateway" /></QueryClientProvider>);
    await openGatewayEditor(user);
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="chat-agent" /></QueryClientProvider>);
    expect(await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" })).toBeTruthy();
    view.rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="agent-cli" /></QueryClientProvider>);
    expect(document.querySelector('[data-slot="agent-cli-view"]')?.classList.contains("hidden")).toBe(false);
    expect(screen.queryByRole("button", { name: "配置提炼" })).toBeNull();
    expect(getMemoryDistillation).not.toHaveBeenCalled();
  });

  it.each(["dirty", "pending"])("Operations 历史返回 Memory 拒绝页时拦截 %s Gateway 草稿", async (state) => {
    const api = await import("../lib/http-api");
    vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "operations-1", displayName: "Operations", isAdmin: false, isSystemAdmin: false, platformRole: "operations", workspaceMemberships: [] });
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    if (state === "pending") vi.mocked(saveLLMGateway).mockImplementation(() => new Promise(() => {}));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    function OpsPage() {
      const location = useLocation();
      return location.search.includes("platform-memory") ? <div>无权访问 Memory</div> : <LLMGatewaySettingsPage embedded section="gateway" />;
    }
    const router = createMemoryRouter([{ element: <QueryClientProvider client={queryClient}><SettingsDraftNavigationProvider><Outlet /></SettingsDraftNavigationProvider></QueryClientProvider>, children: [
      { path: "/w/one/settings", element: <OpsPage /> },
    ] }], { initialEntries: ["/w/one/settings?section=platform-memory", "/w/one/settings?section=platform-ai-gateway"], initialIndex: 1 });
    const user = userEvent.setup(); render(<RouterProvider router={router} />);
    if (state === "dirty") await user.type(await screen.findByLabelText("LLM Gateway Key"), "draft-key");
    else {
      await openAdvanced(user, "gpt-5.6-sol");
      await user.type(screen.getByRole("textbox", { name: "模型 gpt-5.6-sol 输出价格" }), "2");
      await user.click(screen.getByRole("button", { name: "保存配置" }));
      await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    }
    await act(async () => { await router.navigate(-1); });
    expect(await screen.findByRole("dialog", { name: state === "pending" ? "正在保存设置" : "放弃未保存的设置？" })).toBeTruthy();
    expect(router.state.location.search).toContain("platform-ai-gateway");
    expect(getMemoryDistillation).not.toHaveBeenCalled();
  });

  it("首次管理员引导隐藏 Memory 与 CLI 管理，并保留模型价格和 metadata", async () => {
    const longContext = { thresholdTokens: 128_000, inputUsdPerMillion: 4 };
    const gateway = {
      ...configuredGateway,
      models: [{ ...configuredGateway.models[0], defaultRuntimeId: "codex", maxOutputTokens: 4_096, metadata: { vendor: "apigo", reasoning: true }, pricing: { inputUsdPerMillion: 9, longContext } }],
    };
    vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway: value }) => ({ ...value, revision: 5 }));

    renderPage("onboarding");

    const user = userEvent.setup();
    await openGatewayEditor(user);
    expect(await screen.findByLabelText("LLM Gateway 地址")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Memory 自动提炼" })).toBeNull();
    expect(screen.queryByRole("button", { name: "管理 CLI" })).toBeNull();
    expect(screen.queryByRole("region", { name: "开发机 Agent CLI profiles" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: /价格/ })).toBeNull();
    expect(screen.queryByRole("spinbutton", { name: /容量/ })).toBeNull();
    expect(screen.queryByText(/revision \d+/)).toBeNull();
    expect(screen.queryByRole("tab", { name: "用途" })).toBeNull();
    expect(getMemoryDistillation).not.toHaveBeenCalled();

    await openAdvanced(user, "gpt-5.6-sol");
    await user.click(screen.getByRole("checkbox", { name: "模型 gpt-5.6-sol 支持 OpenAI Chat Completions" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0]).toMatchObject({
      metadata: { vendor: "apigo", reasoning: true },
      pricing: { inputUsdPerMillion: 9, longContext },
    });
    expect(screen.queryByRole("combobox", { name: "Assistant Agent 默认模型" })).toBeNull();
    expect(selectPlatformAgentModel).not.toHaveBeenCalled();
  });

  it("首次助手步骤单独选择已保存模型并使用独立 revision 保存", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    vi.mocked(selectPlatformAgentModel).mockResolvedValue({ gatewayId: configuredGateway.id, model: "coding", revision: 1, updatedBy: "admin", updatedAt: "2026-10-17T00:00:00Z" });
    const user = userEvent.setup();
    const { notify } = renderPage("onboarding", "chat-agent");
    const model = await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" });
    expect(screen.queryByLabelText("LLM Gateway 地址")).toBeNull();
    expect(screen.queryByRole("button", { name: "保存配置" })).toBeNull();
    expect(screen.queryByRole("button", { name: "查询模型" })).toBeNull();
    await user.click(model);
    await user.click(screen.getByRole("option", { name: /coding.*OpenAI production/ }));
    await user.click(screen.getByRole("button", { name: "保存默认模型" }));
    await waitFor(() => expect(selectPlatformAgentModel).toHaveBeenCalledWith({ gatewayId: configuredGateway.id, model: "coding", expectedRevision: 0 }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(saveLLMGateway).not.toHaveBeenCalled();
  });

  it("首次助手步骤没有已保存兼容模型时不能保存", async () => {
    renderPage("onboarding", "chat-agent");
    const model = await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" });
    expect((model as HTMLButtonElement).disabled).toBe(true);
    expect(model.textContent).toBe("没有兼容模型");
    expect((screen.getByRole("button", { name: "保存默认模型" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByLabelText("LLM Gateway Key")).toBeNull();
  });

  it("首次管理员引导复用发现、协议和价格，补齐未知容量后保存", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "team-reasoner" }]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([{ cliId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", supportedProtocols: ["openai-responses"], enabled: false, revision: 0, status: "disabled" }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 1 }));
    vi.mocked(setPlatformLLMCredential).mockResolvedValue({ gatewayId: "platform", configured: true, revision: 1 });
    const user = userEvent.setup();

    renderPage("onboarding");
    await openGatewayEditor(user);
    await user.clear(await screen.findByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://gateway.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "gateway-secret");
    await addCatalogModel(user, "team-reasoner");

    expect(screen.getAllByRole("textbox", { name: /价格/ })).toHaveLength(5);
    expect(screen.getAllByRole("spinbutton", { name: /容量|输出能力/ })).toHaveLength(2);
    await chooseProtocol(user, "team-reasoner");
    expect(screen.getByText(/可用 CLI.*Codex CLI/)).toBeTruthy();
    await user.click(screen.getByRole("checkbox", { name: "模型 team-reasoner 支持 OpenAI Chat Completions" }));
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByRole("checkbox", { name: /确认模型.*容量未知/ })).toBeNull();
    await user.type(screen.getByRole("spinbutton", { name: "模型 team-reasoner 上下文容量" }), "128000");
    await user.type(screen.getByRole("spinbutton", { name: "模型 team-reasoner 最大输出能力" }), "16000");
    await user.click(screen.getByRole("button", { name: "保存配置" }));

    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0]).toMatchObject({
      modelId: "team-reasoner",
      supportedProtocols: ["openai-responses", "openai-chat-completions"],
    });
    expect(setPlatformLLMCredential).toHaveBeenCalledWith({ gatewayId: "platform", apiKey: "gateway-secret", expectedRevision: 0 });
  });

  it("Chat Completions 仅兼容 Pi 时补齐容量后显示可用 CLI", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "team-chat-only", supportedProtocols: ["openai-chat-completions"] }]);
    vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue([{ cliId: "pi", requiresTokenCapacities: true, displayName: "pi CLI", supportedProtocols: ["openai-chat-completions"], enabled: false, revision: 0, status: "disabled" }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 1 }));
    vi.mocked(setPlatformLLMCredential).mockResolvedValue({ gatewayId: "platform", configured: true, revision: 1 });
    const user = userEvent.setup();

    renderPage("onboarding");
    await openGatewayEditor(user);
    await user.clear(await screen.findByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://gateway.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "gateway-secret");
    await addCatalogModel(user, "team-chat-only");
    await chooseProtocol(user, "team-chat-only", "OpenAI Chat Completions");

    await openAdvanced(user, "team-chat-only");
    const context = await screen.findByRole("spinbutton", { name: "模型 team-chat-only 上下文容量" });
    const output = screen.getByRole("spinbutton", { name: "模型 team-chat-only 最大输出能力" });
    expect(screen.queryByRole("checkbox", { name: /确认模型.*容量未知/ })).toBeNull();
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText(/可用 CLI.*暂无可用 CLI/)).toBeTruthy();
    await user.type(context, "128000");
    await user.type(output, "16000");
    expect(screen.getByRole("spinbutton", { name: "模型 team-chat-only 上下文容量" })).toBeTruthy();
    expect(screen.getByText(/可用 CLI.*pi CLI/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "保存配置" }));

    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledOnce());
    expect(vi.mocked(saveLLMGateway).mock.calls[0][0].gateway.models[0]).toMatchObject({
      supportedProtocols: ["openai-chat-completions"],
      contextWindowTokens: 128_000,
      maxOutputTokens: 16_000,
    });
  });

  it.each([
    { label: "被默认模型引用", unavailable: false, message: "仍被以下用途引用" },
    { label: "无法确认用途", unavailable: true, message: "暂时无法确认" },
  ])("首次管理员引导移除模型时保留$label模型", async ({ unavailable, message }) => {
    vi.mocked(getLLMGateways).mockResolvedValue([configuredGateway]);
    if (unavailable) vi.mocked(getPlatformAgentModel).mockRejectedValue(new Error("unavailable"));
    else vi.mocked(getPlatformAgentModel).mockResolvedValue({ gatewayId: configuredGateway.id, model: "coding", revision: 2, updatedBy: "admin", updatedAt: "2026-09-20T00:00:00Z" });
    const user = userEvent.setup();

    renderPage("onboarding");
    await openGatewayEditor(user);
    await user.click(await screen.findByRole("checkbox", { name: "选择候选模型 gpt-5.6-sol" }));

    expect((await screen.findByRole("alert")).textContent).toContain(message);
    expect(screen.getByRole("checkbox", { name: "选择候选模型 gpt-5.6-sol" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByRole("button", { name: "管理 CLI" })).toBeNull();
  });

  it("自定义模型缺少容量时折叠行显示待填容量提示且可用一键预设快速补齐保存", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "team-preset-model", supportedProtocols: ["openai-responses"] }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 1 }));
    vi.mocked(setPlatformLLMCredential).mockResolvedValue({ gatewayId: "platform", configured: true, revision: 1 });
    const user = userEvent.setup();
    renderPage();
    await openGatewayEditor(user);
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://gateway.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "gateway-secret");
    await addCatalogModel(user, "team-preset-model");
    await chooseProtocol(user, "team-preset-model");
    await user.click(screen.getByRole("button", { name: "编辑模型 team-preset-model" }));
    expect(screen.getByText(/待填容量/)).toBeTruthy();
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    await openAdvanced(user, "team-preset-model");
    await user.click(screen.getByRole("button", { name: "128K / 16K" }));
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(false);
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ models: [expect.objectContaining({ modelId: "team-preset-model", contextWindowTokens: 128_000, maxOutputTokens: 16_384 })] }), expectedRevision: 0 }));
  });

  it("模型缺少网关容量元数据时提供基于模型名的推荐预设、说明与可见选填定价标题", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "claude-sonnet-4-5", supportedProtocols: ["anthropic-messages"] }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 1 }));
    vi.mocked(setPlatformLLMCredential).mockResolvedValue({ gatewayId: "platform", configured: true, revision: 1 });
    const user = userEvent.setup();
    renderPage();
    await openGatewayEditor(user);
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://gateway.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "gateway-secret");
    await addCatalogModel(user, "claude-sonnet-4-5");
    await chooseProtocol(user, "claude-sonnet-4-5", "Anthropic Messages");
    await openAdvanced(user, "claude-sonnet-4-5");

    expect(screen.getByText(/上游 \/v1\/models 未返回容量上限/)).toBeTruthy();
    expect(screen.getByText("Token 定价（选填，不填写不影响模型使用 · USD / 百万 tokens）")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "推荐 200K / 32K" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ models: [expect.objectContaining({ modelId: "claude-sonnet-4-5", contextWindowTokens: 200_000, maxOutputTokens: 32_768 })] }), expectedRevision: 0 }));
  });

  it("支持保留目录发现的 inputModalities 并手工勾选/取消图片输入", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "kimi-k2.5", supportedProtocols: ["openai-responses"], contextWindowTokens: 128_000, maxOutputTokens: 16_384, inputModalities: ["text", "image"] }]);
    vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 1 }));
    vi.mocked(setPlatformLLMCredential).mockResolvedValue({ gatewayId: "platform", configured: true, revision: 1 });
    const user = userEvent.setup();
    renderPage();
    await openGatewayEditor(user);
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://gateway.example.com/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "gateway-secret");
    await addCatalogModel(user, "kimi-k2.5");
    await openAdvanced(user, "kimi-k2.5");

    const imageCheckbox = screen.getByRole("checkbox", { name: "模型 kimi-k2.5 支持图片输入" });
    expect(imageCheckbox.getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ models: [expect.objectContaining({ modelId: "kimi-k2.5", inputModalities: ["text", "image"] })] }), expectedRevision: 0 }));

    await openAdvanced(user, "kimi-k2.5");
    await user.click(screen.getByRole("checkbox", { name: "模型 kimi-k2.5 支持图片输入" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveLLMGateway).toHaveBeenNthCalledWith(2, { gateway: expect.objectContaining({ models: [expect.objectContaining({ modelId: "kimi-k2.5", inputModalities: ["text"] })] }), expectedRevision: 1 }));
  });
});
