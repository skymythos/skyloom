// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { getOnboardingState, saveOnboardingState } from "../lib/onboarding-api";
import { loadSetupReadiness } from "../lib/onboarding-readiness";
import { OnboardingSandboxSetup } from "./onboarding-sandbox-setup";
import type { DevelopmentEnvironment, SandboxRuntimeCatalog } from "../lib/types";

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
vi.mock("../lib/http-api", async original => ({ ...await original<typeof import("../lib/http-api")>(), getCurrentIdentity: mockGetCurrentIdentity, listDevelopmentEnvironments: vi.fn(), getSandboxRuntimeOptions: vi.fn(), createDevelopmentEnvironment: vi.fn(), startDevelopmentEnvironment: vi.fn(), recheckDevelopmentEnvironmentServices: vi.fn() }));
vi.mock("../lib/onboarding-api", () => ({ getOnboardingState: vi.fn(), saveOnboardingState: vi.fn(), onboardingKey: (id: string) => ["account", "onboarding", id] }));
vi.mock("../lib/onboarding-readiness", async original => ({ ...await original<typeof import("../lib/onboarding-readiness")>(), loadSetupReadiness: vi.fn() }));

const catalog = {
  revision: 1,
  development: { images: [{ id: "ubuntu", name: "Ubuntu", operatingSystem: "ubuntu", image: "example.test/image" }], sizes: [{ id: "small", name: "标准", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }], defaultImageId: "ubuntu", defaultSizeId: "small" },
} as SandboxRuntimeCatalog;
function environment(status = "pending", healthy = false): DevelopmentEnvironment {
  return { id: "env", ownerId: "first-user", name: "我的 Sandbox", status, desiredState: "running", ready: status === "running", generation: 1,
    managedServices: healthy ? [{ id: "workspace-api", displayName: "Workspace API", port: 8081, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }] : [],
  } as DevelopmentEnvironment;
}
beforeEach(() => {
  vi.clearAllMocks();
  sessionStorage.clear();
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "first-user", platformRole: "member", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(getOnboardingState).mockResolvedValue({ version: 1, revision: 0, setupCompleted: false, tourCompleted: false, tourDismissed: false });
  vi.mocked(saveOnboardingState).mockResolvedValue({ version: 1, revision: 1, setupCompleted: true, tourCompleted: false, tourDismissed: false });
  vi.mocked(loadSetupReadiness).mockResolvedValue({ embeddingRequired: false, "personal-git": true, "personal-llm": true, "platform-git": false, "platform-webhook": false, "platform-llm": false, "platform-chat-agent": false, "platform-embedding": false });
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(api.getSandboxRuntimeOptions).mockResolvedValue(catalog);
  vi.mocked(api.createDevelopmentEnvironment).mockReset();
  vi.mocked(api.startDevelopmentEnvironment).mockReset();
  vi.mocked(api.recheckDevelopmentEnvironmentServices).mockReset().mockResolvedValue(environment("running", true));
});
afterEach(cleanup);
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const rendered = render(<QueryClientProvider client={client}><MemoryRouter><OnboardingSandboxSetup userId="first-user" /></MemoryRouter></QueryClientProvider>);
  return { client, ...rendered };
}
async function readyInitializationButton(name = "创建并初始化个人云电脑") {
  const button = await screen.findByRole("button", { name });
  await waitFor(() => expect(button.hasAttribute("disabled")).toBe(false));
  return button;
}
it("独立初始化组件没有 Sandbox 时显示创建入口，不展示管理面板", async () => {
  mount();
  await readyInitializationButton();
  expect(screen.queryByRole("tablist", { name: "云端实例详情" })).toBeNull();
  expect(screen.queryByRole("button", { name: /WebTerminal/ })).toBeNull();
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
  expect(saveOnboardingState).not.toHaveBeenCalled();
});

it("先配置再创建，双击只提交一次并验证服务健康", async () => {
  const { client } = mount();
  await readyInitializationButton();
  fireEvent.click(screen.getByRole("button", { name: "配置个人云电脑" }));
  const name = await screen.findByRole("textbox", { name: "环境名称" });
  fireEvent.change(name, { target: { value: "dev-one" } });
  fireEvent.click(screen.getByRole("button", { name: "应用配置" }));
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
  let finish!: (value: DevelopmentEnvironment) => void;
  let current: DevelopmentEnvironment | undefined;
  vi.mocked(api.listDevelopmentEnvironments).mockImplementation(async () => current ? [current] : []);
  vi.mocked(api.createDevelopmentEnvironment).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const create = screen.getByRole("button", { name: "创建并初始化个人云电脑" });
  fireEvent.click(create); fireEvent.click(create);
  await waitFor(() => expect(api.createDevelopmentEnvironment).toHaveBeenCalledTimes(1));
  expect(api.createDevelopmentEnvironment).toHaveBeenCalledWith(expect.objectContaining({ name: "dev-one", imageTemplateId: "ubuntu", size: "small", idleTimeoutMinutes: 60, actionId: expect.stringMatching(/^onboarding-/) }));
  current = environment("pending");
  await act(async () => { finish(current!); });
  await screen.findByRole("list", { name: "个人云电脑初始化进度" });
  expect(screen.queryByText("个人云电脑已就绪")).toBeNull();
  current = environment("running");
  vi.mocked(api.recheckDevelopmentEnvironmentServices).mockResolvedValue(current);
  await act(async () => { client.setQueryData(["personal-development-environment", "first-user"], [current]); });
  await waitFor(() => expect(api.recheckDevelopmentEnvironmentServices).toHaveBeenCalledTimes(1));
  expect(screen.queryByText("个人云电脑已就绪")).toBeNull();
  current = environment("running", true);
  await act(async () => { client.setQueryData(["personal-development-environment", "first-user"], [current]); });
  await screen.findByText("个人云电脑已就绪");
  expect(saveOnboardingState).not.toHaveBeenCalled();
});

