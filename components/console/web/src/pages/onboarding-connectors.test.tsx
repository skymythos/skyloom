// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { connectorEventsService, connectorEventsServiceSave } from "../api/generated/connector-events/connector-events";
import * as trackerApi from "../api/tracker-connectors";
import * as api from "../lib/http-api";
import * as onboarding from "../lib/onboarding-api";
import type { GitConnector } from "../lib/types";
import type { TrackerConnector } from "../api/generated/models";
import { OnboardingPage } from "./onboarding-page";
import { UserGuideProvider } from "../components/user-guide/user-guide-provider";

// 保留真实向导、Connector 卡片及后续个人清单，只替换网络边界。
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
  getCurrentIdentity: mockGetCurrentIdentity, listDevelopmentEnvironments: vi.fn(), getLLMGateways: vi.fn(),
  getPlatformLLMCredentials: vi.fn(), getPlatformAgentModel: vi.fn(), getEmbeddingGateways: vi.fn(),
  getEmbeddingGatewayOptions: vi.fn(), getPlatformEmbeddingCredentials: vi.fn(), listPlatformKnowledgeModels: vi.fn(),
  listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listAllAvailableModels: vi.fn(), getUserLLMCredentials: vi.fn(),
  listAdminGitConnectors: vi.fn(), saveGitConnector: vi.fn(),
}));
vi.mock("../api/tracker-connectors", () => ({
  listAdminTrackerConnectors: vi.fn(), saveAdminTrackerConnector: vi.fn(),
}));
vi.mock("../lib/onboarding-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/onboarding-api")>(),
  getOnboardingState: vi.fn(), getHiddenOnboardingConnectors: vi.fn(), getOnboardingRequirements: vi.fn(), saveOnboardingState: vi.fn(),
}));
let git: GitConnector[];
let tracker: TrackerConnector[];
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 1 } });
  vi.mocked(connectorEventsServiceSave).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 2 } });
  git = [{ id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: false, revision: 7 }, { id: "gitlab-com", name: "GitLab.com", provider: "gitlab", baseUrl: "https://gitlab.com", apiBaseUrl: "https://gitlab.com/api/v4", enabled: false, revision: 2 }];
  tracker = [{ id: "linear", name: "Linear", provider: "linear", baseUrl: "https://linear.app", apiBaseUrl: "https://api.linear.app/graphql", enabled: false, revision: 3 }];
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "admin", isAdmin: true, platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue({ version: 1, revision: 1, setupCompleted: false, tourCompleted: false, tourDismissed: false });
  vi.mocked(onboarding.getHiddenOnboardingConnectors).mockResolvedValue({ ids: [] });
  vi.mocked(onboarding.getOnboardingRequirements).mockResolvedValue({ embeddingRequired: true });
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(api.listGitConnectors).mockImplementation(async () => git.filter(row => row.enabled));
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([]);
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", name: "Gateway", baseUrl: "https://llm.example.com", revision: 1, protocols: ["openai-responses"], models: [{ logicalName: "chat", modelId: "chat", providerId: "openai", pricing: {}, supportedProtocols: ["openai-responses"] }] }]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: true, revision: 1 }]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue({ gatewayId: "llm", model: "chat", revision: 1, updatedBy: "admin", updatedAt: "2026-11-03T00:00:00Z" });
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([{ id: "embedding", source: "builtin", models: [{ modelId: "BAAI/bge-m3", embeddingDimension: 1024 }] }] as never);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: true, gatewayId: "embedding", models: [{ modelId: "BAAI/bge-m3", embeddingDimension: 1024 }] }, custom: { gatewayId: "custom" } });
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([{ gatewayId: "embedding", configured: true, revision: 1 }]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([{ type: "embedding", default: true, gatewayId: "embedding", gatewayModel: "BAAI/bge-m3", parameters: { embeddingDimension: 1024 } }] as never);
  vi.mocked(api.listAdminGitConnectors).mockImplementation(async () => git);
  vi.mocked(trackerApi.listAdminTrackerConnectors).mockImplementation(async () => tracker);
  vi.mocked(api.saveGitConnector).mockImplementation(async input => {
    const saved = { ...input.connector, revision: input.expectedRevision + 1 };
    git = git.map(row => row.id === saved.id ? saved : row);
    return saved;
  });
  vi.mocked(trackerApi.saveAdminTrackerConnector).mockImplementation(async input => {
    const saved = { ...input.connector, revision: input.expectedRevision + 1 };
    tracker = tracker.map(row => row.id === saved.id ? saved : row);
    return saved;
  });
});
afterEach(cleanup);
async function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w/onboarding?step=platform-git"]}><Routes><Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByRole("list", { name: "Connector 目录" });
  await waitFor(() => expect(save().hasAttribute("disabled")).toBe(false));
  return { ...view, client, user: userEvent.setup() };
}
const save = () => screen.getByRole("button", { name: "保存并继续" });
const toggle = (name: string) => screen.getByRole("switch", { name: `${name} 已启用` });
const personal = async () => {
  await screen.findByRole("heading", { level: 1, name: "平台公网地址" });
  await waitFor(() => expect(save().hasAttribute("disabled")).toBe(false));
  await userEvent.click(save());
  return screen.findByRole("heading", { level: 1, name: "从这里开始" });
};

