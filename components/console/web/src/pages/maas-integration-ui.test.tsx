// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as maas from "../lib/maas-integration-api";
import * as onboarding from "../lib/onboarding-api";
import type { AuthIdentity, LLMGateway } from "../lib/types";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";
import { PersonalOnboardingPage } from "./personal-onboarding-page";
import { LLMGatewayManagementSettings } from "./llm-gateway-management-settings";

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
  getCurrentIdentity: vi.fn(), getLLMGateways: vi.fn(), getPlatformLLMCredentials: vi.fn(), getPlatformAgentModel: vi.fn(), getDeveloperAgentCLIProfiles: vi.fn(), discoverLLMGatewayModels: vi.fn(),
  configureDeveloperAgentCLIProfile: vi.fn(), saveLLMGateway: vi.fn(), deleteLLMGateway: vi.fn(), selectPlatformAgentModel: vi.fn(), setPlatformLLMCredential: vi.fn(),
  getUserGitCredentials: vi.fn(), getUserLLMCredentials: vi.fn(), listAllAvailableModels: vi.fn(), listGitConnectors: vi.fn(), setUserGitCredential: vi.fn(), deleteUserGitCredential: vi.fn(),
}));
vi.mock("../lib/maas-integration-api", async original => ({ ...await original<typeof import("../lib/maas-integration-api")>(), getMaaSPlatformStatus: vi.fn(), getMaaSAccountStatus: vi.fn(), selectBuiltinMaaS: vi.fn(), retryMaaSAccount: vi.fn() }));
vi.mock("../lib/onboarding-api", () => ({ getHiddenOnboardingConnectors: vi.fn(), getOnboardingState: vi.fn(), saveOnboardingState: vi.fn(), onboardingKey: (id: string) => ["account", "onboarding", id] }));
const identity = { userId: "admin", platformRole: "admin", displayName: "管理员", isAdmin: true, workspaceMemberships: [] } as AuthIdentity;
const gateway: LLMGateway = { id: "builtin-maas", name: "内置模型服务", baseUrl: "https://gateway.example.test/v1", models: [], protocols: [], revision: 1 };
const platform: maas.MaaSPlatformStatus = { deploymentAvailable: true, selected: false, ready: false, revision: 0, consoleUrl: "https://maas.example.test", gatewayId: "builtin-maas" };
const account: maas.MaaSAccountStatus = { selected: true, state: "pending", consoleUrl: "https://maas.example.test", gatewayId: "builtin-maas" };

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  vi.mocked(api.getCurrentIdentity).mockResolvedValue(identity);
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue(null);
  vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue([]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([{ modelId: "local-model", supportedProtocols: ["openai-chat-completions"], contextWindowTokens: 32768, maxOutputTokens: 4096 }]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([]);
  vi.mocked(api.listGitConnectors).mockResolvedValue([]);
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue(platform);
  vi.mocked(maas.getMaaSAccountStatus).mockResolvedValue(account);
  vi.mocked(onboarding.getHiddenOnboardingConnectors).mockResolvedValue({ ids: [] });
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue({ version: 1, revision: 1, setupCompleted: false, tourCompleted: false, tourDismissed: false });
});
afterEach(cleanup);

function mount(kind: "platform" | "account" | "management" = "platform", actor = identity) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData(["auth", "me"], actor);
  const content = kind === "management" ? <LLMGatewayManagementSettings /> : kind === "platform" ? <LLMGatewaySettingsPage embedded mode="onboarding" /> : <PersonalOnboardingPage identity={identity} workspaceId="w" destination="/w/w/chat" />;
  render(<QueryClientProvider client={client}><MemoryRouter>{content}</MemoryRouter></QueryClientProvider>);
  return client;
}

it("真实首次LLM表单只在部署可选时提供内置入口，未选择不触发开户或保存", async () => {
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ ...platform, deploymentAvailable: false });
  mount();
  await screen.findByLabelText("LLM Gateway Key");
  expect(screen.queryByRole("button", { name: "使用内置 MaaS" })).toBeNull();
  expect(screen.queryByRole("link", { name: "打开 MaaS 控制台" })).toBeNull();
  expect(maas.selectBuiltinMaaS).not.toHaveBeenCalled();
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});

