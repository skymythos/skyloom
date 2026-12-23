// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { connectorEventsService, connectorEventsServiceSave } from "../api/generated/connector-events/connector-events";
import * as api from "../lib/http-api";
import { getKeyManagement } from "../lib/llm-gateway-key-management-api";
import * as onboarding from "../lib/onboarding-api";
import type { LLMGateway, LLMGatewayDiscoveredModel } from "../lib/types";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";
import { EmbeddingGatewaySettingsPage } from "./embedding-gateway-settings-page";
import { OnboardingPage } from "./onboarding-page";

// 保留真实页面、向导就绪计算与表单，只替换它们调用的网络边界。
vi.mock("../lib/llm-gateway-key-management-api", () => ({ getKeyManagement: vi.fn().mockResolvedValue({ enabled: false, configured: false, revision: 0, ready: 0, pending: 0, failed: 0 }), verifyKeyManagement: vi.fn(), saveKeyManagement: vi.fn() }));
vi.mock("../api/generated/connector-events/connector-events", () => ({ connectorEventsService: vi.fn(), connectorEventsServiceSave: vi.fn() }));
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
vi.mock("../lib/http-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  getLLMGateways: vi.fn(),
  getPlatformLLMCredentials: vi.fn(),
  getPlatformAgentModel: vi.fn(),
  selectPlatformAgentModel: vi.fn(),
  getDeveloperAgentCLIProfiles: vi.fn(),
  discoverLLMGatewayModels: vi.fn(),
  saveLLMGateway: vi.fn(),
  setPlatformLLMCredential: vi.fn(),
  listDevelopmentEnvironments: vi.fn(),
  listGitConnectors: vi.fn(),
  getUserGitCredentials: vi.fn(),
  listAllAvailableModels: vi.fn(),
  getUserLLMCredentials: vi.fn(),
  getEmbeddingGateways: vi.fn(),
  getEmbeddingGatewayOptions: vi.fn(),
  getPlatformEmbeddingCredentials: vi.fn(),
  listAdminGitConnectors: vi.fn(),
  listPlatformKnowledgeModels: vi.fn(),
}));
vi.mock("../lib/onboarding-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/onboarding-api")>(),
  getOnboardingState: vi.fn(),
  saveOnboardingState: vi.fn(),
  getHiddenOnboardingConnectors: vi.fn(), getOnboardingRequirements: vi.fn(),
}));

const apigoURL = "https://api.apigo.ai";
const discoveredModel: LLMGatewayDiscoveredModel = {
  modelId: "test-chat-model",
  supportedProtocols: ["openai-responses"],
  contextWindowTokens: 128_000,
  maxOutputTokens: 8_000,
};
const configuredGateway = (baseUrl = "https://team.example.test/v1"): LLMGateway => ({
  id: "platform",
  name: "LLM Gateway",
  baseUrl,
  revision: 4,
  protocols: ["openai-responses"],
  models: [{
    logicalName: discoveredModel.modelId,
    providerId: "openai",
    modelId: discoveredModel.modelId,
    protocol: "openai-responses",
    supportedProtocols: ["openai-responses"],
    contextWindowTokens: 128_000,
    maxOutputTokens: 8_000,
    pricing: {},
  }],
});

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(getKeyManagement).mockResolvedValue({ gatewayId: "platform", enabled: false, configured: false, revision: 0, ready: 0, pending: 0, failed: 0 });
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 1 } });
  vi.mocked(connectorEventsServiceSave).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 2 } });
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({
    userId: "gateway-review-admin",
    displayName: "测试管理员",
    platformRole: "admin",
    isAdmin: true,
    isSystemAdmin: true,
    workspaceMemberships: [{ workspaceId: "review" }],
  } as never);
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue(null);
  vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue([]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([discoveredModel]);
  vi.mocked(api.saveLLMGateway).mockImplementation(async ({ gateway, expectedRevision }) => ({ ...gateway, revision: expectedRevision + 1 }));
  vi.mocked(api.setPlatformLLMCredential).mockImplementation(async ({ gatewayId, expectedRevision }) => ({ gatewayId, configured: true, revision: expectedRevision + 1 }));
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(api.listGitConnectors).mockResolvedValue([]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([]);
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: "platform-embedding" } });
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([]);
  vi.mocked(api.listAdminGitConnectors).mockResolvedValue([]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue({ version: 1, revision: 1, setupCompleted: false, tourCompleted: false, tourDismissed: false });
  vi.mocked(onboarding.getHiddenOnboardingConnectors).mockResolvedValue({ ids: [] });
  vi.mocked(onboarding.getOnboardingRequirements).mockResolvedValue({ embeddingRequired: true });
});
afterEach(cleanup);

