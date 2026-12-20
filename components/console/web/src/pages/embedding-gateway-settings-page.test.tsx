// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as maas from "../lib/maas-integration-api";
import { EmbeddingGatewaySettingsPage } from "./embedding-gateway-settings-page";
import type { EmbeddingGateway, LLMGateway } from "../lib/types";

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
  getEmbeddingGateways: vi.fn(),
  getEmbeddingGatewayOptions: vi.fn(),
  saveEmbeddingConnection: vi.fn(),
  getPlatformEmbeddingCredentials: vi.fn(),
  listPlatformKnowledgeModels: vi.fn(),
  discoverEmbeddingGatewayModels: vi.fn(),
  probeEmbeddingGateway: vi.fn(),
  savePlatformKnowledgeModel: vi.fn(),
  getLLMGateways: vi.fn(),
  getPlatformLLMCredentials: vi.fn(),
  discoverLLMGatewayModels: vi.fn(),
}));
vi.mock("../lib/maas-integration-api", () => ({
  maasPlatformKey: (ownerId: string) => ["admin", ownerId, "maas-integration", "platform"] as const,
  getMaaSPlatformStatus: vi.fn(),
}));

const gateway: EmbeddingGateway = {
  id: "custom-embedding",
  source: "custom",
  name: "Embedding Gateway",
  baseUrl: "https://embedding.example.com/v1",
  revision: 3,
  models: [{ providerId: "openai", modelId: "BAAI/bge-m3", embeddingDimension: 1024 }],
};
const model = {
  id: "knowledge-default",
  gatewayId: gateway.id,
  gatewayModel: "BAAI/bge-m3",
  displayName: "BAAI/bge-m3",
  type: "embedding",
  default: true,
  parameters: { embeddingDimension: 1024 },
  revision: 4,
  updatedBy: "admin",
  updatedAt: "2026-10-17",
};
const maasGateway: LLMGateway = {
  id: "managed-maas",
  name: "内置 MaaS",
  baseUrl: "https://maas.internal/v1",
  catalogType: "apigo",
  protocols: ["openai-responses"],
  models: [{ logicalName: "chat", providerId: "openai", modelId: "gpt-5", protocol: "openai-responses", supportedProtocols: ["openai-responses"], pricing: {} }],
  revision: 1,
};

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "admin", isAdmin: true } as never);
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: gateway.id } });
  vi.mocked(api.saveEmbeddingConnection).mockImplementation(async input => ({
    gateway: { ...input.gateway, revision: input.expectedRevision + 1 },
    credential: { gatewayId: input.gateway.id, configured: true, revision: input.credential ? input.credential.expectedRevision + 1 : 2, authMode: "header", headerKey: input.credential?.headerKey ?? "Authorization" },
  }));
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, headerKey: "Authorization", revision: 2 }]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([model] as never);
  vi.mocked(api.discoverEmbeddingGatewayModels).mockResolvedValue(["BAAI/bge-m3"]);
  vi.mocked(api.probeEmbeddingGateway).mockImplementation(async input => ({ modelId: input.modelId, dimension: input.modelId === "other" ? 768 : 1024 }));
  vi.mocked(api.savePlatformKnowledgeModel).mockImplementation(async input => ({
    ...input, id: input.id || "knowledge-default", revision: input.expectedRevision + 1, updatedBy: "admin", updatedAt: "2026-10-17",
  }) as never);
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([]);
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ enabled: false, selected: false, state: "disabled", registeredMembers: 0, revision: 0, consoleUrl: "https://maas.internal/console" } as never);
});
afterEach(cleanup);

function mount(mode: "settings" | "onboarding" = "settings") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter><EmbeddingGatewaySettingsPage embedded mode={mode} /></MemoryRouter></QueryClientProvider>);
  return { client, user: userEvent.setup() };
}
async function ready() {
  await screen.findByRole("button", { name: "保存配置" });
  await waitFor(() => expect((screen.getByLabelText("Header Value") as HTMLInputElement).disabled).toBe(false));
}

