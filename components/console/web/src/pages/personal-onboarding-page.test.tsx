// @vitest-environment jsdom
import { Suspense } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as onboarding from "../lib/onboarding-api";
import { OnboardingPage } from "./onboarding-page";
import { PersonalOnboardingPage } from "./personal-onboarding-page";
import { loadSetupReadiness } from "../lib/onboarding-readiness";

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
vi.mock("../lib/http-api", () => ({ getUserGitCredentials: vi.fn(), getUserLLMCredentials: vi.fn(), listAllAvailableModels: vi.fn(), listGitConnectors: vi.fn(), getCurrentIdentity: vi.fn(), listDevelopmentEnvironments: vi.fn(), beginGitAuthorization: vi.fn(), deleteUserGitCredential: vi.fn() }));
vi.mock("../lib/onboarding-readiness", async original => ({
  ...await original<typeof import("../lib/onboarding-readiness")>(),
  loadSetupReadiness: vi.fn().mockResolvedValue({ embeddingRequired: false, "platform-llm": true, "platform-chat-agent": true, "platform-embedding": true, "platform-git": true, "platform-webhook": true, "personal-git": true, "personal-llm": true }),
}));
vi.mock("../lib/onboarding-api", () => ({ getHiddenOnboardingConnectors: vi.fn(), getOnboardingState: vi.fn(), saveOnboardingState: vi.fn(), onboardingKey: (id: string) => ["account", "onboarding", id] }));
afterEach(cleanup);
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listGitConnectors).mockResolvedValue([
    { id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", enabled: true },
    { id: "gitlab", name: "公司 Git", provider: "gitlab", baseUrl: "https://git.example.test/team/", enabled: true },
  ] as never);
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([{ gatewayId: "gateway", gatewayName: "默认模型服务", gatewayBaseUrl: "https://api.apigo.ai/v1", logicalName: "model" }] as never);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(loadSetupReadiness).mockResolvedValue({ embeddingRequired: false, "platform-llm": true, "platform-chat-agent": true, "platform-embedding": true, "platform-git": true, "platform-webhook": true, "personal-git": true, "personal-llm": true });
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([]);
  vi.mocked(onboarding.getHiddenOnboardingConnectors).mockResolvedValue({ ids: [] });
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue(setupState());
  vi.mocked(onboarding.saveOnboardingState).mockResolvedValue(setupState(true, 5));
  vi.mocked(api.beginGitAuthorization).mockResolvedValue({ authorizationUrl: "https://git.example/oauth", expiresAt: "2099-01-01" });
  vi.mocked(api.deleteUserGitCredential).mockResolvedValue({ connectorId: "github", configured: false, revision: 2 });
});
function setupState(setupCompleted = false, revision = 4) {
  return { version: 1 as const, revision, setupCompleted, tourCompleted: false, tourDismissed: false };
}
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w/onboarding"]}><Routes><Route path="/w/w/onboarding" element={<PersonalOnboardingPage identity={{ userId: "u", displayName: "演示用户" } as never} workspaceId="w" destination="/w/w/tasks" />} /><Route path="/w/w/tasks" element={<div>正式任务页面</div>} /><Route path="/w/w/connectors" element={<div>连接管理页面</div>} /></Routes></MemoryRouter></QueryClientProvider>);
  return client;
}
async function openCredential(kind: "git" | "model") {
  const name = kind === "git" ? "配置 代码仓库" : "查看 模型服务";
  const trigger = await screen.findByRole("button", { name });
  await waitFor(() => expect(trigger.hasAttribute("disabled")).toBe(false));
  fireEvent.click(trigger);
  return screen.findByRole("dialog");
}

