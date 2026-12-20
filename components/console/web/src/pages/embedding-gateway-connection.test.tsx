// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { connectorEventsService, connectorEventsServiceSave } from "../api/generated/connector-events/connector-events";
import * as trackerApi from "../api/tracker-connectors";
import * as api from "../lib/http-api";
import * as maas from "../lib/maas-integration-api";
import * as onboarding from "../lib/onboarding-api";
import type { EmbeddingGateway, LLMGateway, PlatformKnowledgeModel } from "../lib/types";
import { EmbeddingGatewaySettingsPage } from "./embedding-gateway-settings-page";
import { OnboardingPage } from "./onboarding-page";

vi.mock("../api/generated/connector-events/connector-events", () => ({
  connectorEventsService: vi.fn(),
  connectorEventsServiceSave: vi.fn(),
}));
vi.mock("../lib/maas-integration-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/maas-integration-api")>(),
  getMaaSPlatformStatus: vi.fn(),
}));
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
  discoverLLMGatewayModels: vi.fn(),
  getPlatformAgentModel: vi.fn(),
  getDeveloperAgentCLIProfiles: vi.fn(),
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
  discoverEmbeddingGatewayModels: vi.fn(),
  probeEmbeddingGateway: vi.fn(),
  saveEmbeddingConnection: vi.fn(),
  savePlatformKnowledgeModel: vi.fn(),
}));
vi.mock("../api/tracker-connectors", () => ({
  listAdminTrackerConnectors: vi.fn().mockResolvedValue([]),
}));
vi.mock("../lib/onboarding-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/onboarding-api")>(),
  getOnboardingState: vi.fn(),
  saveOnboardingState: vi.fn(),
  getHiddenOnboardingConnectors: vi.fn(),
  getOnboardingRequirements: vi.fn(),
}));

const customURL = "https://custom-embedding.example.test/v1";
const builtinModel = "BAAI/bge-m3";
const customModel = "team/embed-custom";
const externalLLMGateway: LLMGateway = {
  id: "llm",
  name: "External Gateway",
  baseUrl: "https://llm.example.test/v1",
  catalogType: "custom",
  protocols: ["openai-responses"],
  revision: 1,
  models: [{ logicalName: "chat", providerId: "openai", modelId: "chat", protocol: "openai-responses", supportedProtocols: ["openai-responses"], defaultRuntimeId: "codex", pricing: {} }],
};
const configuredGateway = (sourceGatewayId?: string): EmbeddingGateway => ({
  id: "custom-embedding",
  source: "custom",
  ...(sourceGatewayId ? { sourceGatewayId } : {}),
  name: "Custom Embedding",
  baseUrl: customURL,
  revision: 4,
  models: [{ providerId: "openai", modelId: customModel, embeddingDimension: 768 }],
});
const defaultModel = (gatewayId = "custom-embedding", gatewayModel = customModel): PlatformKnowledgeModel => ({
  id: "knowledge-default",
  gatewayId,
  gatewayModel,
  displayName: gatewayModel,
  type: "embedding",
  parameters: { embeddingDimension: gatewayId === "builtin-embedding" ? 1024 : 768 },
  default: true,
  revision: 7,
  updatedBy: "admin",
  updatedAt: "2026-10-19T00:00:00Z",
});

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 1 } });
  vi.mocked(connectorEventsServiceSave).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 2 } });
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ enabled: true, selected: true, state: "ready", registeredMembers: 1, revision: 1, consoleUrl: "https://maas.internal/console" } as never);
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "embedding-review-admin", displayName: "测试管理员", platformRole: "admin", isAdmin: true, isSystemAdmin: true, workspaceMemberships: [{ workspaceId: "review" }] } as never);
  vi.mocked(api.getLLMGateways).mockResolvedValue([externalLLMGateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: true, revision: 1 }]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([{ modelId: "chat" }, { modelId: customModel, supportsEmbeddings: true }]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue({ gatewayId: "llm", model: "chat", revision: 1, updatedBy: "admin", updatedAt: "2026-10-19T00:00:00Z" });
  vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue([{ cliId: "codex", requiresTokenCapacities: false, displayName: "Codex", supportedProtocols: ["openai-responses"], enabled: false, revision: 0, status: "disabled" }]);
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(api.listGitConnectors).mockResolvedValue([]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([]);
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({
    builtin: { available: true, gatewayId: "builtin-embedding", models: [{ modelId: builtinModel, embeddingDimension: 1024 }] },
    custom: { gatewayId: "custom-embedding" },
  });
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([]);
  vi.mocked(api.listAdminGitConnectors).mockResolvedValue([]);
  vi.mocked(trackerApi.listAdminTrackerConnectors).mockResolvedValue([]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  vi.mocked(api.discoverEmbeddingGatewayModels).mockResolvedValue([customModel]);
  vi.mocked(api.probeEmbeddingGateway).mockImplementation(async input => ({ modelId: input.modelId, dimension: 768 }));
  vi.mocked(api.saveEmbeddingConnection).mockImplementation(async input => ({
    gateway: { ...input.gateway, revision: input.expectedRevision + 1 },
    credential: { gatewayId: input.gateway.id, configured: true, authMode: "header", headerKey: input.credential?.headerKey ?? "X-Embedding-Key", revision: (input.credential?.expectedRevision ?? 0) + 1 },
  }));
  vi.mocked(api.savePlatformKnowledgeModel).mockImplementation(async input => {
    const saved = { ...input, id: input.id ?? "knowledge-default", revision: input.expectedRevision + 1, updatedBy: "admin", updatedAt: "2026-10-19T00:00:00Z" } as PlatformKnowledgeModel;
    vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([saved]);
    return saved;
  });
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue({ version: 1, revision: 1, setupCompleted: false, tourCompleted: false, tourDismissed: false });
  vi.mocked(onboarding.getHiddenOnboardingConnectors).mockResolvedValue({ ids: [] });
  vi.mocked(onboarding.getOnboardingRequirements).mockResolvedValue({ embeddingRequired: true });
});
afterEach(cleanup);

type Surface = "onboarding" | "settings";
async function mount(surface: Surface = "settings", ready = true) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[surface === "onboarding" ? "/w/review/onboarding?step=platform-embedding" : "/settings"]}>
        <Routes>
          <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
          <Route path="/settings" element={<EmbeddingGatewaySettingsPage embedded />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  if (ready) {
    await screen.findByRole("form", undefined, { timeout: 5000 });
  }
  return { user: userEvent.setup(), client };
}