it("部署状态失败只提供显式刷新，切换手工方式不会反复重挂查询", async () => {
  vi.mocked(maas.getMaaSPlatformStatus).mockRejectedValue(new Error("unavailable"));
  mount();
  const user = userEvent.setup();
  await screen.findByText("暂时无法读取内置 MaaS 状态。");
  const initialCalls = vi.mocked(maas.getMaaSPlatformStatus).mock.calls.length;
  expect(initialCalls).toBeLessThanOrEqual(2);
  await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
  expect(screen.getByLabelText("LLM Gateway 地址")).toBeTruthy();
  expect(maas.getMaaSPlatformStatus).toHaveBeenCalledTimes(initialCalls);
  await user.click(screen.getByRole("button", { name: "刷新 MaaS 状态" }));
  await waitFor(() => expect(maas.getMaaSPlatformStatus).toHaveBeenCalledTimes(initialCalls + 1));
});

it("首次接入的七种方式属于同一单选组，切换预览不触发后台配置", async () => {
  mount();
  const builtin = await screen.findByRole("radio", { name: "内置 MaaS" });
  const group = builtin.closest('[role="radiogroup"]') as HTMLElement;
  expect(within(group).getAllByRole("radio").map(option => option.getAttribute("value"))).toEqual(["builtin", "apigo", "openrouter", "llmgateway", "new-api", "one-api", "custom"]);
  expect(screen.getAllByRole("radiogroup")).toHaveLength(1);
  expect(group.getAttribute("aria-orientation")).toBe("horizontal");
  expect(screen.queryByRole("button", { name: "使用内置 MaaS" })).toBeNull();
  fireEvent.click(builtin);
  expect(builtin.getAttribute("aria-checked")).toBe("true");
  expect(screen.getByRole("button", { name: "使用内置 MaaS" })).toBeTruthy();
  expect(screen.queryByLabelText("LLM Gateway Key")).toBeNull();
  expect(screen.queryByRole("button", { name: "添加自定义模型" })).toBeNull();
  expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  fireEvent.click(within(group).getByRole("radio", { name: "自建 LLM Gateway" }));
  expect(screen.getByLabelText("LLM Gateway 地址")).toBeTruthy();
  expect(screen.getByLabelText("LLM Gateway Key")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "使用内置 MaaS" })).toBeNull();
  expect(maas.selectBuiltinMaaS).not.toHaveBeenCalled();
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});

it("带品牌图标的接入选项保留方向键选择与表单切换", async () => {
  mount();
  const user = userEvent.setup();
  const builtin = await screen.findByRole("radio", { name: "内置 MaaS" });
  await user.click(builtin);
  expect(document.activeElement).toBe(builtin);
  await user.keyboard("{ArrowRight>}");
  await waitFor(() => expect(screen.getByRole("radio", { name: "APIGO" }).getAttribute("aria-checked")).toBe("true"));
  await user.keyboard("{/ArrowRight}");
  expect(screen.getByLabelText("LLM Gateway Key")).toBeTruthy();
  for (const [previous, name] of [["APIGO", "OpenRouter"], ["OpenRouter", "LLMGateway"], ["LLMGateway", "New API"], ["New API", "One API"], ["One API", "自建 LLM Gateway"]]) {
    screen.getByRole("radio", { name: previous }).focus();
    await user.keyboard("{ArrowRight>}");
    await waitFor(() => expect(screen.getByRole("radio", { name }).getAttribute("aria-checked")).toBe("true"));
    await user.keyboard("{/ArrowRight}");
  }
  expect(screen.getByLabelText("LLM Gateway 地址")).toBeTruthy();
  expect(maas.selectBuiltinMaaS).not.toHaveBeenCalled();
});

it("选择内置后保留真实凭据前置，准备成功才读取目录，个人Key不从浏览器提交", async () => {
  vi.mocked(maas.selectBuiltinMaaS).mockImplementation(async revision => {
    expect(revision).toBe(0);
    vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
    vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ ...platform, selected: true, revision: 1 });
    return { ...platform, selected: true, revision: 1 };
  });
  const client = mount();
  fireEvent.click(await screen.findByRole("radio", { name: "内置 MaaS" }));
  fireEvent.click(await screen.findByRole("button", { name: "使用内置 MaaS" }));
  await screen.findByText("正在准备内置 MaaS…");
  await waitFor(() => expect(screen.queryByLabelText("LLM Gateway Key")).toBeNull());
  const discover = screen.getByRole("button", { name: "读取模型" });
  expect(discover.hasAttribute("disabled")).toBe(true);
  const link = screen.getByRole("link", { name: "打开 MaaS 控制台" });
  expect(link.getAttribute("href")).toBe("https://maas.example.test");
  expect(link.getAttribute("rel")).toContain("noopener");
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, revision: 1 }]);
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ ...platform, selected: true, ready: true, revision: 1 });
  await client.invalidateQueries({ queryKey: maas.maasPlatformKey(identity.userId) });
  await screen.findByText("已连接");
  expect(link.parentElement).toBe(discover.parentElement);
  expect(screen.getAllByRole("button", { name: "读取模型" })).toHaveLength(1);
  await waitFor(() => expect(discover.hasAttribute("disabled")).toBe(false));
  fireEvent.click(discover);
  await screen.findByRole("checkbox", { name: "选择候选模型 local-model" });
  expect(api.discoverLLMGatewayModels).toHaveBeenCalledWith({ gatewayId: gateway.id, baseUrl: gateway.baseUrl, apiKey: undefined, catalogType: "custom" });
  expect(api.setPlatformLLMCredential).not.toHaveBeenCalled();
  expect(screen.queryByRole("heading", { name: "内置 MaaS" })).toBeNull();
  expect(screen.getAllByRole("heading", { name: "Gateway 连接" })).toHaveLength(1);
  expect(screen.getByRole("radio", { name: "内置 MaaS" }).getAttribute("aria-checked")).toBe("true");
  expect(screen.getByRole("radio", { name: "自建 LLM Gateway" }).hasAttribute("disabled")).toBe(false);
});