type Surface = "onboarding" | "settings" | "embedding";
async function mount(surface: Surface = "settings") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const initial = surface === "onboarding" ? "/w/review/onboarding?step=platform-llm" : "/settings";
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[initial]}><Routes>
    <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
    <Route path="/settings" element={surface === "embedding" ? <EmbeddingGatewaySettingsPage embedded /> : <LLMGatewaySettingsPage embedded />} />
  </Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByLabelText(surface === "embedding" ? "Header Value" : "LLM Gateway Key");
  return { user: userEvent.setup(), client };
}

function saveButton() {
  return screen.getByRole("button", { name: "保存配置" });
}

async function addDiscoveredModel(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "添加模型" }));
  await user.click(await screen.findByRole("checkbox", { name: `选择候选模型 ${discoveredModel.modelId}` }));
  await user.click(screen.getByRole("button", { name: "添加已选 1 个模型" }));
}

describe("LLM Gateway 连接方式的真实页面组合", () => {
  it("设置页保留独立保存入口", async () => {
    const { user } = await mount();
    expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-apigo-key");
    await addDiscoveredModel(user);
    await user.click(saveButton());
    await waitFor(() => expect(api.setPlatformLLMCredential).toHaveBeenCalledExactlyOnceWith({ gatewayId: "platform", apiKey: "test-apigo-key", expectedRevision: 0 }));
  });

  it("向导一次保存依次写入网关与 Key，再检查就绪并进入助手步骤", async () => {
    let gatewaySaved = false;
    let keySaved = false;
    vi.mocked(api.saveLLMGateway).mockImplementation(async ({ gateway, expectedRevision }) => {
      gatewaySaved = true;
      vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, revision: expectedRevision + 1 }]);
      return { ...gateway, revision: expectedRevision + 1 };
    });
    vi.mocked(api.setPlatformLLMCredential).mockImplementation(async ({ gatewayId, expectedRevision }) => {
      expect(gatewaySaved).toBe(true);
      keySaved = true;
      const credential = { gatewayId, configured: true, revision: expectedRevision + 1 };
      vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([credential]);
      return credential;
    });
    const { user } = await mount("onboarding");
    expect(screen.getAllByRole("button", { name: "保存并继续" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "保存配置" })).toBeNull();
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-apigo-key");
    await user.click(screen.getByRole("button", { name: "读取模型" }));
    await user.click(await screen.findByRole("checkbox", { name: `选择候选模型 ${discoveredModel.modelId}` }));
    expect(screen.getByRole("button", { name: `编辑模型 ${discoveredModel.modelId}` }).getAttribute("aria-expanded")).toBe("false");
    await user.click(screen.getByRole("button", { name: "保存并继续" }));
    expect(await screen.findByRole("heading", { name: "Assistant Agent" })).toBeTruthy();
    expect(keySaved).toBe(true);
    expect(api.discoverLLMGatewayModels).toHaveBeenCalledExactlyOnceWith({ gatewayId: undefined, baseUrl: apigoURL, apiKey: "test-apigo-key", catalogType: "apigo" });
    expect(api.saveLLMGateway).toHaveBeenCalledExactlyOnceWith({ gateway: expect.objectContaining({ baseUrl: apigoURL, models: [expect.objectContaining({ modelId: discoveredModel.modelId })] }), expectedRevision: 0 });
    expect(api.setPlatformLLMCredential).toHaveBeenCalledExactlyOnceWith({ gatewayId: "platform", apiKey: "test-apigo-key", expectedRevision: 0 });
    expect(vi.mocked(api.saveLLMGateway).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(api.setPlatformLLMCredential).mock.invocationCallOrder[0]);
  });

  it("助手步骤由父入口保存所选默认模型，再进入 Embedding", async () => {
    vi.mocked(api.getLLMGateways).mockResolvedValue([configuredGateway(apigoURL)]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "platform", configured: true, revision: 3 }]);
    vi.mocked(api.selectPlatformAgentModel).mockImplementation(async input => {
      const selection = { gatewayId: input.gatewayId, model: input.model, revision: input.expectedRevision + 1, updatedBy: "gateway-review-admin", updatedAt: "2026-11-03T00:00:00Z" };
      vi.mocked(api.getPlatformAgentModel).mockResolvedValue(selection);
      return selection;
    });
    const { user } = await mount("onboarding");
    await user.click(screen.getByRole("button", { name: "保存并继续" }));
    await screen.findByRole("heading", { name: "Assistant Agent" });
    expect(screen.getAllByRole("button", { name: "保存并继续" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "保存配置" })).toBeNull();
    await user.click(screen.getByRole("combobox"));
    await user.click(screen.getByRole("option", { name: new RegExp(discoveredModel.modelId) }));
    await user.click(screen.getByRole("button", { name: "保存并继续" }));
    await screen.findByRole("heading", { level: 1, name: "Embedding Gateway" });
    expect(api.selectPlatformAgentModel).toHaveBeenCalledExactlyOnceWith({ gatewayId: "platform", model: discoveredModel.modelId, expectedRevision: 0 });
    expect(api.saveLLMGateway).not.toHaveBeenCalled();
    expect(api.setPlatformLLMCredential).not.toHaveBeenCalled();
  });

  it("旧就绪状态不能放行 Key 保存失败的草稿，重试使用新网关 revision", async () => {
    vi.mocked(api.getLLMGateways).mockResolvedValue([configuredGateway(apigoURL)]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "platform", configured: true, revision: 3 }]);
    vi.mocked(api.setPlatformLLMCredential).mockRejectedValueOnce(new Error("credential failed"));
    const { user } = await mount("onboarding");
    const key = screen.getByLabelText("LLM Gateway Key") as HTMLInputElement;
    await user.type(key, "test-new-key");
    await user.click(screen.getByRole("button", { name: "保存并继续" }));
    await screen.findByRole("alert");
    expect(key.value).toBe("test-new-key");
    expect(screen.queryByRole("heading", { name: "Assistant Agent" })).toBeNull();
    expect(api.saveLLMGateway).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "保存并继续" }));
    await waitFor(() => expect(api.setPlatformLLMCredential).toHaveBeenCalledTimes(2));
    expect(api.saveLLMGateway).not.toHaveBeenCalled();
    expect(api.setPlatformLLMCredential).toHaveBeenLastCalledWith({ gatewayId: "platform", apiKey: "test-new-key", expectedRevision: 3 });
    expect(await screen.findByRole("heading", { name: "Assistant Agent" })).toBeTruthy();
  });

  it("自建连接填写地址和 Key，使用当前草稿发现并保存", async () => {
    const { user } = await mount();
    await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
    const url = await screen.findByLabelText("LLM Gateway 地址");
    await user.clear(url);
    await user.type(url, "https://custom.example.test/llm");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-custom-key");
    await addDiscoveredModel(user);
    expect(api.discoverLLMGatewayModels).toHaveBeenCalledExactlyOnceWith({ gatewayId: undefined, baseUrl: "https://custom.example.test/llm", apiKey: "test-custom-key", catalogType: "custom" });
    await user.click(saveButton());
    await waitFor(() => expect(api.setPlatformLLMCredential).toHaveBeenCalledOnce());
    expect(api.saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ baseUrl: "https://custom.example.test/llm" }), expectedRevision: 0 });
    expect(api.setPlatformLLMCredential).toHaveBeenCalledWith({ gatewayId: "platform", apiKey: "test-custom-key", expectedRevision: 0 });
  });

  it("向导缺 Key 不读取目录，手动模型需要明确协议才能保存", async () => {
    const { user } = await mount("onboarding");
    await user.click(screen.getByRole("button", { name: "读取模型" }));
    expect(api.discoverLLMGatewayModels).not.toHaveBeenCalled();
    await user.click(screen.getByText("手动添加模型"));
    await user.type(screen.getByLabelText("手动模型 ID"), "test-manual-model");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-manual-key");
    await user.click(screen.getByRole("button", { name: "加入已选模型" }));
    expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(true);
    const edit = screen.getByRole("button", { name: "编辑模型 test-manual-model" });
    if (edit.getAttribute("aria-expanded") === "false") await user.click(edit);
    await user.click(screen.getByRole("checkbox", { name: "模型 test-manual-model 支持 OpenAI Responses" }));
    expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(true);
  });

  it("切换连接保留自建地址与已选模型，清空明文 Key", async () => {
    const gateway = configuredGateway();
    vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
    const { user } = await mount();
    expect(screen.getByRole("radio", { name: "自建 LLM Gateway" }).getAttribute("aria-checked")).toBe("true");
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://draft.example.test/v1");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-draft-key");
    await user.click(screen.getByRole("radio", { name: "APIGO" }));
    expect(screen.getByLabelText("LLM Gateway 地址")).toBeTruthy();
    expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("");
    expect(screen.getByRole("row", { name: `模型 ${discoveredModel.modelId} 配置` })).toBeTruthy();
    await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
    expect((screen.getByLabelText("LLM Gateway 地址") as HTMLInputElement).value).toBe("https://draft.example.test/v1");
    expect(screen.getByRole("row", { name: `模型 ${discoveredModel.modelId} 配置` })).toBeTruthy();
    expect(api.saveLLMGateway).not.toHaveBeenCalled();
  });

  it("初始化隐藏 Auto，已保存的自动目录仍用原地址和凭据读取模型", async () => {
    const gateway = { ...configuredGateway(), catalogType: "auto" as const };
    vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, revision: 3 }]);
    const { user } = await mount("onboarding");
    const sources = within(screen.getByRole("radiogroup", { name: "Gateway 连接方式" }));
    expect(sources.queryByRole("radio", { name: "Auto" })).toBeNull();
    expect(sources.getByRole("radio", { name: "自建 LLM Gateway" }).getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("button", { name: "读取模型" }));
    await waitFor(() => expect(api.discoverLLMGatewayModels).toHaveBeenCalledWith({
      gatewayId: gateway.id, baseUrl: gateway.baseUrl, apiKey: undefined, catalogType: "auto",
    }));
  });

  it("初始化预览推理协议地址，保留网关前缀且只拼一次 v1", async () => {
    const { user } = await mount("onboarding");
    await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
    const address = screen.getByLabelText("LLM Gateway 地址");
    expect(screen.getByText("填写网关的 Base URL，末尾 /v1 可省略。")).toBeTruthy();
    expect(screen.queryByText("请求地址预览，协议支持以网关为准。")).toBeNull();

    await user.clear(address);
    const base = "https://gateway.example.test/proxy";
    await user.type(address, base);
    for (const path of ["responses", "messages", "chat/completions"]) {
      expect(screen.getByText(`${base}/v1/${path}`)).toBeTruthy();
    }

    await user.type(address, "/v1/");
    for (const path of ["responses", "messages", "chat/completions"]) {
      expect(screen.getByText(`${base}/v1/${path}`)).toBeTruthy();
    }
    expect(api.discoverLLMGatewayModels).not.toHaveBeenCalled();
  });

  it.each([apigoURL, `${apigoURL}/`])("已保存 APIGO 地址 %s 回显固定连接，Key 留空复用且保留原地址", async baseUrl => {
    vi.mocked(api.getLLMGateways).mockResolvedValue([configuredGateway(baseUrl)]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "platform", configured: true, revision: 3 }]);
    const { user } = await mount();
    expect(screen.getByRole("radio", { name: "APIGO" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByLabelText("LLM Gateway 地址")).toBeTruthy();
    await screen.findByPlaceholderText("已配置，留空将沿用当前 Key");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await waitFor(() => expect(api.discoverLLMGatewayModels).toHaveBeenCalledWith({ gatewayId: "platform", baseUrl, apiKey: undefined, catalogType: "apigo" }));
    await user.click(screen.getByRole("button", { name: "返回已选模型" }));
    await user.click(saveButton());
    expect(api.saveLLMGateway).not.toHaveBeenCalled();
    expect(api.setPlatformLLMCredential).not.toHaveBeenCalled();
  });

  it("自建地址保持不变或仅补末尾斜线时复用已保存 Key，换地址必须填新 Key", async () => {
    const gateway = configuredGateway();
    vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, revision: 3 }]);
    const { user } = await mount();
    await screen.findByPlaceholderText("已配置，留空将沿用当前 Key");
    const url = screen.getByLabelText("LLM Gateway 地址");
    expect((url as HTMLInputElement).value).toBe(gateway.baseUrl);
    await user.type(url, "/");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await waitFor(() => expect(api.discoverLLMGatewayModels).toHaveBeenCalledWith({ gatewayId: gateway.id, baseUrl: `${gateway.baseUrl}/`, apiKey: undefined, catalogType: "custom" }));
    await user.click(screen.getByRole("button", { name: "返回已选模型" }));
    await user.clear(url);
    await user.type(url, "https://another.example.test/v1");
    expect(screen.getByText("连接地址已更改，请填写此 Gateway 的 API Key。")).toBeTruthy();
    expect(saveButton().hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    expect(await screen.findByLabelText("手动模型 ID")).toBeTruthy();
    expect(api.discoverLLMGatewayModels).toHaveBeenCalledOnce();
    expect(api.saveLLMGateway).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "返回已选模型" }));
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-replacement-key");
    expect(saveButton().hasAttribute("disabled")).toBe(false);
  });

  it("跨来源保存 Key 失败后，清空或切换往返仍不能复用原来源的凭据", async () => {
    const gateway = configuredGateway();
    vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, revision: 3 }]);
    vi.mocked(api.setPlatformLLMCredential).mockRejectedValueOnce(new Error("test credential persistence failure"));
    const { user } = await mount();
    await screen.findByPlaceholderText("已配置，留空将沿用当前 Key");
    await user.click(screen.getByRole("radio", { name: "APIGO" }));
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-new-apigo-key");
    await user.click(saveButton());
    expect((await screen.findByRole("alert")).textContent).toContain("Gateway 地址和模型已保存，但 Key 保存失败");
    expect(api.saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ baseUrl: apigoURL }), expectedRevision: 4 });
    await user.clear(screen.getByLabelText("LLM Gateway Key"));
    expect(screen.queryByPlaceholderText("已配置，留空将沿用当前 Key")).toBeNull();
    expect(screen.queryByText("已配置 · Key 不展示")).toBeNull();
    expect(saveButton().hasAttribute("disabled")).toBe(true);
    expect(saveButton().closest("footer")?.textContent).toContain("未保存");
    await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
    await user.click(screen.getByRole("radio", { name: "APIGO" }));
    expect(saveButton().hasAttribute("disabled")).toBe(true);
    expect(screen.queryByPlaceholderText("已配置，留空将沿用当前 Key")).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByText("填写 API Key 后可查询可用模型，也可先手动添加模型。");
    expect(api.discoverLLMGatewayModels).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "返回已选模型" }));
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-retried-apigo-key");
    await user.click(saveButton());
    await waitFor(() => expect(api.setPlatformLLMCredential).toHaveBeenCalledTimes(2));
    expect(api.saveLLMGateway).toHaveBeenCalledTimes(1);
    expect(api.setPlatformLLMCredential).toHaveBeenLastCalledWith({ gatewayId: gateway.id, apiKey: "test-retried-apigo-key", expectedRevision: 3 });
  });

  it("跨来源保存成功后更新凭据状态，清空草稿并可留空复用新连接的 Key", async () => {
    const gateway = configuredGateway();
    vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, revision: 3 }]);
    vi.mocked(api.setPlatformLLMCredential).mockImplementationOnce(async ({ gatewayId }) => {
      const credential = { gatewayId, configured: true, revision: 4 };
      vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([credential]);
      return credential;
    });
    const { user } = await mount();
    await screen.findByPlaceholderText("已配置，留空将沿用当前 Key");
    await user.click(screen.getByRole("radio", { name: "APIGO" }));
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-saved-apigo-key");
    await user.click(saveButton());
    await waitFor(() => expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe(""));
    await screen.findByText("已配置 · Key 不展示");
    expect(saveButton().closest("footer")?.textContent).toContain("无未保存的修改");
    expect(saveButton().closest("footer")?.textContent).not.toContain("未保存 ·");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await waitFor(() => expect(api.discoverLLMGatewayModels).toHaveBeenCalledWith({ gatewayId: gateway.id, baseUrl: apigoURL, apiKey: undefined, catalogType: "apigo" }));
    expect(api.setPlatformLLMCredential).toHaveBeenCalledExactlyOnceWith({ gatewayId: gateway.id, apiKey: "test-saved-apigo-key", expectedRevision: 3 });
  });

  it("连接方式支持方向键切换并将焦点保留在当前 radio", async () => {
    const { user } = await mount();
    const apigo = screen.getByRole("radio", { name: "APIGO" });
    await user.tab();
    expect(document.activeElement).toBe(apigo);
    // Radix 的 roving focus 在下一个计时任务切换焦点，先断言按下阶段再释放按键。
    await user.keyboard("{ArrowLeft>}");
    const custom = screen.getByRole("radio", { name: "自建 LLM Gateway" });
    await waitFor(() => expect(custom.getAttribute("aria-checked")).toBe("true"));

    await user.keyboard("{/ArrowLeft}");
    expect(document.activeElement).toBe(custom);
    expect(screen.getByLabelText("LLM Gateway 地址")).toBeTruthy();
    await user.keyboard("{ArrowRight>}");
    await waitFor(() => expect(apigo.getAttribute("aria-checked")).toBe("true"));
    await user.keyboard("{/ArrowRight}");
    expect(document.activeElement).toBe(apigo);
    expect(screen.getByLabelText("LLM Gateway 地址")).toBeTruthy();
  });

  it("切换连接方式后旧目录响应不能回填，后续请求使用新地址与新 Key", async () => {
    let resolve!: (models: LLMGatewayDiscoveredModel[]) => void;
    vi.mocked(api.discoverLLMGatewayModels).mockImplementationOnce(() => new Promise(done => { resolve = done; })).mockResolvedValueOnce([{ ...discoveredModel, modelId: "fresh-custom-model" }]);
    const { user } = await mount();
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-first-key");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.type(screen.getByLabelText("LLM Gateway 地址"), "https://fresh.example.test");
    await user.type(screen.getByLabelText("LLM Gateway Key"), "test-fresh-key");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByRole("checkbox", { name: "选择候选模型 fresh-custom-model" });
    await act(async () => resolve([{ ...discoveredModel, modelId: "obsolete-apigo-model" }]));
    expect(screen.queryByRole("checkbox", { name: "选择候选模型 obsolete-apigo-model" })).toBeNull();
    expect(screen.getByRole("checkbox", { name: "选择候选模型 fresh-custom-model" })).toBeTruthy();
    expect(api.discoverLLMGatewayModels).toHaveBeenLastCalledWith({ gatewayId: undefined, baseUrl: "https://fresh.example.test", apiKey: "test-fresh-key", catalogType: "custom" });
  });

  it("无可用 LLM Gateway 时 Embedding 入口自动展示独立服务配置表单", async () => {
    await mount("embedding");
    expect(screen.getByLabelText("服务地址")).toBeTruthy();
    expect(screen.getByLabelText("Header Value")).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "Embedding 模型" })).toBeTruthy();
    expect(screen.queryByRole("radiogroup", { name: "Gateway 连接方式" })).toBeNull();
    expect(screen.queryByLabelText("LLM Gateway Key")).toBeNull();
    expect(screen.getByRole("radio", { name: /复用已接入的模型网关/ }).hasAttribute("disabled")).toBe(true);
  });
});