function saveButton(surface: Surface = "settings") {
  return screen.getByRole("button", { name: surface === "onboarding" ? "保存并继续" : "保存配置" });
}

describe("三层 Embedding 接入与真实向导组合", () => {
  it("内置不可用且无 LLM Gateway 时自动落入独立服务；credential_unavailable 显示清晰告警", async () => {
    vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({
      builtin: { available: false, models: [], unavailableReason: "credential_unavailable" },
      custom: { gatewayId: "custom-embedding" },
    });
    vi.mocked(api.getLLMGateways).mockResolvedValue([]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([]);
    await mount("settings");
    expect(await screen.findByText("内置 Embedding 暂不可用")).toBeTruthy();
    expect(screen.getByText(/认证凭据不可用/)).toBeTruthy();
    expect(screen.getByRole("radio", { name: /配置独立 Embedding 服务/ }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByRole("radio", { name: /复用已接入的模型网关/ }).hasAttribute("disabled")).toBe(true);
  });

  it.each(["onboarding", "settings"] as const)("%s 内置可用默认极简展示，onboarding 直接保存并继续", async surface => {
    const { user } = await mount(surface);
    expect(await screen.findByText("内置 Embedding 服务已启用")).toBeTruthy();
    expect(screen.getByText(/BAAI\/bge-m3.*1,?024/)).toBeTruthy();
    expect(screen.queryByLabelText("服务地址")).toBeNull();
    if (surface === "onboarding") {
      expect(screen.getByRole("heading", { level: 1, name: "Embedding Gateway" })).toBeTruthy();
      expect(screen.getByRole("list", { name: "初始化步骤" }).children).toHaveLength(6);
      const originalSave = vi.mocked(api.savePlatformKnowledgeModel).getMockImplementation()!;
      vi.mocked(api.savePlatformKnowledgeModel).mockImplementationOnce(async input => {
        vi.mocked(api.getEmbeddingGateways).mockResolvedValue([{ id: "builtin-embedding", source: "builtin", name: "Builtin", baseUrl: "http://builtin.example.test", revision: 1, models: [{ providerId: "builtin", modelId: builtinModel, embeddingDimension: 1024 }] }]);
        vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([{ gatewayId: "builtin-embedding", configured: true, revision: 1 }]);
        return originalSave(input);
      });
      await user.click(saveButton("onboarding"));
      await screen.findByRole("heading", { level: 1, name: "启用 Connector" });
      expect(api.savePlatformKnowledgeModel).toHaveBeenCalledWith(expect.objectContaining({ gatewayId: "builtin-embedding", gatewayModel: builtinModel, default: true }));
    }
  });

  it("内置容器覆盖为复用外部网关并可探测失败后一键切独立服务", async () => {
    vi.mocked(api.probeEmbeddingGateway).mockRejectedValueOnce(new Error("unsupported"));
    const { user } = await mount("settings");
    await user.click(await screen.findByRole("button", { name: "改用其他服务" }));
    expect(screen.getByRole("radio", { name: /复用已接入的模型网关/ }).getAttribute("aria-checked")).toBe("true");

    const modelInput = screen.getByRole("combobox", { name: "Embedding 模型" });
    await user.type(modelInput, "bge-m3");
    await user.click(screen.getByRole("button", { name: "检测向量维度" }));
    await screen.findByText(/当前模型网关不支持向量接口/);
    await user.click(screen.getByRole("button", { name: "改用独立 Embedding 服务" }));
    expect(await screen.findByLabelText("服务地址")).toBeTruthy();
  });

  it("MaaS 无已注册向量模型时提示前往控制台外链或切换独立服务", async () => {
    vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: "custom-embedding" } });
    vi.mocked(api.getLLMGateways).mockResolvedValue([{
      id: "managed-maas", name: "内置 MaaS", baseUrl: "https://maas.internal/v1", catalogType: "apigo",
      protocols: ["openai-responses"], models: [], revision: 1,
    }]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "managed-maas", configured: true, revision: 1 }]);
    vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([{ modelId: "deepseek-r1", supportsEmbeddings: false }]);
    await mount("settings");
    expect(await screen.findByText("MaaS 暂未注册 Embedding 模型")).toBeTruthy();
    const consoleLink = await screen.findByRole("link", { name: "前往 MaaS 控制台" });
    expect(consoleLink.getAttribute("href")).toBe("https://maas.internal/console");
  });

  it("向导下独立服务支持自定义 Header 留空模型一步自动发现并保存前进", async () => {
    vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: "custom-embedding" } });
    const originalSave = vi.mocked(api.saveEmbeddingConnection).getMockImplementation()!;
    vi.mocked(api.saveEmbeddingConnection).mockImplementationOnce(async input => {
      const saved = await originalSave(input);
      vi.mocked(api.getEmbeddingGateways).mockResolvedValue([saved.gateway]);
      vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([saved.credential]);
      return saved;
    });
    const { user } = await mount("onboarding");
    await user.click(await screen.findByRole("radio", { name: /配置独立 Embedding 服务/ }));
    fireEvent.change(await screen.findByLabelText("服务地址"), { target: { value: customURL } });
    fireEvent.change(screen.getByLabelText("Header Key"), { target: { value: "X-Embedding-Key" } });
    fireEvent.change(screen.getByLabelText("Header Value"), { target: { value: "Token fixture raw value" } });
    await user.click(saveButton("onboarding"));
    await screen.findByRole("heading", { level: 1, name: "启用 Connector" });
    expect(api.discoverEmbeddingGatewayModels).toHaveBeenCalledWith({
      baseUrl: customURL,
      headerKey: "X-Embedding-Key",
      headerValue: "Token fixture raw value",
    });
    expect(api.probeEmbeddingGateway).toHaveBeenCalledWith({
      baseUrl: customURL,
      modelId: customModel,
      headerKey: "X-Embedding-Key",
      headerValue: "Token fixture raw value",
    });
  });

  it("已保存自定义凭据状态失败时禁止写入并支持重试恢复", async () => {
    vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: "custom-embedding" } });
    vi.mocked(api.getEmbeddingGateways).mockResolvedValue([configuredGateway()]);
    vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([defaultModel()]);
    vi.mocked(api.getPlatformEmbeddingCredentials).mockRejectedValueOnce(new Error("fixture credential status unavailable"));
    const { user } = await mount("settings");
    await screen.findByText("状态读取失败");
    expect((screen.getByLabelText("Header Value") as HTMLInputElement).disabled).toBe(true);
    expect(saveButton().hasAttribute("disabled")).toBe(true);

    vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([{ gatewayId: "custom-embedding", configured: true, headerKey: "X-Embedding-Key", revision: 3 }]);
    await user.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect((screen.getByLabelText("Header Value") as HTMLInputElement).disabled).toBe(false));
    expect((screen.getByLabelText("Header Value") as HTMLInputElement).value).toBe("");
  });

  it("读取错误可重试恢复", async () => {
    vi.mocked(api.getEmbeddingGatewayOptions).mockRejectedValueOnce(new Error("fixture unavailable"));
    const { user } = await mount("settings", false);
    await screen.findByText(/无法读取 Embedding.*配置/);
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText("内置 Embedding 服务已启用")).toBeTruthy();
  });
});