it("已有外部网关时可选择内置服务，预览不会静默保存或覆盖原连接", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, id: "custom", name: "现有网关" }]);
  mount();
  fireEvent.click(await screen.findByRole("radio", { name: "内置 MaaS" }));
  const select = await screen.findByRole("button", { name: "使用内置 MaaS" });
  expect(select.hasAttribute("disabled")).toBe(false);
  expect(maas.selectBuiltinMaaS).not.toHaveBeenCalled();
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});

it("已连接内置时可以来回切换，地址和模型草稿独立且明文Key不跨连接", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockImplementation(async id => id === gateway.id ? [{ gatewayId: gateway.id, configured: true, revision: 3 }] : []);
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ ...platform, selected: true, ready: true, revision: 1 });
  mount();
  const user = userEvent.setup();
  await screen.findByText("已连接");
  await user.click(screen.getByRole("radio", { name: "APIGO" }));
  expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("");
  await user.type(screen.getByLabelText("LLM Gateway Key"), "test-apigo-key");
  await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
  const url = screen.getByLabelText("LLM Gateway 地址");
  await user.clear(url);
  await user.type(url, "https://custom.example.test/v1");
  expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("");
  await user.click(screen.getByRole("radio", { name: "内置 MaaS" }));
  expect(screen.queryByLabelText("LLM Gateway Key")).toBeNull();
  await user.click(screen.getByRole("button", { name: "读取模型" }));
  await screen.findByRole("checkbox", { name: "选择候选模型 local-model" });
  expect(api.discoverLLMGatewayModels).toHaveBeenLastCalledWith({ gatewayId: gateway.id, baseUrl: gateway.baseUrl, apiKey: undefined, catalogType: "custom" });
  await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
  expect((screen.getByLabelText("LLM Gateway 地址") as HTMLInputElement).value).toBe("https://custom.example.test/v1");
  expect(screen.getByText("https://custom.example.test/v1/responses")).toBeTruthy();
  expect(screen.getByText("https://custom.example.test/v1/messages")).toBeTruthy();
  expect(screen.getByText("https://custom.example.test/v1/chat/completions")).toBeTruthy();
  await user.click(screen.getByRole("radio", { name: "APIGO" }));
  expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("");
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
  expect(maas.selectBuiltinMaaS).not.toHaveBeenCalled();
});