it("只有最外层一个保存，无改动不可提交", async () => {
  mount();
  await ready();
  const save = screen.getByRole("button", { name: "保存配置" });
  expect(save.closest("footer")?.getAttribute("data-slot")).toBe("embedding-save-footer");
  expect(save.hasAttribute("disabled")).toBe(true);
  expect(screen.getAllByRole("button").filter(button => button.getAttribute("type") === "submit")).toHaveLength(1);
});

it("全新独立服务填好地址密钥并选模型后，保存自动探测维度并提交双 CAS", async () => {
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  const { user } = mount();
  await screen.findByRole("button", { name: "保存配置" });
  await user.type(screen.getByLabelText("服务地址"), "https://fresh.example.com/v1");
  await user.type(screen.getByLabelText("Header Value"), "test-secret");
  await user.click(screen.getByRole("button", { name: "读取模型" }));
  await waitFor(() => expect((screen.getByRole("combobox", { name: "Embedding 模型" }) as HTMLInputElement).value).toBe("BAAI/bge-m3"));
  expect(api.saveEmbeddingConnection).not.toHaveBeenCalled();
  expect(api.savePlatformKnowledgeModel).not.toHaveBeenCalled();

  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.savePlatformKnowledgeModel).toHaveBeenCalledTimes(1));
  expect(api.probeEmbeddingGateway).toHaveBeenCalledWith(expect.objectContaining({ baseUrl: "https://fresh.example.com/v1", modelId: "BAAI/bge-m3", headerValue: "test-secret" }));
  expect(api.saveEmbeddingConnection).toHaveBeenCalledWith(expect.objectContaining({
    expectedRevision: 0,
    credential: { headerKey: "Authorization", headerValue: "test-secret", expectedRevision: 0 },
  }));
  expect(api.savePlatformKnowledgeModel).toHaveBeenCalledWith(expect.objectContaining({
    gatewayModel: "BAAI/bge-m3",
    parameters: { embeddingDimension: 1024 },
    expectedRevision: 0,
    default: true,
  }));
  expect(vi.mocked(api.saveEmbeddingConnection).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(api.savePlatformKnowledgeModel).mock.invocationCallOrder[0]);
});

it("连接凭据原子保存失败保留输入和两个旧基线，可重试", async () => {
  vi.mocked(api.saveEmbeddingConnection).mockRejectedValueOnce(new Error("unavailable"));
  const { user } = mount();
  await ready();
  await user.clear(screen.getByLabelText("服务地址"));
  await user.type(screen.getByLabelText("服务地址"), "https://new.example.com/v1");
  await user.type(screen.getByLabelText("Header Value"), "test-secret");
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await screen.findByRole("alert");
  expect((screen.getByLabelText("Header Value") as HTMLInputElement).value).toBe("test-secret");
  expect(screen.getByText(/revision 3/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveEmbeddingConnection).toHaveBeenCalledTimes(2));
  expect(api.saveEmbeddingConnection).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 3 }));
});

it("后台刷新网关与凭据不能覆盖用户正在编辑的草稿", async () => {
  const { client, user } = mount();
  await ready();
  await user.clear(screen.getByLabelText("服务地址"));
  await user.type(screen.getByLabelText("服务地址"), "https://draft.example.com/v1");
  await user.type(screen.getByLabelText("Header Value"), "fresh-secret");
  await act(async () => {
    client.setQueryData(["admin", "embedding-gateways", "admin"], [{ ...gateway, revision: 99, baseUrl: "https://remote.example.com/v1" }]);
    client.setQueryData(["admin", "embedding-credentials", "admin", gateway.id], [{ gatewayId: gateway.id, configured: true, revision: 99, headerKey: "X-Other" }]);
  });
  expect((screen.getByLabelText("服务地址") as HTMLInputElement).value).toBe("https://draft.example.com/v1");
  expect((screen.getByLabelText("Header Key") as HTMLInputElement).value).toBe("Authorization");
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveEmbeddingConnection).toHaveBeenCalledTimes(1));
  expect(api.saveEmbeddingConnection).toHaveBeenCalledWith(expect.objectContaining({
    expectedRevision: 3,
    gateway: expect.objectContaining({ baseUrl: "https://draft.example.com/v1" }),
    credential: { headerKey: "Authorization", headerValue: "fresh-secret", expectedRevision: 2 },
  }));
});