it("读取失败不能把未知状态当成没有实例", async () => {
  vi.mocked(api.listDevelopmentEnvironments).mockRejectedValue(new Error("offline"));
  mount();
  await screen.findByText("云电脑状态待确认");
  expect(screen.queryByRole("button", { name: "创建并初始化个人云电脑" })).toBeNull();
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
});

it("已有健康环境沿用，首次引导仍不展示终端或安装管理", async () => {
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([environment("running", true)]);
  mount();
  await screen.findByText("个人云电脑已就绪");
  expect(screen.queryByRole("tablist")).toBeNull();
  expect(screen.queryByRole("button", { name: /WebTerminal/ })).toBeNull();
  expect(screen.queryByRole("button", { name: /安装 Skill/ })).toBeNull();
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
});

it("创建响应丢失时回读已创建实例，不能再建一台", async () => {
  let current: DevelopmentEnvironment | undefined;
  vi.mocked(api.listDevelopmentEnvironments).mockImplementation(async () => current ? [current] : []);
  vi.mocked(api.createDevelopmentEnvironment).mockImplementation(async () => { current = environment("pending"); throw new Error("response_lost"); });
  mount();
  fireEvent.click(await readyInitializationButton());
  await screen.findByRole("list", { name: "个人云电脑初始化进度" });
  expect(api.createDevelopmentEnvironment).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("button", { name: "创建并初始化个人云电脑" })).toBeNull();
  expect(saveOnboardingState).not.toHaveBeenCalled();
});

it("POST与回读都失败时，刷新后仍使用原意图和配置", async () => {
  let offline = false;
  vi.mocked(api.listDevelopmentEnvironments).mockImplementation(async () => { if (offline) throw new Error("offline"); return []; });
  vi.mocked(api.createDevelopmentEnvironment).mockImplementation(async () => { offline = true; throw new Error("response_lost"); });
  const first = mount();
  fireEvent.click(await readyInitializationButton());
  await screen.findByText("初始化或状态检查未完成。请检查状态后重试，已有环境和配置会保留。");
  const intent = vi.mocked(api.createDevelopmentEnvironment).mock.calls[0][0];
  first.unmount();
  offline = false;
  let current: DevelopmentEnvironment | undefined;
  vi.mocked(api.listDevelopmentEnvironments).mockImplementation(async () => current ? [current] : []);
  vi.mocked(api.createDevelopmentEnvironment).mockImplementation(async () => { current = environment("pending"); return current; });
  mount();
  fireEvent.click(await readyInitializationButton("重试初始化"));
  await waitFor(() => expect(api.createDevelopmentEnvironment).toHaveBeenCalledTimes(2));
  expect(vi.mocked(api.createDevelopmentEnvironment).mock.calls[1][0]).toEqual(intent);
});

it("容量登记未完成的 creating 状态可以用原意图继续初始化", async () => {
  let current: DevelopmentEnvironment | undefined;
  vi.mocked(api.listDevelopmentEnvironments).mockImplementation(async () => current ? [current] : []);
  vi.mocked(api.createDevelopmentEnvironment).mockImplementation(async () => { current = environment("creating"); throw new api.HTTPClientError(500, "registration_failed", "failed"); });
  mount();
  fireEvent.click(await readyInitializationButton());
  const resume = await screen.findByRole("button", { name: "继续初始化" });
  const intent = vi.mocked(api.createDevelopmentEnvironment).mock.calls[0][0];
  vi.mocked(api.createDevelopmentEnvironment).mockImplementation(async () => { current = environment("pending"); return current; });
  fireEvent.click(resume);
  await waitFor(() => expect(api.createDevelopmentEnvironment).toHaveBeenCalledTimes(2));
  expect(vi.mocked(api.createDevelopmentEnvironment).mock.calls[1][0]).toEqual(intent);
  expect(api.startDevelopmentEnvironment).not.toHaveBeenCalled();
});

it("另一标签页抢先创建时，提交前回读后复用已有实例", async () => {
  mount();
  await readyInitializationButton();
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([environment("pending")]);
  fireEvent.click(screen.getByRole("button", { name: "创建并初始化个人云电脑" }));
  await screen.findByRole("list", { name: "个人云电脑初始化进度" });
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
});