it("保存外部连接使用独立ID，重进页面恢复已保存连接且仍能切回内置", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockImplementation(async id => id === gateway.id ? [{ gatewayId: gateway.id, configured: true, revision: 3 }] : []);
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ ...platform, selected: true, ready: true, revision: 1 });
  vi.mocked(api.saveLLMGateway).mockImplementation(async input => {
    const saved = { ...input.gateway, revision: input.expectedRevision + 1 };
    vi.mocked(api.getLLMGateways).mockResolvedValue([gateway, saved]);
    return saved;
  });
  vi.mocked(api.setPlatformLLMCredential).mockImplementation(async input => ({ gatewayId: input.gatewayId, configured: true, revision: 1 }));
  mount();
  const user = userEvent.setup();
  await screen.findByText("已连接");
  await user.click(screen.getByRole("radio", { name: "APIGO" }));
  await user.type(screen.getByLabelText("LLM Gateway Key"), "test-external-key");
  await user.click(screen.getByRole("button", { name: "读取模型" }));
  await user.click(await screen.findByRole("checkbox", { name: "选择候选模型 local-model" }));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.setPlatformLLMCredential).toHaveBeenCalledWith({ gatewayId: "platform-apigo", apiKey: "test-external-key", expectedRevision: 0 }));
  expect(api.saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ id: "platform-apigo", baseUrl: "https://api.apigo.ai" }), expectedRevision: 0 });
  cleanup();
  mount();
  await screen.findByLabelText("LLM Gateway Key");
  expect(screen.getByRole("radio", { name: "APIGO" }).getAttribute("aria-checked")).toBe("true");
  expect(screen.getByRole("checkbox", { name: "选择候选模型 local-model" }).getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("radio", { name: "内置 MaaS" }));
  await screen.findByText("已连接");
  expect(screen.queryByLabelText("LLM Gateway Key")).toBeNull();
  expect(screen.queryByRole("checkbox", { name: "选择候选模型 local-model" })).toBeNull();
  expect(maas.selectBuiltinMaaS).not.toHaveBeenCalled();
  expect(api.saveLLMGateway).toHaveBeenCalledTimes(1);
  cleanup();
  mount();
  await screen.findByText("已连接");
  expect(screen.getByRole("radio", { name: "内置 MaaS" }).getAttribute("aria-checked")).toBe("true");
});

it("真实个人引导保留手工凭据冲突，安全重试后显示自动配置完成", async () => {
  vi.mocked(maas.getMaaSAccountStatus).mockResolvedValue({ ...account, state: "conflict" });
  vi.mocked(maas.retryMaaSAccount).mockResolvedValue({ ...account, state: "ready" });
  mount("account");
  expect(await screen.findByText(/已保留你手工配置的凭据/)).toBeTruthy();
  expect(screen.queryByLabelText("API Key")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "重试个人凭据配置" }));
  expect(await screen.findByText("个人模型凭据已自动配置")).toBeTruthy();
  expect(maas.retryMaaSAccount).toHaveBeenCalledExactlyOnceWith();
  expect(onboarding.saveOnboardingState).not.toHaveBeenCalled();
});

it("个人准备失败可重试，停用时不提供重试或MaaS入口", async () => {
  vi.mocked(maas.getMaaSAccountStatus).mockResolvedValue({ ...account, state: "failed" });
  vi.mocked(maas.retryMaaSAccount).mockRejectedValue(new Error("unavailable"));
  const client = mount("account");
  fireEvent.click(await screen.findByRole("button", { name: "重试个人凭据配置" }));
  await screen.findByRole("alert");
  client.setQueryData(maas.maasAccountKey(identity.userId), { ...account, state: "suspended" });
  expect(await screen.findByText("当前账号的 MaaS 访问已停用，请联系平台管理员。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "重试个人凭据配置" })).toBeNull();
  expect(screen.queryByRole("link", { name: "打开 MaaS 控制台" })).toBeNull();
});

it("管理入口保留模型目录和单一原生控制台入口，受管连接防止误编辑删除", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, revision: 1 }]);
  vi.mocked(maas.getMaaSPlatformStatus).mockResolvedValue({ ...platform, selected: true, ready: true, revision: 1 });
  mount("management");
  await screen.findByRole("button", { name: "添加模型" });
  expect(screen.getAllByRole("link", { name: "打开 MaaS 控制台" })).toHaveLength(1);
  expect(screen.getByRole("button", { name: "编辑网关 内置模型服务" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("button", { name: "删除网关 内置模型服务" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
  expect(screen.getAllByRole("heading", { name: "内置 MaaS" })).toHaveLength(1);
});

it("选择失败不显示连接成功，保留明确重试入口且不保存其他配置", async () => {
  vi.mocked(maas.selectBuiltinMaaS).mockRejectedValueOnce(new Error("unavailable"))
    .mockResolvedValueOnce({ ...platform, selected: true, revision: 1, error: "dependency_unavailable" });
  mount();
  fireEvent.click(await screen.findByRole("radio", { name: "内置 MaaS" }));
  fireEvent.click(await screen.findByRole("button", { name: "使用内置 MaaS" }));
  await screen.findByRole("alert");
  expect(screen.queryByText("内置 MaaS 已连接")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "使用内置 MaaS" }));
  await screen.findByRole("button", { name: "重试准备" });
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});

it("operations不调用仅平台管理员可读的部署状态", async () => {
  const actor = { ...identity, platformRole: "operations" as const, isAdmin: false };
  vi.mocked(api.getCurrentIdentity).mockResolvedValue(actor);
  mount("platform", actor);
  await screen.findByLabelText("LLM Gateway Key");
  expect(maas.getMaaSPlatformStatus).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "使用内置 MaaS" })).toBeNull();
});