it("模型切换默认保存失败时保留旧模型引用，重试后再清理旧模型", async () => {
  const originalSave = vi.mocked(api.saveEmbeddingConnection).getMockImplementation()!;
  vi.mocked(api.saveEmbeddingConnection).mockImplementation(async input => {
    const saved = await originalSave(input);
    vi.mocked(api.getEmbeddingGateways).mockResolvedValue([saved.gateway]);
    vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([saved.credential]);
    return saved;
  });
  vi.mocked(api.savePlatformKnowledgeModel).mockRejectedValueOnce(new Error("unavailable"));
  const { user } = mount();
  await ready();
  const modelInput = screen.getByRole("combobox", { name: "Embedding 模型" });
  await user.clear(modelInput);
  await user.type(modelInput, "other");
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await screen.findByRole("alert");
  expect(api.saveEmbeddingConnection).toHaveBeenCalledWith(expect.objectContaining({
    expectedRevision: 3,
    gateway: expect.objectContaining({
      models: expect.arrayContaining([
        expect.objectContaining({ modelId: "other" }),
        expect.objectContaining({ modelId: "BAAI/bge-m3" }),
      ]),
    }),
  }));

  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveEmbeddingConnection).toHaveBeenCalledTimes(2));
  expect(api.saveEmbeddingConnection).toHaveBeenLastCalledWith(expect.objectContaining({
    expectedRevision: 4,
    gateway: expect.objectContaining({
      models: [{ providerId: "openai", modelId: "other", embeddingDimension: 768 }],
    }),
  }));
});

it("复用平台 MaaS 网关自动过滤 capabilities.embeddings 并单模型预选保存", async () => {
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  vi.mocked(api.getLLMGateways).mockResolvedValue([maasGateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "managed-maas", configured: true, revision: 1 }]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([
    { modelId: "gpt-5", supportsEmbeddings: false },
    { modelId: "bge-m3", supportsEmbeddings: true },
  ]);
  const { user } = mount();
  expect((await screen.findByRole("radio", { name: /复用已接入的模型网关/ })).getAttribute("aria-checked")).toBe("true");
  await waitFor(() => expect(screen.getAllByText(/bge-m3/).length).toBeGreaterThan(0));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.savePlatformKnowledgeModel).toHaveBeenCalledTimes(1));
  expect(api.probeEmbeddingGateway).toHaveBeenCalledWith({
    sourceGatewayId: "managed-maas",
    baseUrl: maasGateway.baseUrl,
    modelId: "bge-m3",
  });
  expect(api.saveEmbeddingConnection).toHaveBeenCalledWith(expect.objectContaining({
    sourceGatewayId: "managed-maas",
    gateway: expect.objectContaining({ sourceGatewayId: "managed-maas", baseUrl: maasGateway.baseUrl }),
  }));
});

it("保存时冻结表单并防止重复提交；卸载后不再发送后续写请求", async () => {
  let resolve!: (value: Awaited<ReturnType<typeof api.saveEmbeddingConnection>>) => void;
  vi.mocked(api.saveEmbeddingConnection).mockImplementationOnce(() => new Promise(done => { resolve = done; }));
  const { user } = mount();
  await ready();
  await user.clear(screen.getByLabelText("服务地址"));
  await user.type(screen.getByLabelText("服务地址"), "https://new.example.com/v1");
  await user.type(screen.getByLabelText("Header Value"), "test-secret");
  await user.dblClick(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveEmbeddingConnection).toHaveBeenCalledTimes(1));
  expect((screen.getByLabelText("服务地址") as HTMLInputElement).disabled).toBe(true);
  cleanup();
  await act(async () => resolve({ gateway: { ...gateway, revision: 4 }, credential: { gatewayId: gateway.id, configured: true, revision: 3 } }));
  expect(api.savePlatformKnowledgeModel).not.toHaveBeenCalled();
});

