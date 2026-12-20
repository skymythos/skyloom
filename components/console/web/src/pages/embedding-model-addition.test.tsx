// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { EmbeddingGatewaySettingsPage } from "./embedding-gateway-settings-page";
import type { EmbeddingGateway } from "../lib/types";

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

const gateway: EmbeddingGateway = {
  id: "platform-embedding",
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

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "admin", isAdmin: true } as never);
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: gateway.id } });
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, headerKey: "Authorization", revision: 2 }]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([model] as never);
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([]);
  vi.mocked(api.discoverEmbeddingGatewayModels).mockResolvedValue(["team/bge", "BAAI/bge-m3"]);
  vi.mocked(api.probeEmbeddingGateway).mockImplementation(async input => ({ modelId: input.modelId, dimension: 1024 }));
  vi.mocked(api.saveEmbeddingConnection).mockImplementation(async input => ({
    gateway: { ...input.gateway, revision: input.expectedRevision + 1 },
    credential: { gatewayId: input.gateway.id, configured: true, revision: (input.credential?.expectedRevision ?? 0) + 1, headerKey: "Authorization" },
  }));
  vi.mocked(api.savePlatformKnowledgeModel).mockImplementation(async input => ({
    ...input, id: input.id || "knowledge-default", revision: input.expectedRevision + 1, updatedBy: "admin", updatedAt: "2026-10-17",
  }) as never);
});
afterEach(cleanup);

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter><EmbeddingGatewaySettingsPage embedded mode="settings" /></MemoryRouter></QueryClientProvider>);
  return { user: userEvent.setup() };
}

it("独立服务点击读取模型支持多模型下拉选择，未支持目录时允许手填直接保存", async () => {
  const { user } = mount();
  await screen.findByRole("button", { name: "保存配置" });
  await waitFor(() => expect((screen.getByLabelText("Header Value") as HTMLInputElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "读取模型" }));
  await screen.findByText(/已读取 2 个模型/);
  const combobox = screen.getByRole("combobox", { name: "Embedding 模型" });
  await user.clear(combobox);
  await user.click(await screen.findByRole("option", { name: "team/bge" }));
  expect((combobox as HTMLInputElement).value).toBe("team/bge");

  vi.mocked(api.discoverEmbeddingGatewayModels).mockRejectedValueOnce(new Error("HTTP 404"));
  await user.click(screen.getByRole("button", { name: "读取模型" }));
  await screen.findByText(/未读取到 \/v1\/models 目录/);

  await user.clear(combobox);
  await user.type(combobox, "custom/manual-embed");
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.savePlatformKnowledgeModel).toHaveBeenCalledTimes(1));
  expect(api.probeEmbeddingGateway).toHaveBeenCalledWith(expect.objectContaining({ modelId: "custom/manual-embed" }));
});

it.each(["bad model", "x".repeat(257)])("非法模型 ID %s 提交被原位拦截且不发起写请求", async badId => {
  const { user } = mount();
  await screen.findByRole("button", { name: "保存配置" });
  const combobox = screen.getByRole("combobox", { name: "Embedding 模型" });
  await user.clear(combobox);
  await user.type(combobox, badId);
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await screen.findByText(/模型 ID 须以字母或数字开头/);
  expect(api.saveEmbeddingConnection).not.toHaveBeenCalled();
  expect(api.savePlatformKnowledgeModel).not.toHaveBeenCalled();
});