it("已有 stopped 或 creating 实例无原意图时，用 Start恢复而不新建", async () => {
  let current = { ...environment("stopped"), desiredState: "stopped" };
  vi.mocked(api.listDevelopmentEnvironments).mockImplementation(async () => [current]);
  vi.mocked(api.startDevelopmentEnvironment).mockImplementation(async () => { current = environment("pending"); return current; });
  mount();
  fireEvent.click(await screen.findByRole("button", { name: "继续初始化" }));
  await waitFor(() => expect(api.startDevelopmentEnvironment).toHaveBeenCalledWith("env"));
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
});

it("已删除或恢复失败的原实例不能被首次流程重新创建", async () => {
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([{ ...environment("deleted"), deletedAt: "now" }]);
  mount();
  await screen.findByText("已有个人云电脑需要恢复，请联系管理员处理。原环境和数据将保留。");
  expect(screen.queryByRole("button", { name: "创建并初始化个人云电脑" })).toBeNull();
  expect(screen.queryByRole("button", { name: "继续初始化" })).toBeNull();
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
});

it("显式失效的镜像选择不能被平台默认值悄悄替换", async () => {
  sessionStorage.setItem("fusion:first-login-sandbox:first-user", JSON.stringify({ config: { name: "saved", imageTemplateId: "removed", size: "small", idleTimeoutMinutes: 60 } }));
  mount();
  const create = await screen.findByRole("button", { name: "创建并初始化个人云电脑" });
  expect(create.hasAttribute("disabled")).toBe(true);
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
});

it("创建前回读延迟期间退出，旧动作不能为新账号继续发送创建请求", async () => {
  const first = mount();
  await readyInitializationButton();
  let finish!: (values: DevelopmentEnvironment[]) => void;
  vi.mocked(api.listDevelopmentEnvironments).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  fireEvent.click(screen.getByRole("button", { name: "创建并初始化个人云电脑" }));
  await waitFor(() => expect(finish).toBeDefined());
  first.unmount();
  await act(async () => { finish([]); });
  expect(api.createDevelopmentEnvironment).not.toHaveBeenCalled();
  expect(first.client.getQueryData(["personal-development-environment", "first-user"])).toEqual([]);
  expect(sessionStorage.getItem("fusion:first-login-sandbox:first-user")).toBeNull();
});

it("引导概览展示规格上限而非请求量", async () => {
  vi.mocked(api.getSandboxRuntimeOptions).mockResolvedValue({
    ...catalog,
    development: {
      ...catalog.development,
      sizes: [{ id: "small", name: "标准", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 16384 }],
    },
  });
  mount();
  await readyInitializationButton();
  expect(screen.getByText("4 CPU · 16 GiB")).toBeTruthy();
  expect(screen.queryByText("2 CPU · 4 GiB")).toBeNull();
});

it("引导概览展示平台默认磁盘容量而非固定 50 GiB", async () => {
  vi.mocked(api.getSandboxRuntimeOptions).mockResolvedValue({
    ...catalog,
    development: {
      ...catalog.development,
      disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
      defaultDiskId: "disk-100",
    },
  });
  mount();
  await readyInitializationButton();
  expect(screen.getByText("100 GiB 持久卷")).toBeTruthy();
  expect(screen.queryByText("50 GiB 持久卷")).toBeNull();
});

it("目录包含 companion 规格时支持切换轻量云电脑并按 10 GiB 与 30 分钟默认配置创建", async () => {
  vi.mocked(api.getSandboxRuntimeOptions).mockResolvedValue({
    revision: 2,
    development: {
      images: [{ id: "ubuntu", name: "Ubuntu", operatingSystem: "ubuntu", image: "example.test/image" }],
      sizes: [
        { id: "companion-slim", name: "轻量协调型", tier: "companion", diskGiB: 10, cpuRequestMillis: 250, memoryRequestMiB: 768, cpuLimitMillis: 1000, memoryLimitMiB: 2048 },
        { id: "standard", name: "标准型", tier: "workstation", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 },
      ],
      disks: [{ id: "disk-50", name: "50 GiB", capacityGiB: 50 }],
      defaultDiskId: "disk-50",
      defaultImageId: "ubuntu",
      defaultSizeId: "standard",
    },
  } as SandboxRuntimeCatalog);
  vi.mocked(api.createDevelopmentEnvironment).mockResolvedValue(environment("pending"));

  mount();
  await readyInitializationButton();
  fireEvent.click(screen.getByText("轻量云电脑 + local-connector（推荐）"));
  fireEvent.click(screen.getByRole("button", { name: "创建并初始化个人云电脑" }));
  await waitFor(() => expect(api.createDevelopmentEnvironment).toHaveBeenCalledTimes(1));
  expect(api.createDevelopmentEnvironment).toHaveBeenCalledWith(
    expect.objectContaining({ size: "companion-slim", tier: "companion", idleTimeoutMinutes: 30 }),
  );
});
