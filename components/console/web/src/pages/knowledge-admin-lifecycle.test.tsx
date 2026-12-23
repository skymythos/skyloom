// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as knowledge from "../lib/platform-knowledge-api";
import { KnowledgeAdminPage } from "./knowledge-admin-page";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";
import type { EmbeddingGateway, PlatformKnowledgeModel } from "../lib/types";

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
vi.mock("../lib/http-api", async (original) => ({
  ...(await original<typeof import("../lib/http-api")>()),
  getCurrentIdentity: mockGetCurrentIdentity,
  listManagedWorkspaces: vi.fn(),
  getEmbeddingGateways: vi.fn(),
  getEmbeddingGatewayOptions: vi.fn(),
  getPlatformEmbeddingCredentials: vi.fn(),
  listPlatformKnowledgeModels: vi.fn(),
  getLLMGateways: vi.fn(),
  getPlatformLLMCredentials: vi.fn(),
  probeEmbeddingGateway: vi.fn(),
  saveEmbeddingConnection: vi.fn(),
  savePlatformKnowledgeModel: vi.fn(),
}));
vi.mock("../lib/platform-knowledge-api", async (original) => ({
  ...(await original<typeof import("../lib/platform-knowledge-api")>()),
  getPlatformKnowledgeOverview: vi.fn(),
  listPlatformKnowledgeBases: vi.fn(),
}));

const initialGateway: EmbeddingGateway = {
  id: "custom-embedding",
  source: "custom",
  name: "Embedding Gateway",
  baseUrl: "https://first.example.test/v1",
  revision: 4,
  models: [{ providerId: "openai", modelId: "BAAI/bge-m3", embeddingDimension: 1024 }],
};
const otherGateway: EmbeddingGateway = {
  ...initialGateway,
  baseUrl: "https://second.example.test/v1",
  revision: 20,
};
const initialModel: PlatformKnowledgeModel = {
  id: "knowledge-default",
  gatewayId: "custom-embedding",
  gatewayModel: "BAAI/bge-m3",
  displayName: "BAAI/bge-m3",
  type: "embedding",
  default: true,
  parameters: { embeddingDimension: 1024 },
  revision: 4,
  updatedBy: "first",
  updatedAt: "2026-11-15T00:00:00Z",
};
const otherModel: PlatformKnowledgeModel = { ...initialModel, revision: 12, updatedBy: "other" };

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.setItem("fusion-language", "zh-CN");
  vi.mocked(api.listManagedWorkspaces).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({
    builtin: { available: false, models: [] },
    custom: { gatewayId: "custom-embedding" },
  });
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.probeEmbeddingGateway).mockResolvedValue({ modelId: "BAAI/bge-m3", dimension: 1024 });
  vi.mocked(knowledge.getPlatformKnowledgeOverview).mockResolvedValue({
    knowledgeBaseCount: 0,
    articleCount: 0,
    articleBytes: 0,
    updatedAt: "2026-11-15T00:00:00Z",
  });
  vi.mocked(knowledge.listPlatformKnowledgeBases).mockResolvedValue({ data: [], total: 0 });
});
afterEach(cleanup);

it.each(["切账号", "卸载"] as const)(
  "保存失败后的状态重读pending时%s，迟到响应不能覆盖新作用域",
  async (action) => {
    let finishReread!: (value: EmbeddingGateway[]) => void;
    vi.mocked(api.getEmbeddingGateways)
      .mockResolvedValueOnce([initialGateway])
      .mockImplementationOnce(() => new Promise((resolve) => { finishReread = resolve; }))
      .mockResolvedValue([otherGateway]);
    vi.mocked(api.getPlatformEmbeddingCredentials)
      .mockResolvedValueOnce([{ gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 2 }])
      .mockResolvedValueOnce([{ gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 2 }])
      .mockResolvedValue([{ gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 10 }]);
    vi.mocked(api.listPlatformKnowledgeModels)
      .mockResolvedValueOnce([initialModel])
      .mockResolvedValueOnce([initialModel])
      .mockResolvedValue([otherModel]);
    vi.mocked(api.saveEmbeddingConnection)
      .mockRejectedValueOnce(new Error("default reference failed"))
      .mockImplementation(async (input) => ({
        gateway: { ...input.gateway, revision: input.expectedRevision + 1 },
        credential: { gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: (input.credential?.expectedRevision ?? 0) + 1 },
      }));
    vi.mocked(api.savePlatformKnowledgeModel).mockResolvedValue({ ...otherModel, revision: 13 });

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    client.setQueryData(["auth", "me"], {
      userId: "first",
      displayName: "第一个管理员",
      platformRole: "admin",
      isAdmin: true,
    });
    const router = createMemoryRouter(
      [{
        path: "/settings",
        element: (
          <SettingsDraftNavigationProvider>
            <KnowledgeAdminPage />
          </SettingsDraftNavigationProvider>
        ),
      }],
      { initialEntries: ["/settings?section=platform-knowledge&knowledgeTab=embedding"] },
    );
    const view = render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    const user = userEvent.setup();
    const secretInput = await screen.findByLabelText("Header Value");
    await waitFor(() => expect((secretInput as HTMLInputElement).disabled).toBe(false));
    fireEvent.change(secretInput, { target: { value: "Bearer first-secret" } });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(api.getEmbeddingGateways).toHaveBeenCalledTimes(2));
    expect(screen.getByRole("button", { name: /^正在保存/ })).toHaveProperty("disabled", true);

    if (action === "切账号") {
      await act(async () =>
        client.setQueryData(["auth", "me"], {
          userId: "other",
          displayName: "第二个管理员",
          platformRole: "admin",
          isAdmin: true,
        }),
      );
      await waitFor(() => expect(screen.getByLabelText("服务地址")).toHaveProperty("value", otherGateway.baseUrl));
      expect(screen.getByLabelText("Header Value")).toHaveProperty("value", "");
    } else {
      view.unmount();
    }

    await act(async () => finishReread([{ ...initialGateway, revision: 99 }]));
    expect(api.saveEmbeddingConnection).toHaveBeenCalledTimes(1);
    if (action === "切账号") {
      fireEvent.change(screen.getByLabelText("Header Value"), { target: { value: "Bearer other-secret" } });
      await user.click(screen.getByRole("button", { name: "保存配置" }));
      await waitFor(() =>
        expect(api.saveEmbeddingConnection).toHaveBeenLastCalledWith(
          expect.objectContaining({
            expectedRevision: 20,
            credential: expect.objectContaining({
              headerKey: "Authorization",
              headerValue: "Bearer other-secret",
              expectedRevision: 10,
            }),
          }),
        ),
      );
    } else {
      expect(api.getEmbeddingGateways).toHaveBeenCalledTimes(2);
    }
  },
);
