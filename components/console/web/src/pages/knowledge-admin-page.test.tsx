// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";
import * as api from "../lib/http-api";
import * as knowledge from "../lib/platform-knowledge-api";
import { SettingsPage } from "./settings-page";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";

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
  discoverEmbeddingGatewayModels: vi.fn(),
  discoverLLMGatewayModels: vi.fn(),
  probeEmbeddingGateway: vi.fn(),
  saveEmbeddingConnection: vi.fn(),
  savePlatformKnowledgeModel: vi.fn(),
}));
vi.mock("../lib/platform-knowledge-api", async (original) => ({
  ...(await original<typeof import("../lib/platform-knowledge-api")>()),
  getPlatformKnowledgeOverview: vi.fn(),
  listPlatformKnowledgeBases: vi.fn(),
  getPlatformKnowledgeBase: vi.fn(),
  listPlatformKnowledgeArticles: vi.fn(),
  getPlatformKnowledgeArticle: vi.fn(),
}));
const base: knowledge.PlatformKnowledgeBase = {
  knowledgeBase: {
    id: "base",
    organizationId: "org",
    ownerWorkspaceId: "workspace",
    scope: "workspace",
    name: "产品手册",
    description: "团队产品资料",
    status: "active",
    revision: 1,
    createdBy: "admin",
    createdAt: "2026-11-15T00:00:00Z",
    updatedAt: "2026-11-15T00:00:00Z",
  },
  workspaceName: "研发工作区",
  articleCount: 7,
  articleBytes: 3072,
  updatedAt: "2026-11-15T00:00:00Z",
};
const article: knowledge.PlatformKnowledgeArticleDetail = {
  id: "doc",
  knowledgeBaseId: "base",
  title: "部署指南",
  sourceKind: "manual",
  contentType: "text/markdown",
  updatedAt: "2026-11-15T00:00:00Z",
  bytes: 12,
  indexStatus: "ready",
  previewAvailable: true,
  content: "真实文章正文",
};
const embeddingGateway = {
  id: "custom-embedding",
  source: "custom" as const,
  name: "Embedding Gateway",
  baseUrl: "https://embedding.example.test/v1",
  revision: 4,
  models: [{ providerId: "openai", modelId: "BAAI/bge-m3", embeddingDimension: 1024 }],
};
const embeddingModel = {
  id: "knowledge-default",
  gatewayId: "custom-embedding",
  gatewayModel: "BAAI/bge-m3",
  displayName: "BAAI/bge-m3",
  type: "embedding" as const,
  default: true,
  parameters: { embeddingDimension: 1024 },
  revision: 2,
  updatedBy: "admin",
  updatedAt: "2026-11-15T00:00:00Z",
};
beforeAll(async () => {
  await import("../components/knowledge-rich-markdown");
});
beforeEach(() => {
  vi.resetAllMocks();
  localStorage.setItem("fusion-language", "zh-CN");
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({
    userId: "admin",
    displayName: "管理员",
    platformRole: "admin",
    isAdmin: true,
    workspaceMemberships: [],
  });
  vi.mocked(api.listManagedWorkspaces).mockResolvedValue([
    {
      id: "workspace",
      name: "研发工作区",
      region: "local",
      public: false,
      organizationId: "org",
      status: "active",
      revision: 1,
      createdAt: "2026-11-15T00:00:00Z",
      updatedAt: "2026-11-15T00:00:00Z",
    },
  ]);
  vi.mocked(knowledge.getPlatformKnowledgeOverview).mockResolvedValue({
    knowledgeBaseCount: 120,
    articleCount: 4000,
    articleBytes: 8192,
    updatedAt: "2026-11-15T00:00:00Z",
  });
  vi.mocked(knowledge.listPlatformKnowledgeBases).mockResolvedValue({
    data: [base],
    total: 12,
  });
  vi.mocked(knowledge.getPlatformKnowledgeBase).mockResolvedValue(base);
  vi.mocked(knowledge.listPlatformKnowledgeArticles).mockResolvedValue({
    data: [article],
    total: 7,
  });
  vi.mocked(knowledge.getPlatformKnowledgeArticle).mockResolvedValue(article);
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([embeddingGateway]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({
    builtin: { available: false, models: [] },
    custom: { gatewayId: "custom-embedding" },
  });
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([
    { gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 2 },
  ]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([embeddingModel]);
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.discoverEmbeddingGatewayModels).mockResolvedValue(["BAAI/bge-m3"]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([]);
  vi.mocked(api.probeEmbeddingGateway).mockResolvedValue({ modelId: "BAAI/bge-m3", dimension: 1024 });
  vi.mocked(api.saveEmbeddingConnection).mockImplementation(async (input) => ({
    gateway: { ...input.gateway, revision: input.expectedRevision + 1 },
    credential: {
      gatewayId: input.gateway.id,
      configured: true,
      headerKey: input.credential?.headerKey ?? "Authorization",
      revision: (input.credential?.expectedRevision ?? 0) + 1,
    },
  }));
  vi.mocked(api.savePlatformKnowledgeModel).mockImplementation(async (input) => ({
    ...input,
    id: input.id || "knowledge-default",
    revision: input.expectedRevision + 1,
    updatedBy: "admin",
    updatedAt: "2026-11-15T00:00:00Z",
  }) as never);
});
afterEach(cleanup);
function mount(search = "?section=platform-knowledge") {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createMemoryRouter(
    [
      {
        path: "/w/:workspaceId/settings",
        element: (
          <SettingsDraftNavigationProvider>
            <SettingsPage />
          </SettingsDraftNavigationProvider>
        ),
      },
    ],
    { initialEntries: [`/w/workspace/settings${search}`] },
  );
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { router, client, user: userEvent.setup() };
}

describe("真实知识库管理页面", () => {
  it.each(["operations", "member"] as const)(
    "%s 不能读取任何平台知识数据或Embedding配置",
    async (platformRole) => {
      vi.mocked(api.getCurrentIdentity).mockResolvedValue({
        userId: "other",
        displayName: "其他用户",
        platformRole,
        isAdmin: false,
      });
      mount();
      await screen.findByText("仅平台管理员可以管理知识库。");
      expect(knowledge.getPlatformKnowledgeOverview).not.toHaveBeenCalled();
      expect(api.getEmbeddingGateways).not.toHaveBeenCalled();
    },
  );
  it("统计来自全平台API，搜索/筛选/排序/分页进入服务端请求并保留逐层返回上下文", async () => {
    const { user, router } = mount(
      "?section=platform-knowledge&q=产品&workspaceId=workspace&scope=workspace&sort=bytes&page=2&size=5",
    );
    expect(await screen.findByText("8 KiB")).toBeTruthy();
    expect(screen.getByText("4,000")).toBeTruthy();
    expect(screen.getByText("120")).toBeTruthy();
    await screen.findByRole("table", { name: "全平台知识库列表" });
    expect(knowledge.listPlatformKnowledgeBases).toHaveBeenCalledWith(
      {
        q: "产品",
        workspaceId: "workspace",
        scope: "workspace",
        sort: "bytes",
        page: 2,
        size: 5,
      },
      expect.any(AbortSignal),
    );
    await user.click(screen.getByRole("link", { name: "查看知识库 产品手册" }));
    await screen.findByRole("table", { name: "知识库文章列表" });
    fireEvent.change(screen.getByRole("searchbox", { name: "搜索文章" }), {
      target: { value: "指南" },
    });
    await waitFor(() =>
      expect(knowledge.listPlatformKnowledgeArticles).toHaveBeenLastCalledWith(
        {
          knowledgeBaseId: "base",
          q: "指南",
          sort: "updated",
          page: 1,
          size: 10,
        },
        expect.any(AbortSignal),
      ),
    );
    await user.click(
      await screen.findByRole("link", { name: "阅读文章 部署指南" }),
    );
    expect(await screen.findByText("真实文章正文")).toBeTruthy();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    await user.click(screen.getByRole("link", { name: "返回文章列表" }));
    expect(
      await screen.findByRole("searchbox", { name: "搜索文章" }),
    ).toHaveProperty("value", "指南");
    await user.click(screen.getByRole("link", { name: "返回知识库列表" }));
    expect(
      await screen.findByRole("searchbox", { name: "搜索知识库" }),
    ).toHaveProperty("value", "产品");
    expect(new URLSearchParams(router.state.location.search).get("page")).toBe(
      "2",
    );
    await user.click(screen.getByRole("button", { name: "第 1 页" }));
    await waitFor(() =>
      expect(knowledge.listPlatformKnowledgeBases).toHaveBeenLastCalledWith(
        expect.objectContaining({ page: 1, sort: "bytes", q: "产品" }),
        expect.any(AbortSignal),
      ),
    );
    fireEvent.change(screen.getByRole("searchbox", { name: "搜索知识库" }), {
      target: { value: "新搜索" },
    });
    await waitFor(() =>
      expect(knowledge.listPlatformKnowledgeBases).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: "新搜索", page: 1 }),
        expect.any(AbortSignal),
      ),
    );
    await act(async () =>
      router.navigate(
        "?section=platform-knowledge&q=历史&sort=name&page=2&size=5",
      ),
    );
    await waitFor(() =>
      expect(
        screen.getByRole("searchbox", { name: "搜索知识库" }),
      ).toHaveProperty("value", "历史"),
    );
    expect(knowledge.listPlatformKnowledgeBases).toHaveBeenLastCalledWith(
      expect.objectContaining({ q: "历史", sort: "name", page: 2 }),
      expect.any(AbortSignal),
    );
  });
  it("直接打开二进制文章显示受权原文入口，不伪造正文", async () => {
    vi.mocked(knowledge.getPlatformKnowledgeArticle).mockResolvedValue({
      ...article,
      content: "",
      contentType: "application/pdf",
      previewAvailable: false,
    });
    mount("?section=platform-knowledge&knowledgeBase=base&document=doc");
    expect(
      await screen.findByText("此文章不支持文本预览，可查看原文。"),
    ).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "查看原文" }).getAttribute("href"),
    ).toBe(
      "/api/v1/platform-knowledge/article-content?knowledgeBaseId=base&documentId=doc",
    );
    expect(knowledge.getPlatformKnowledgeArticle).toHaveBeenCalledWith(
      "base",
      "doc",
      expect.any(AbortSignal),
    );
  });
  it("库列表失败可重试，空结果可清除筛选", async () => {
    vi.mocked(knowledge.listPlatformKnowledgeBases)
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValue({ data: [], total: 0 });
    const { user, router } = mount(
      "?section=platform-knowledge&q=missing&scope=public",
    );
    await user.click(await screen.findByRole("button", { name: "重试" }));
    await screen.findByText("没有匹配的知识库");
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    await waitFor(() =>
      expect(new URLSearchParams(router.state.location.search).has("q")).toBe(
        false,
      ),
    );
    expect(new URLSearchParams(router.state.location.search).has("scope")).toBe(
      false,
    );
  });
  it.each(["platform-embedding", "platform-knowledge-models"])(
    "旧%s入口进入知识库管理的Embedding页签",
    async (section) => {
      mount(`?section=${section}`);
      expect(
        await screen.findByRole("heading", { name: "知识库管理", level: 1 }),
      ).toBeTruthy();
      expect(
        await screen.findByRole("form", { name: "Embedding 服务" }),
      ).toBeTruthy();
      expect(
        screen
          .getByRole("tab", { name: "Embedding 服务" })
          .getAttribute("aria-selected"),
      ).toBe("true");
      expect(
        screen.queryByRole("heading", { name: "MaaS Gateway" }),
      ).toBeNull();
    },
  );
  it("内置服务默认展示极简启用状态并提供改用其他服务与恢复入口", async () => {
    vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({
      builtin: { available: true, gatewayId: "builtin-embedding", models: [{ modelId: "BAAI/bge-m3", embeddingDimension: 1024 }] },
      custom: { gatewayId: "custom-embedding" },
    });
    vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
    vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([
      { ...embeddingModel, gatewayId: "builtin-embedding" },
    ]);
    const { user } = mount("?section=platform-knowledge&knowledgeTab=embedding");
    expect(await screen.findByText("内置 Embedding 服务已启用")).toBeTruthy();
    const panel = screen.getByRole("tabpanel", { name: "Embedding 服务" });
    expect(within(panel).queryByLabelText("Header Value")).toBeNull();
    expect(within(panel).queryByLabelText("服务地址")).toBeNull();
    await user.click(within(panel).getByRole("button", { name: "改用其他服务" }));
    expect(await within(panel).findByLabelText("服务地址")).toBeTruthy();
    await user.click(within(panel).getByRole("button", { name: "恢复使用内置服务" }));
    expect(await screen.findByText("内置 Embedding 服务已启用")).toBeTruthy();
  });

  it("独立服务改目标必须新值，失败保留草稿，取消复原，成功清空密钥", async () => {
    vi.mocked(api.saveEmbeddingConnection).mockRejectedValueOnce(new Error("offline"));
    const { user } = mount("?section=platform-knowledge&knowledgeTab=embedding");
    const form = await screen.findByRole("form", { name: "Embedding 服务" });
    const endpoint = within(form).getByLabelText("服务地址");
    const key = within(form).getByLabelText("Header Key");
    const value = within(form).getByLabelText("Header Value");
    const modelInput = within(form).getByRole("combobox", { name: "Embedding 模型" });
    await waitFor(() => expect((value as HTMLInputElement).disabled).toBe(false));
    expect(value).toHaveProperty("value", "");
    expect(value).toHaveProperty("placeholder", "已配置，留空保持不变");
    expect(modelInput).toHaveProperty("value", "BAAI/bge-m3");

    fireEvent.change(endpoint, { target: { value: "https://new.example.test/v1/embeddings" } });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await screen.findByText("服务地址或 Header Key 已变更，请填写新的 Header Value。")).toBeTruthy();
    expect(api.saveEmbeddingConnection).not.toHaveBeenCalled();

    fireEvent.change(value, { target: { value: "Bearer replacement" } });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await screen.findByRole("alert");
    expect(endpoint).toHaveProperty("value", "https://new.example.test/v1/embeddings");
    expect(value).toHaveProperty("value", "Bearer replacement");

    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(endpoint).toHaveProperty("value", embeddingGateway.baseUrl);
    expect(value).toHaveProperty("value", "");

    fireEvent.change(value, { target: { value: "Bearer rotated" } });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(value).toHaveProperty("value", ""));
    expect(api.saveEmbeddingConnection).toHaveBeenLastCalledWith(
      expect.objectContaining({
        gateway: expect.objectContaining({ baseUrl: embeddingGateway.baseUrl }),
        expectedRevision: 4,
        credential: { headerKey: "Authorization", headerValue: "Bearer rotated", expectedRevision: 2 },
      }),
    );
    expect(key).toHaveProperty("value", "Authorization");
    expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
  });

  it("同一目标留空维持凭据，修改Header Key要求新值", async () => {
    const { user } = mount("?section=platform-knowledge&knowledgeTab=embedding");
    const keyInput = await screen.findByLabelText("Header Key");
    await waitFor(() => expect((screen.getByLabelText("Header Value") as HTMLInputElement).disabled).toBe(false));
    fireEvent.change(keyInput, { target: { value: "Authorization " } });
    expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
    expect(api.saveEmbeddingConnection).not.toHaveBeenCalled();

    fireEvent.change(keyInput, { target: { value: "X-API-Key" } });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await screen.findByText("服务地址或 Header Key 已变更，请填写新的 Header Value。")).toBeTruthy();
    expect(api.saveEmbeddingConnection).not.toHaveBeenCalled();
  });

  it("部分保存失败刷新CAS版本，保留凭据草稿并可重试完成", async () => {
    const nextGateway = { ...embeddingGateway, baseUrl: "https://changed.example.test/v1", revision: 5 };
    vi.mocked(api.getEmbeddingGateways)
      .mockResolvedValueOnce([embeddingGateway])
      .mockResolvedValue([nextGateway]);
    vi.mocked(api.getPlatformEmbeddingCredentials)
      .mockResolvedValueOnce([{ gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 2 }])
      .mockResolvedValue([{ gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 3 }]);
    vi.mocked(api.saveEmbeddingConnection)
      .mockResolvedValueOnce({ gateway: nextGateway, credential: { gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 3 } })
      .mockResolvedValueOnce({ gateway: { ...nextGateway, revision: 6 }, credential: { gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 4 } });
    vi.mocked(api.savePlatformKnowledgeModel)
      .mockRejectedValueOnce(new Error("default reference failed"))
      .mockResolvedValue({ ...embeddingModel, revision: 3 });

    const { user } = mount("?section=platform-knowledge&knowledgeTab=embedding");
    const endpoint = await screen.findByLabelText("服务地址");
    const value = screen.getByLabelText("Header Value");
    await waitFor(() => expect((value as HTMLInputElement).disabled).toBe(false));
    fireEvent.change(endpoint, { target: { value: nextGateway.baseUrl } });
    fireEvent.change(value, { target: { value: "Bearer partial" } });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await screen.findByRole("alert");
    expect(api.getEmbeddingGateways).toHaveBeenCalledTimes(2);

    fireEvent.change(value, { target: { value: "Bearer partial" } });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(value).toHaveProperty("value", ""));
    expect(api.saveEmbeddingConnection).toHaveBeenLastCalledWith(
      expect.objectContaining({
        expectedRevision: 5,
        credential: expect.objectContaining({ expectedRevision: 3 }),
      }),
    );
  });

  it("存在存量文章且变更向量维度时弹出确认框，确认后才提交保存", async () => {
    vi.mocked(api.discoverEmbeddingGatewayModels).mockResolvedValue(["BAAI/bge-m3", "other-768"]);
    vi.mocked(api.probeEmbeddingGateway).mockResolvedValue({ modelId: "other-768", dimension: 768 });
    const { user } = mount("?section=platform-knowledge&knowledgeTab=embedding");
    const modelInput = await screen.findByRole("combobox", { name: "Embedding 模型" });
    await waitFor(() => expect((screen.getByLabelText("Header Value") as HTMLInputElement).disabled).toBe(false));
    await user.clear(modelInput);
    await user.type(modelInput, "other-768");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/4,?000/)).toBeTruthy();
    expect(api.saveEmbeddingConnection).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "确认并保存" }));
    await waitFor(() => expect(api.savePlatformKnowledgeModel).toHaveBeenCalledTimes(1));
    expect(api.savePlatformKnowledgeModel).toHaveBeenCalledWith(
      expect.objectContaining({ gatewayModel: "other-768", parameters: { embeddingDimension: 768 } }),
    );
  });

  it("切换知识库管理页签保留密钥草稿并恢复隐藏，保存期间阻止重复提交", async () => {
    let finish!: (value: { gateway: typeof embeddingGateway; credential: { gatewayId: string; configured: boolean; headerKey: string; revision: number } }) => void;
    vi.mocked(api.saveEmbeddingConnection).mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    const { user } = mount("?section=platform-knowledge&knowledgeTab=embedding");
    const value = await screen.findByLabelText("Header Value");
    await waitFor(() => expect((value as HTMLInputElement).disabled).toBe(false));
    fireEvent.change(value, { target: { value: "Bearer secret" } });
    await user.click(screen.getByRole("button", { name: "显示 Header Value" }));
    expect(value).toHaveProperty("type", "text");
    await user.click(screen.getByRole("tab", { name: "知识库概览" }));
    await user.click(screen.getByRole("tab", { name: "Embedding 服务" }));
    expect(screen.getByLabelText("Header Value")).toHaveProperty("value", "Bearer secret");
    expect(screen.getByLabelText("Header Value")).toHaveProperty("type", "password");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await screen.findByRole("button", { name: /^正在保存/ })).toHaveProperty("disabled", true);
    expect(screen.getByRole("button", { name: "取消" })).toHaveProperty("disabled", true);
    expect(api.saveEmbeddingConnection).toHaveBeenCalledTimes(1);
    await act(async () => finish({ gateway: { ...embeddingGateway, revision: 5 }, credential: { gatewayId: "custom-embedding", configured: true, headerKey: "Authorization", revision: 3 } }));
    await waitFor(() => expect(value).toHaveProperty("value", ""));
  });

  it("真实组合下的独立 Embedding 服务表单保持三行排布、单一 h1 与单一保存入口", async () => {
    mount("?section=platform-knowledge&knowledgeTab=embedding");
    const form = await screen.findByRole("form", { name: "Embedding 服务" });
    const endpoint = within(form).getByLabelText("服务地址");
    const headerKey = within(form).getByLabelText("Header Key");
    const headerValue = within(form).getByLabelText("Header Value");
    const modelInput = within(form).getByRole("combobox", { name: "Embedding 模型" });

    const grid = form.querySelector('[data-slot="page-form-grid"]');
    expect(grid).toBeTruthy();
    const fields = Array.from(grid!.querySelectorAll(':scope > [data-slot="page-form-field"]'));
    expect(fields).toHaveLength(4);
    expect(fields[0]).toBe(endpoint.closest('[data-slot="page-form-field"]'));
    expect(fields[1]).toBe(headerKey.closest('[data-slot="page-form-field"]'));
    expect(fields[2]).toBe(headerValue.closest('[data-slot="page-form-field"]'));
    expect(fields[3]).toBe(modelInput.closest('[data-slot="page-form-field"]'));

    expect(fields[0].className.split(/\s+/)).toContain("@xl:col-span-2");
    expect(fields[1].className.split(/\s+/)).not.toContain("@xl:col-span-2");
    expect(fields[2].className.split(/\s+/)).not.toContain("@xl:col-span-2");
    expect(fields[3].className.split(/\s+/)).toContain("@xl:col-span-2");

    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
  });
});