it("正式清单没有常驻密钥表单，可直接跳过且只写完成状态", async () => {
  mount();
  await screen.findByRole("heading", { name: "从这里开始" });
  expect(screen.queryByLabelText("访问令牌")).toBeNull();
  expect(screen.queryByLabelText("API Key")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "开始使用 SkyBot" }));
  await screen.findByText("正式任务页面");
  expect(onboarding.saveOnboardingState).toHaveBeenCalledExactlyOnceWith("complete-setup", 4);
  expect(api.beginGitAuthorization).not.toHaveBeenCalled();
});
it("目录读取失败显示状态未知并允许跳过", async () => {
  vi.mocked(api.listGitConnectors).mockRejectedValue(new Error("offline"));
  vi.mocked(api.listAllAvailableModels).mockRejectedValue(new Error("offline"));
  mount();
  await screen.findByText(/部分服务暂时无法读取/);
  expect(screen.getAllByText("状态未知")).toHaveLength(2);
  fireEvent.click(screen.getByRole("button", { name: "开始使用 SkyBot" }));
  await screen.findByText("正式任务页面");
});
it("首次引导按所选 Git 服务启动 OAuth，无令牌输入", async () => {
  vi.spyOn(window, "open").mockReturnValue(null);
  const user = userEvent.setup(); mount(); await openCredential("git");
  expect(screen.queryByLabelText("访问令牌")).toBeNull();
  await user.click(screen.getByRole("combobox", { name: "代码托管服务" }));
  await user.click(screen.getByRole("option", { name: "公司 Git" }));
  await user.click(screen.getByRole("button", { name: "前往授权" }));
  await waitFor(() => expect(api.beginGitAuthorization).toHaveBeenCalledWith({ connectorId: "gitlab", returnTo: "/w/w/connectors?connector=git%3Agitlab&authorizationReturn=1" }));
  expect(await screen.findByRole("link", { name: /授权窗口未打开/ })).toBeTruthy();
  expect(onboarding.saveOnboardingState).not.toHaveBeenCalled();
});
it("个人初始化只显示模型凭据状态，切换模型服务后仍无手动写入口", async () => {
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([
    { gatewayId: "gateway", gatewayName: "默认模型服务", gatewayBaseUrl: "https://api.apigo.ai/v1", logicalName: "coding" },
    { gatewayId: "other", gatewayName: "团队网关", logicalName: "backup" },
  ] as never);
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([{ gatewayId: "gateway", configured: true, revision: 6 }]);
  const user = userEvent.setup();
  mount();
  const dialog = await openCredential("model");
  expect(within(dialog).getByText("已就绪")).toBeTruthy();
  expect(within(dialog).queryByRole("link")).toBeNull();
  expect(within(dialog).queryByLabelText("API Key")).toBeNull();
  for (const name of ["保存凭据", "更新凭据", "撤销连接"]) expect(within(dialog).queryByRole("button", { name })).toBeNull();
  await user.click(within(dialog).getByRole("combobox", { name: "模型服务" }));
  await user.click(screen.getByRole("option", { name: "团队网关" }));
  expect(within(screen.getByRole("dialog")).getByText("尚未分配")).toBeTruthy();
});
it("目录移除所选服务时禁止授权", async () => {
  const client = mount(); await openCredential("git");
  await act(async () => client.setQueryData(["onboarding", "w", "hidden-connectors"], { ids: ["git-github"] }));
  await waitFor(() => expect(screen.getByRole("button", { name: "前往授权" }).hasAttribute("disabled")).toBe(true));
  expect(screen.getByRole("dialog").textContent).toContain("GitHub");
  expect(api.beginGitAuthorization).not.toHaveBeenCalled();
});
it("隐藏和禁用的服务不出现在选择器", async () => {
  vi.mocked(api.listGitConnectors).mockResolvedValue([
    { id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", enabled: false },
    { id: "gitlab", name: "公司 Git", provider: "gitlab", baseUrl: "https://git.test", enabled: true },
  ] as never);
  vi.mocked(onboarding.getHiddenOnboardingConnectors).mockResolvedValue({ ids: ["git-gitlab", "llm-gateway"] });
  mount();
  await screen.findByRole("heading", { name: "从这里开始" });
  await waitFor(() => expect(api.listGitConnectors).toHaveBeenCalled());
  expect(screen.getByRole("button", { name: "配置 代码仓库" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("button", { name: "查看 模型服务" }).hasAttribute("disabled")).toBe(true);
});
it("完成状态失败留页，重试读取最新版本", async () => {
  vi.mocked(onboarding.saveOnboardingState).mockRejectedValueOnce(new Error("conflict"));
  mount(); fireEvent.click(await screen.findByRole("button", { name: "开始使用 SkyBot" }));
  await screen.findByRole("alert");
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue(setupState(false, 8));
  fireEvent.click(screen.getByRole("button", { name: "开始使用 SkyBot" }));
  await screen.findByText("正式任务页面");
  expect(onboarding.saveOnboardingState).toHaveBeenLastCalledWith("complete-setup", 8);
});
it("首次管理连接先完成setup，完成后重进只返回而不重复写", async () => {
  mount(); fireEvent.click(await screen.findByRole("button", { name: "管理所有连接" }));
  await screen.findByText("连接管理页面");
  expect(onboarding.saveOnboardingState).toHaveBeenCalledOnce();
  cleanup(); vi.clearAllMocks();
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue(setupState(true));
  mount(); await screen.findByText("正式任务页面");
  expect(screen.queryByRole("heading", { name: "从这里开始" })).toBeNull();
  expect(onboarding.saveOnboardingState).not.toHaveBeenCalled();
});
it("已完成账号直接返回工作台，不显示初始化按钮", async () => {
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue(setupState(true));
  mount();
  await screen.findByText("正式任务页面");
  expect(onboarding.saveOnboardingState).not.toHaveBeenCalled();
});

it.each(["member", "operations", "admin"] as const)("完成的 %s 账号在旧URL变体中只返回合法目标", async platformRole => {
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "u", displayName: "用户", platformRole, workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue(setupState(true));
  for (const suffix of ["", "&review=1", "&review=1&step=personal-git", "&review=1&step=platform-llm"]) {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/w/onboarding?next=%2Fw%2Fw%2Ftasks${suffix}`]}><Routes>
      <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
      <Route path="/w/w/tasks" element={<div>合法返回目标</div>} />
    </Routes></MemoryRouter></QueryClientProvider>);
    await screen.findByText("合法返回目标");
    expect(screen.queryByRole("heading", { name: "从这里开始" })).toBeNull();
    cleanup();
  }
  expect(onboarding.saveOnboardingState).not.toHaveBeenCalled();
  expect(loadSetupReadiness).not.toHaveBeenCalled();
  expect(api.listDevelopmentEnvironments).not.toHaveBeenCalled();
  expect(api.listGitConnectors).not.toHaveBeenCalled();
  expect(api.listAllAvailableModels).not.toHaveBeenCalled();
  expect(api.getUserGitCredentials).not.toHaveBeenCalled();
  expect(api.getUserLLMCredentials).not.toHaveBeenCalled();
});
it("离开scope后中止后续完成写入", async () => {
  let finish!: (value: Awaited<ReturnType<typeof onboarding.getOnboardingState>>) => void;
  mount(); await screen.findByRole("button", { name: "开始使用 SkyBot" });
  vi.mocked(onboarding.getOnboardingState).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  fireEvent.click(screen.getByRole("button", { name: "开始使用 SkyBot" }));
  await waitFor(() => expect(finish).toBeDefined()); cleanup();
  await act(async () => finish(setupState()));
  expect(onboarding.saveOnboardingState).not.toHaveBeenCalled();
});
it("企业IM仅提供Bot专属身份绑定步骤，不伪造绑定状态或OAuth入口", async () => {
  mount(); fireEvent.click(await screen.findByRole("button", { name: "查看绑定方式 企业 IM" }));
  const dialog = await screen.findByRole("dialog");
  expect(dialog.textContent).toContain("打开它发给你的专属链接");
  expect(dialog.textContent).toContain("返回原来的聊天");
  expect(dialog.textContent).toContain("不查询个人绑定状态");
  expect(within(dialog).queryByRole("link")).toBeNull();
  expect(screen.queryByText("已绑定")).toBeNull();
});

it("模型凭据需要平台处理时可只读查看并完成引导", async () => {
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([{ gatewayId: "gateway", configured: false, needsReauthorization: true, revision: 6 }]);
  mount();
  const dialog = await openCredential("model");
  expect(within(dialog).getByText("需平台处理")).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: "关闭默认模型服务" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: "开始使用 SkyBot" }));
  await screen.findByText("正式任务页面");
});
it("撤销在嵌套确认层固定当前目标和版本，成功更新真实状态", async () => {
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 7 }]);
  const client = mount(); await openCredential("git");
  fireEvent.click(screen.getByRole("button", { name: "撤销连接" }));
  const confirm = await screen.findByRole("dialog", { name: "确认撤销连接" });
  await act(async () => client.setQueryData(["user", "u", "git-credentials"], [{ connectorId: "github", configured: true, revision: 9 }]));
  fireEvent.click(within(confirm).getByRole("button", { name: "撤销连接" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "确认撤销连接" })).toBeNull());
  expect(api.deleteUserGitCredential).toHaveBeenCalledExactlyOnceWith({ connectorId: "github", expectedRevision: 7 });
  expect(within(screen.getByRole("dialog")).getByText("未配置")).toBeTruthy();
});
it("凭据读取失败保留状态未知并禁写，不能当作未配置", async () => {
  vi.mocked(api.getUserLLMCredentials).mockRejectedValue(new Error("offline"));
  mount(); await openCredential("model");
  expect(within(screen.getByRole("dialog")).getByText("状态未知")).toBeTruthy();
  expect(screen.queryByLabelText("API Key")).toBeNull();
  expect(screen.queryByRole("button", { name: "保存凭据" })).toBeNull();
});
it("完成状态最初读取失败可重试，完成已有状态不会再写CAS", async () => {
  vi.mocked(onboarding.getOnboardingState).mockRejectedValueOnce(new Error("offline"));
  mount(); await screen.findByRole("alert");
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  await screen.findByRole("heading", { name: "从这里开始" });
  vi.mocked(onboarding.getOnboardingState).mockResolvedValue(setupState(true, 10));
  fireEvent.click(screen.getByRole("button", { name: "开始使用 SkyBot" }));
  await screen.findByText("正式任务页面");
  expect(onboarding.saveOnboardingState).not.toHaveBeenCalled();
});

it.each(["member", "operations", "admin"] as const)("%s 真实父页面完成setup后，延迟管理连接导航不被默认chat覆盖", async platformRole => {
  let ready = false;
  let release!: () => void;
  const pending = new Promise<void>(resolve => { release = () => { ready = true; resolve(); }; });
  function Connections() {
    if (!ready) throw pending;
    return <div>真实父路由连接管理</div>;
  }
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "u", displayName: "用户", platformRole, workspaceMemberships: [{ workspaceId: "w" }] } as never);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w/onboarding"]}><Suspense fallback={<div>路由加载中</div>}><Routes>
    <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
    <Route path="/w/w/connectors" element={<Connections />} />
    <Route path="/w/w/chat" element={<div>错误默认聊天页</div>} />
  </Routes></Suspense></MemoryRouter></QueryClientProvider>);
  const dialog = await openCredential("model");
  fireEvent.click(within(dialog).getByRole("button", { name: "关闭默认模型服务" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: "管理所有连接" }));
  await waitFor(() => expect(onboarding.saveOnboardingState).toHaveBeenCalledExactlyOnceWith("complete-setup", 4));
  await waitFor(() => expect(client.getQueryData(onboarding.onboardingKey("u"))).toMatchObject({ setupCompleted: true }));
  await act(async () => {});
  expect(screen.queryByText("错误默认聊天页")).toBeNull();
  await act(async () => release());
  await screen.findByText("真实父路由连接管理");
  expect(screen.queryByText("错误默认聊天页")).toBeNull();
});