it("默认全部关闭，只有父保存入口；允许不启用任何服务进入真实个人配置页", async () => {
  const { user } = await mount();
  expect(screen.getByRole("heading", { level: 1, name: "启用 Connector" })).toBeTruthy();
  expect(screen.getByText(/平台设置 → 连接与集成/)).toBeTruthy();
  expect(screen.getAllByRole("switch").map(item => item.getAttribute("aria-checked"))).toEqual(["false", "false", "false"]);
  expect(screen.getAllByRole("button", { name: "保存并继续" })).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "检查并继续" })).toBeNull();
  expect(screen.queryByRole("button", { name: "编辑" })).toBeNull();
  expect(screen.queryByLabelText(/Token|Header Value/)).toBeNull();
  await user.click(save());
  await personal();
  expect(api.saveGitConnector).not.toHaveBeenCalled();
  expect(trackerApi.saveAdminTrackerConnector).not.toHaveBeenCalled();
});
it("保留存量启用状态，不把展示目录当成重新初始化", async () => {
  git[0].enabled = true;
  const { user } = await mount();
  expect(toggle("GitHub").getAttribute("aria-checked")).toBe("true");
  await user.click(save());
  await personal();
  expect(api.saveGitConnector).not.toHaveBeenCalled();
});
it("选择只修改草稿，父提交按目录原地址和各自revision保存，再刷新就绪", async () => {
  const { user } = await mount();
  await user.click(toggle("GitHub")); await user.click(toggle("Linear"));
  expect(api.saveGitConnector).not.toHaveBeenCalled(); expect(trackerApi.saveAdminTrackerConnector).not.toHaveBeenCalled();
  await user.click(save()); await personal();
  expect(api.saveGitConnector).toHaveBeenCalledExactlyOnceWith({ connector: expect.objectContaining({ id: "github-com", enabled: true, baseUrl: "https://github.com" }), expectedRevision: 7 });
  expect(trackerApi.saveAdminTrackerConnector).toHaveBeenCalledExactlyOnceWith({ connector: expect.objectContaining({ id: "linear", enabled: true }), expectedRevision: 3 });
  expect(vi.mocked(api.saveGitConnector).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(trackerApi.saveAdminTrackerConnector).mock.invocationCallOrder[0]);
  expect(vi.mocked(api.listPlatformKnowledgeModels).mock.invocationCallOrder.at(-1)).toBeGreaterThan(vi.mocked(trackerApi.saveAdminTrackerConnector).mock.invocationCallOrder[0]);
});
it("取消一次选择后不提交；支持主动关闭存量服务", async () => {
  git[0].enabled = true;
  const { user } = await mount();
  await user.click(toggle("Linear")); await user.click(toggle("Linear")); await user.click(toggle("GitHub"));
  await user.click(save()); await personal();
  expect(trackerApi.saveAdminTrackerConnector).not.toHaveBeenCalled();
  expect(api.saveGitConnector).toHaveBeenCalledWith(expect.objectContaining({ connector: expect.objectContaining({ enabled: false }), expectedRevision: 7 }));
});
it("保存期间不刷新就绪或前进，整个选择区禁用", async () => {
  let finish!: (value: GitConnector) => void;
  vi.mocked(api.saveGitConnector).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const { user } = await mount();
  await user.click(toggle("GitHub"));
  const reads = vi.mocked(api.listPlatformKnowledgeModels).mock.calls.length;
  await user.click(save());
  expect(screen.getByRole("button", { name: "正在检查…" }).hasAttribute("disabled")).toBe(true);
  expect((toggle("Linear") as HTMLButtonElement).matches(":disabled")).toBe(true);
  expect(api.listPlatformKnowledgeModels).toHaveBeenCalledTimes(reads);
  await act(async () => finish({ ...git[0], enabled: true, revision: 8 }));
  await personal();
});
it("Git已保存而Tracker失败时保留剩余选择，重试不会重复写Git", async () => {
  const persist = vi.mocked(trackerApi.saveAdminTrackerConnector).getMockImplementation()!;
  vi.mocked(trackerApi.saveAdminTrackerConnector).mockRejectedValueOnce(new Error("offline")).mockImplementationOnce(persist);
  const { user } = await mount();
  await user.click(toggle("GitHub")); await user.click(toggle("Linear")); await user.click(save());
  await screen.findByRole("alert");
  expect(screen.getByRole("heading", { level: 1, name: "启用 Connector" })).toBeTruthy();
  expect(toggle("GitHub").getAttribute("aria-checked")).toBe("true");
  expect(toggle("Linear").getAttribute("aria-checked")).toBe("true");
  await waitFor(() => expect(save().hasAttribute("disabled")).toBe(false));
  await user.click(save()); await personal();
  expect(api.saveGitConnector).toHaveBeenCalledTimes(1);
  expect(trackerApi.saveAdminTrackerConnector).toHaveBeenCalledTimes(2);
});
it("Tracker目录失败不能以空目录放行，重试加载成功后才能继续", async () => {
  vi.mocked(trackerApi.listAdminTrackerConnectors).mockRejectedValueOnce(new Error("offline"));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w/onboarding?step=platform-git"]}><Routes><Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByText("无法读取 Connector 目录，请重试。");
  expect(save().hasAttribute("disabled")).toBe(true);
  await userEvent.click(screen.getByRole("button", { name: "重试" }));
  await screen.findByRole("list", { name: "Connector 目录" });
  await waitFor(() => expect(save().hasAttribute("disabled")).toBe(false));
});
it("空目录仍可继续，且不会写入虚构的Connector", async () => {
  git = []; tracker = [];
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w/onboarding?step=platform-git"]}><Routes><Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByText("暂无可启用的 Connector，可以继续。");
  await waitFor(() => expect(save().hasAttribute("disabled")).toBe(false));
  await userEvent.click(save()); await personal();
  expect(api.saveGitConnector).not.toHaveBeenCalled(); expect(trackerApi.saveAdminTrackerConnector).not.toHaveBeenCalled();
});
it("离开页面后停止剩余写请求与缓存更新", async () => {
  let finish!: (value: GitConnector) => void;
  vi.mocked(api.saveGitConnector).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const { user, unmount, client } = await mount();
  await user.click(toggle("GitHub")); await user.click(toggle("Linear")); await user.click(save());
  unmount();
  await act(async () => finish({ ...git[0], enabled: true, revision: 8 }));
  expect(trackerApi.saveAdminTrackerConnector).not.toHaveBeenCalled();
  expect(client.getQueryData<GitConnector[]>(["admin", "git-connectors"])?.[0].enabled).toBe(false);
});

it("在 UserGuideProvider 下渲染管理员步骤与个人清单均不显示新手引导按钮", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/w/w/onboarding?step=platform-git"]}>
        <UserGuideProvider>
          <Routes>
            <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
          </Routes>
        </UserGuideProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByRole("list", { name: "Connector 目录" });
  expect(screen.queryByRole("button", { name: /新手引导|Page guide/ })).toBeNull();
  await waitFor(() => expect(save().hasAttribute("disabled")).toBe(false));
  await userEvent.click(save());
  await personal();
  expect(screen.queryByRole("button", { name: /新手引导|Page guide/ })).toBeNull();
});