it("读取失败给出恢复入口；首次引导隐藏技术 revision", async () => {
  vi.mocked(api.listPlatformKnowledgeModels).mockRejectedValueOnce(new Error("offline"));
  mount();
  await screen.findByRole("button", { name: "重试" });
  expect(screen.queryByRole("button", { name: "保存配置" })).toBeNull();
  cleanup();

  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([model] as never);
  mount("onboarding");
  await screen.findByLabelText("服务地址");
  expect(screen.queryByText(/revision/)).toBeNull();
});

it("独立服务读取模型与保存探测遭遇网关拒绝凭据或探测失败时，显示准确错误而非登录失效", async () => {
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  vi.mocked(api.discoverEmbeddingGatewayModels).mockRejectedValueOnce(
    Object.assign(new Error("private upstream details"), { code: "gateway.discovery_unauthorized", status: 422 }),
  );
  const { user } = mount();
  await screen.findByRole("button", { name: "保存配置" });
  const urlInput = screen.getByLabelText("服务地址") as HTMLInputElement;
  const headerValueInput = screen.getByLabelText("Header Value") as HTMLInputElement;
  const modelInput = screen.getByRole("combobox", { name: "Embedding 模型" }) as HTMLInputElement;
  await user.type(urlInput, "https://maas.example.com/compatible-mode/v1");
  await user.type(headerValueInput, "Bearer sk-bad");

  await user.click(screen.getByRole("button", { name: "读取模型" }));
  const discoverAlert = await screen.findByRole("alert");
  expect(discoverAlert.textContent).toContain("模型服务拒绝了鉴权凭据或无权调用所选模型");
  expect(discoverAlert.textContent).not.toContain("登录已失效");
  expect(screen.queryByText(/private upstream details/)).toBeNull();
  expect(screen.queryByText(/未读取到 \/v1\/models 目录/)).toBeNull();

  await user.type(modelInput, "qwen3.7-text-embedding");
  vi.mocked(api.probeEmbeddingGateway).mockRejectedValueOnce(
    Object.assign(new Error("private upstream details"), { code: "gateway.discovery_unauthorized", status: 422 }),
  );
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  const probeRejectAlert = await screen.findByRole("alert");
  expect(probeRejectAlert.textContent).toContain("模型服务拒绝了鉴权凭据或无权调用所选模型");
  expect(probeRejectAlert.textContent).not.toContain("登录已失效");
  expect(urlInput.value).toBe("https://maas.example.com/compatible-mode/v1");
  expect(headerValueInput.value).toBe("Bearer sk-bad");

  vi.mocked(api.probeEmbeddingGateway).mockRejectedValueOnce(
    Object.assign(new Error("probe error"), { code: "embedding_gateway.probe_failed", status: 502 }),
  );
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  const probeFailedAlert = await screen.findByRole("alert");
  expect(probeFailedAlert.textContent).toContain("向量维度探测失败");
});

it("独立服务表单按服务地址、Header Key/Value 双列、Embedding 模型三行排布", async () => {
  mount();
  await ready();
  const urlInput = screen.getByLabelText("服务地址");
  const headerKeyInput = screen.getByLabelText("Header Key");
  const headerValueInput = screen.getByLabelText("Header Value");
  const modelInput = screen.getByRole("combobox", { name: "Embedding 模型" });

  const grid = urlInput.closest('[data-slot="page-form-grid"]');
  expect(grid).toBeTruthy();
  const fields = Array.from(grid!.querySelectorAll(':scope > [data-slot="page-form-field"]'));
  expect(fields).toHaveLength(4);
  expect(fields[0]).toBe(urlInput.closest('[data-slot="page-form-field"]'));
  expect(fields[1]).toBe(headerKeyInput.closest('[data-slot="page-form-field"]'));
  expect(fields[2]).toBe(headerValueInput.closest('[data-slot="page-form-field"]'));
  expect(fields[3]).toBe(modelInput.closest('[data-slot="page-form-field"]'));

  expect(fields[0].className.split(/\s+/)).toContain("@xl:col-span-2");
  expect(fields[1].className.split(/\s+/)).not.toContain("@xl:col-span-2");
  expect(fields[2].className.split(/\s+/)).not.toContain("@xl:col-span-2");
  expect(fields[3].className.split(/\s+/)).toContain("@xl:col-span-2");
});
