// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as rpc from "../lib/http-api";
import * as lcApi from "../lib/local-connector-api";
import * as skybotCapsApi from "../api/generated/skybot-capabilities/skybot-capabilities";
import type { DevelopmentEnvironment } from "../lib/types";
import { expectValidPageComposition } from "../test/page-composition-contract";
import { DevelopmentEnvironmentsPage } from "./development-environments-page";

vi.mock("../lib/http-api", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  return { ...actual, getBrowserFeature: vi.fn(), controlBrowserFeature: vi.fn(), getDevelopmentEnvironmentMetrics: vi.fn(), getSandboxRuntimeOptions: vi.fn(), listDevelopmentEnvironments: vi.fn(), createDevelopmentEnvironment: vi.fn(), deleteDevelopmentEnvironment: vi.fn(), startDevelopmentEnvironment: vi.fn(), stopDevelopmentEnvironment: vi.fn(), getDevelopmentEnvironmentUpgradePlan: vi.fn(), upgradeDevelopmentEnvironment: vi.fn(), getDevelopmentEnvironmentResourceUpgradePlan: vi.fn(), upgradeDevelopmentEnvironmentResources: vi.fn(), restoreDevelopmentEnvironment: vi.fn(), purgeDevelopmentEnvironment: vi.fn(), setDevelopmentEnvironmentIdlePolicy: vi.fn(), recheckDevelopmentEnvironmentServices: vi.fn(), listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn() };
});
vi.mock("../api/generated/skybot-capabilities/skybot-capabilities", () => ({
  skybotCapabilitiesList: vi.fn(),
  skybotCapabilityInstall: vi.fn(),
  skybotCapabilityToggle: vi.fn(),
  skybotCapabilityUninstall: vi.fn(),
  skybotCapabilitiesSync: vi.fn(),
}));
vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof import("../lib/local-connector-api")>()),
  getLocalConnectorStatus: vi.fn(),
}));
vi.mock("../components/sandbox-terminal", () => ({ SandboxTerminal: ({ ariaLabel, directWebSocketURL }: { ariaLabel: string; directWebSocketURL?: string }) => <div aria-label={ariaLabel} data-terminal-url={directWebSocketURL} /> }));

const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
const environment: DevelopmentEnvironment = { id: "env-1", ownerId: "user-a", name: "frontend-lab", size: "standard", imageTemplateId: "ubuntu", operatingSystem: "ubuntu", cpuMillis: 2000, memoryMiB: 4096, storageGiB: 50, pvcName: "dev-pvc-env-1", storageClassName: "local-path", status: "running", ready: true, desiredState: "running", managedServices: [{ id: "workspace-api", displayName: "Workspace API", port: 8081, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: "2026-09-05T08:00:00Z" } }, { id: "terminal", displayName: "Web Terminal", port: 17681, protocol: "websocket", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: "2026-09-05T08:00:00Z" } }], terminal: { host: "10.244.2.37", port: 17681, scope: "cluster" }, createdAt: "2026-09-03T08:00:00Z", updatedAt: "2026-09-03T08:00:00Z", generation: 1, idleTimeoutMinutes: 60, lastActivityAt: "2026-09-03T08:30:00Z", backupStatus: "disabled", legacyMigrationStatus: "not_applicable", agentCliProvisioning: "configured", agentClis: [{ cliId: "codex", state: "available" }] };

beforeEach(() => {
  vi.mocked(rpc.getBrowserFeature).mockResolvedValue({ id: "browser", version: "153.0.8010.12", state: "not_installed", installed: false, revision: 1, downloadedBytes: 0, totalBytes: 0, mode: "headless", updatedAt: "2026-10-21T00:00:00Z" });
  vi.mocked(rpc.getDevelopmentEnvironmentMetrics).mockResolvedValue({
    environmentId: "env-1",
    state: "running",
    window: "15m",
    sampledAt: "2026-10-21T00:05:00Z",
    cpuLimitMillis: 2000,
    cpuUsedMillis: 368,
    cpuUtilizationPercent: 18.4,
    memoryLimitBytes: 4096 * 1024 * 1024,
    memoryUsedBytes: 1360 * 1024 * 1024,
    memoryUtilizationPercent: 33.2,
    storageLimitBytes: 50 * 1024 * 1024 * 1024,
    storageUsedBytes: 16 * 1024 * 1024 * 1024,
    storageUtilizationPercent: 32,
    points: [
      { timestamp: "2026-10-21T00:00:00Z", cpuUsedMillis: 280, cpuUtilizationPercent: 14, memoryUsedBytes: 1200 * 1024 * 1024, memoryUtilizationPercent: 29.3 },
      { timestamp: "2026-10-21T00:05:00Z", cpuUsedMillis: 368, cpuUtilizationPercent: 18.4, memoryUsedBytes: 1360 * 1024 * 1024, memoryUtilizationPercent: 33.2 },
    ],
  });
  vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue({ revision: 1, development: { images: [{ id: "ubuntu", name: "Ubuntu", operatingSystem: "ubuntu", image: "registry.example/dev@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" }], sizes: [{ id: "standard", name: "标准型", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }], defaultImageId: "ubuntu", defaultSizeId: "standard" }, workflow: { image: "registry.example/workflow@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", resources: { id: "workflow", name: "固定", cpuRequestMillis: 250, memoryRequestMiB: 512, cpuLimitMillis: 2000, memoryLimitMiB: 2048 }, maxRetentionSeconds: 604800 }, serverless: { image: "registry.example/serverless@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", sizes: [{ id: "standard", name: "标准型", cpuRequestMillis: 500, memoryRequestMiB: 1024, cpuLimitMillis: 2000, memoryLimitMiB: 2048 }], defaultSizeId: "standard", maxRetentionSeconds: 604800 }, updatedAt: "2026-09-03T08:00:00Z" });
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(rpc.createDevelopmentEnvironment).mockResolvedValue(environment);
  vi.mocked(rpc.deleteDevelopmentEnvironment).mockResolvedValue({ ...environment, deletedAt: "2026-09-03T09:00:00Z", purgeAfter: "2026-09-10T09:00:00Z", desiredState: "stopped", status: "deleted", ready: false });
  vi.mocked(rpc.startDevelopmentEnvironment).mockResolvedValue(environment);
  vi.mocked(rpc.stopDevelopmentEnvironment).mockResolvedValue({ ...environment, desiredState: "stopped", status: "stopped", ready: false });
  vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValue({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "internal-pvc-uid", currentImage: "registry.example/development@sha256:old", targetImage: "registry.example/development@sha256:new", currentRevision: "1", targetRevision: "2", requiresStop: true, upgradeAvailable: true, upgradeInProgress: false });
  vi.mocked(rpc.upgradeDevelopmentEnvironment).mockResolvedValue({ ...environment, desiredState: "stopped", status: "stopped", ready: false });
  vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({ environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096, catalogRevision: 7, sizes: [{ id: "large", name: "大型", cpuRequestMillis: 4000, memoryRequestMiB: 8192, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }], requiresStop: true, upgradeInProgress: false });
  vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mockResolvedValue({ ...environment, size: "large", cpuMillis: 4000, memoryMiB: 8192, desiredState: "stopped", status: "stopped", ready: false });
  vi.mocked(rpc.restoreDevelopmentEnvironment).mockResolvedValue(environment);
  vi.mocked(rpc.purgeDevelopmentEnvironment).mockResolvedValue();
  vi.mocked(rpc.setDevelopmentEnvironmentIdlePolicy).mockResolvedValue(environment);
  vi.mocked(rpc.recheckDevelopmentEnvironmentServices).mockResolvedValue(environment);
  vi.mocked(rpc.listCapabilities).mockResolvedValue([]);
  vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(skybotCapsApi.skybotCapabilitiesList).mockResolvedValue({ code: "ok", info: "", data: { revision: 1, syncStatus: "synced", items: [] } });
  vi.mocked(skybotCapsApi.skybotCapabilityInstall).mockResolvedValue({ code: "ok", info: "", data: { revision: 2, syncStatus: "synced", items: [] } });
  vi.mocked(skybotCapsApi.skybotCapabilityToggle).mockResolvedValue({ code: "ok", info: "", data: { revision: 2, syncStatus: "synced", items: [] } });
  vi.mocked(skybotCapsApi.skybotCapabilityUninstall).mockResolvedValue({ code: "ok", info: "", data: { revision: 2, syncStatus: "synced", items: [] } });
  vi.mocked(skybotCapsApi.skybotCapabilitiesSync).mockResolvedValue({ code: "ok", info: "", data: { revision: 1, syncStatus: "synced", items: [] } });
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "unpaired",
    environmentTier: "companion",
    paired: false,
    online: false,
    revision: 0,
    dispatchedDirectories: [],
  });
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("DevelopmentEnvironmentsPage", () => {
  it("创建配置等待时显示忙碌状态，失败保留输入且重试只通知一次", async () => {
    const user = userEvent.setup();
    let fail!: (error: Error) => void;
    vi.mocked(rpc.createDevelopmentEnvironment).mockImplementationOnce(() => new Promise((_resolve, reject) => { fail = reject; })).mockResolvedValueOnce(environment);
    renderPage();
    await user.click(await screen.findByRole("button", { name: "新建云电脑" }));
    const input = screen.getByRole("textbox", { name: "环境名称" });
    await user.type(input, "frontend-lab");
    await user.click(screen.getByRole("button", { name: "创建云电脑" }));
    const saving = await screen.findByRole("button", { name: "正在保存…" });
    expect(saving.getAttribute("aria-busy")).toBe("true");
    expect(saving).toHaveProperty("disabled", true);
    expect(notify.success).not.toHaveBeenCalled();
    await act(async () => { fail(new Error("offline")); });
    await screen.findByRole("alert");
    expect(input).toHaveProperty("value", "frontend-lab");
    expect(notify.error).not.toHaveBeenCalled();
    expect(notify.success).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "创建云电脑" }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledTimes(2);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("停止请求等待期间立即显示进度并禁止重复操作", async () => {
    const user = userEvent.setup();
    let finish!: (value: DevelopmentEnvironment) => void;
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.stopDevelopmentEnvironment).mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    renderPage();
    await user.click(await screen.findByRole("button", { name: "停止 frontend-lab" }));
    const status = await screen.findByRole("status", { name: "云电脑运行状态" });
    expect(status.textContent).toBe("正在停止");
    expect(status.querySelector("svg")?.classList.contains("animate-spin")).toBe(true);
    expect(screen.getByRole("group", { name: "云电脑操作" }).getAttribute("aria-busy")).toBe("true");
    expect(screen.getByRole("button", { name: "打开 frontend-lab WebTerminal" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "停止 frontend-lab" }).hasAttribute("disabled")).toBe(true);
    expect(rpc.stopDevelopmentEnvironment).toHaveBeenCalledTimes(1);
    const stopped = { ...environment, desiredState: "stopped" as const, status: "stopped", ready: false };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
    await act(async () => finish(stopped));
    await waitFor(() => expect(status.textContent).toBe("已停止"));
    expect(screen.getByRole("group", { name: "云电脑操作" }).getAttribute("aria-busy")).toBe("false");
  });

  it("停止完成后直接使用返回状态，不等待列表刷新才显示完成", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValueOnce([environment]).mockImplementation(() => new Promise(() => {}));
    renderPage();
    await user.click(await screen.findByRole("button", { name: "停止 frontend-lab" }));
    const status = await screen.findByRole("status", { name: "云电脑运行状态" });
    await waitFor(() => expect(status.textContent).toBe("已停止"));
    expect(screen.getByRole("button", { name: "启动 frontend-lab" }).hasAttribute("disabled")).toBe(false);
  });

  it("停止失败显示可操作错误并保留实际运行状态", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.stopDevelopmentEnvironment).mockRejectedValue(new rpc.HTTPClientError(403, "development_environment.forbidden", "Kubernetes internal diagnostic"));
    renderPage();
    await user.click(await screen.findByRole("button", { name: "停止 frontend-lab" }));
    const error = await screen.findByRole("alert");
    expect(error.textContent).toContain("停止未完成");
    expect(error.textContent).toMatch(/权限/);
    expect(screen.getByRole("status", { name: "云电脑运行状态" }).textContent).toBe("运行中");
    expect(screen.queryByText("Kubernetes internal diagnostic")).toBeNull();
    await user.click(within(error).getByRole("button", { name: "刷新状态" }));
    await waitFor(() => expect(rpc.listDevelopmentEnvironments).toHaveBeenCalledTimes(3));
  });

  it("资源切换后到达的停止结果不会覆盖新开发机", async () => {
    const user = userEvent.setup();
    let finish!: (value: DevelopmentEnvironment) => void;
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.stopDevelopmentEnvironment).mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    const { client } = renderPage();
    await user.click(await screen.findByRole("button", { name: "停止 frontend-lab" }));
    const replacement = { ...environment, id: "env-2", ownerId: "user-b", name: "另一台开发机" };
    await act(async () => { client.setQueryData(["personal-development-environment"], [replacement]); });
    vi.mocked(rpc.listDevelopmentEnvironments).mockImplementation(() => new Promise(() => {}));
    await act(async () => finish({ ...environment, desiredState: "stopped", status: "stopped", ready: false }));
    expect(client.getQueryData<DevelopmentEnvironment[]>(["personal-development-environment"])?.[0].id).toBe("env-2");
    expect(await screen.findByRole("heading", { name: /另一台开发机/ })).toBeTruthy();
  });

  it("重新打开页面时仍显示后端停止进度，不因旧 ready 标志允许启动", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, desiredState: "stopped", status: "stopping" }]);
    renderPage();
    const status = await screen.findByRole("status", { name: "云电脑运行状态" });
    expect(status.textContent).toBe("正在停止");
    expect(screen.getByRole("group", { name: "云电脑操作" }).getAttribute("aria-busy")).toBe("true");
    expect(screen.getByRole("button", { name: "打开 frontend-lab WebTerminal" }).hasAttribute("disabled")).toBe(true);
  });

  it("旧本地页签参数只展示个人云 Sandbox", async () => {
    renderPage("/w/workspace-a/development-environments?environment=local");
    expect(await screen.findByText(/还没有个人云电脑/)).toBeTruthy();
    expect(screen.getByText("个人云电脑")).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "本地机器" })).toBeNull();
    expect(screen.queryByRole("button", { name: "登记机器" })).toBeNull();
  });

  it.each([
    [" ", "请输入环境名称。"],
    ["开".repeat(64), "环境名称不能超过 63 个字符。"],
    ["dev\u0001name", "环境名称不能包含控制字符或换行。"],
    ["dev\u2028name", "环境名称不能包含控制字符或换行。"],
    ["dev\u2029name", "环境名称不能包含控制字符或换行。"],
  ])("名称 %j 非法时就地提示、阻止提交，修正后可创建", async (name, message) => {
    const user = userEvent.setup();
    renderPage();
    await screen.findByText(/还没有个人云电脑/);
    await user.click(screen.getAllByRole("button", { name: "新建云电脑" })[0]);
    const input = screen.getByRole("textbox", { name: "环境名称" });
    await user.click(input);
    await user.paste(name);
    const error = screen.getByRole("alert");
    expect(error.textContent).toBe(message);
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(input.getAttribute("aria-describedby")).toContain(error.id);
    const submit = screen.getByRole("button", { name: "创建云电脑" });
    expect(submit.hasAttribute("disabled")).toBe(true);
    await user.click(submit);
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    expect((input as HTMLInputElement).value).toBe(name);
    await user.clear(input);
    await user.paste("  Alex 的 CloudDev  ");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(input.getAttribute("aria-invalid")).toBe("false");
    await user.click(submit);
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledWith(expect.objectContaining({ name: "Alex 的 CloudDev" })));
  });

  it("按 Unicode 码点接受 63 个 Emoji，并保留超长输入供修正", async () => {
    const user = userEvent.setup();
    renderPage();
    await screen.findByText(/还没有个人云电脑/);
    await user.click(screen.getAllByRole("button", { name: "新建云电脑" })[0]);
    const input = screen.getByRole("textbox", { name: "环境名称" });
    await user.click(input);
    await user.tab();
    expect(screen.getByRole("alert").textContent).toBe("请输入环境名称。");
    await user.click(input);
    await user.paste("🚀".repeat(64));
    expect(screen.getByRole("alert").textContent).toBe("环境名称不能超过 63 个字符。");
    expect((input as HTMLInputElement).value).toBe("🚀".repeat(64));
    await user.clear(input);
    await user.paste("🚀".repeat(63));
    expect(screen.queryByRole("alert")).toBeNull();
    await user.click(screen.getByRole("button", { name: "创建云电脑" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledWith(expect.objectContaining({ name: "🚀".repeat(63) })));
  });

  it("创建开发机不提供公钥选项", async () => {
    const user = userEvent.setup();
    renderPage();
    await screen.findByText(/还没有个人云电脑/);
    await user.click(screen.getAllByRole("button", { name: "新建云电脑" })[0]);
    expect(screen.getByRole("combobox", { name: "操作系统" })).toBeTruthy();
    await user.type(screen.getByRole("textbox", { name: "环境名称" }), "frontend-lab");
    await user.click(screen.getByRole("button", { name: "创建云电脑" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledWith(expect.objectContaining({ name: "frontend-lab" })));
  });

  it("以个人单机视图读取无 workspace 生命周期参数的状态，并说明 PVC 持久化", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    const { container } = renderPage();
    expect(await screen.findByRole("heading", { level: 1, name: /frontend-lab/ })).toBeTruthy();
    expect(screen.getByText("我的云电脑")).toBeTruthy();
    expect(await screen.findByRole("tablist", { name: "云端实例详情" })).toBeTruthy();
    expect(screen.getAllByRole("tab")).toHaveLength(3);
    expect(await screen.findByText("50 GiB 持久卷")).toBeTruthy();
    expect(screen.getByText(/停止不会丢失数据/)).toBeTruthy();
    expect(screen.getByText(environment.pvcName)).toBeTruthy();
    expect(screen.getByText("对象存储备份未启用")).toBeTruthy();
    expect(screen.getByRole("link", { name: "在此环境开始会话" }).getAttribute("href")).toBe("/w/workspace-a/chat");
    expect(screen.queryByText(/用量与配额|14 天|临时磁盘|5 个真实/)).toBeNull();
    expect(rpc.listDevelopmentEnvironments).toHaveBeenCalledWith();
    expectValidPageComposition(container);
  });

  it("详情概览展示资源上限而非调度请求量，缺省时回退请求量", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, cpuMillis: 2000, memoryMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 16384 }]);
    const first = renderPage();
    expect(await screen.findByText("4 vCPU / 16 GiB")).toBeTruthy();
    expect(screen.queryByText("2 vCPU / 4 GiB")).toBeNull();
    first.unmount();

    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    renderPage();
    expect(await screen.findByText("2 vCPU / 4 GiB")).toBeTruthy();
  });

  it("从更多菜单打开策略弹窗后回焦，保存成功关闭弹窗并刷新配置", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    renderPage();
    await selectEnvironmentAction(user, "设置 frontend-lab 空闲策略");
    await screen.findByRole("dialog", { name: "空闲自动停止" });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "frontend-lab 更多操作" })));
    await selectEnvironmentAction(user, "设置 frontend-lab 空闲策略");
    await user.click(await screen.findByRole("button", { name: "保存空闲策略" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(rpc.setDevelopmentEnvironmentIdlePolicy).toHaveBeenCalledWith("env-1", 60);
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
  });

  it("服务列表仅展示可见服务，切换 Skill / MCP 页签并支持旧 tab 参数回落至概览", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, managedServices: environment.managedServices.map((service) => service.id === "terminal" ? { ...service, displayName: "内部探针", userVisible: false } : service) }]);
    const { client, container } = renderPage("/w/workspace-a/development-environments?tab=storage");
    const services = await screen.findByRole("region", { name: "平台托管服务" });
    expect(within(services).getByText("Workspace API")).toBeTruthy();
    expect(screen.queryByText("内部探针")).toBeNull();
    await user.click(screen.getByRole("tab", { name: "Skill / MCP" }));
    expect(screen.queryByRole("region", { name: "平台托管服务" })).toBeNull();
    await screen.findByText("尚未安装任何 Skill 或 MCP");
    expectValidPageComposition(container);
    const calls = vi.mocked(skybotCapsApi.skybotCapabilitiesList).mock.calls.length;
    await user.click(screen.getByRole("tab", { name: "实例概览" }));
    client.setQueryData(["personal-development-environment"], [{ ...environment, name: "已更新名称" }]);
    expect(screen.getByRole("tab", { name: "实例概览" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("tab", { name: "Skill / MCP" }));
    expect(skybotCapsApi.skybotCapabilitiesList).toHaveBeenCalledTimes(calls);
    expect(screen.getByText("尚未安装任何 Skill 或 MCP")).toBeTruthy();
  });

  it("仅以开发机 id 发起停止、启动和空闲策略更新", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, desiredState: "stopped", status: "stopped", ready: false }]);
    renderPage();
    await user.click(await screen.findByRole("button", { name: "启动 frontend-lab" }));
    await waitFor(() => expect(rpc.startDevelopmentEnvironment).toHaveBeenCalledWith("env-1"));
    cleanup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    renderPage();
    await user.click(await screen.findByRole("button", { name: "停止 frontend-lab" }));
    await waitFor(() => expect(rpc.stopDevelopmentEnvironment).toHaveBeenCalledWith("env-1"));
    await selectEnvironmentAction(user, "设置 frontend-lab 空闲策略");
    await user.click(screen.getByRole("combobox", { name: "空闲自动停止" }));
    await user.click(screen.getByRole("option", { name: "永不停止" }));
    await user.click(screen.getByRole("button", { name: "保存空闲策略" }));
    await waitFor(() => expect(rpc.setDevelopmentEnvironmentIdlePolicy).toHaveBeenCalledWith("env-1", null));
  });

  it("用户区通知的一次性参数打开镜像升级并从地址栏清理", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/development-environments?upgrade=1"]}><Routes><Route path="/w/:workspaceId/development-environments" element={<><DevelopmentEnvironmentsPage /><LocationProbe /></>} /></Routes></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("dialog", { name: "升级云电脑镜像" })).toBeTruthy();
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/workspace-a/development-environments"));
  });

  it("点击一次确认升级即可由后端自动停机、更新镜像并重启", async () => {
    const user = userEvent.setup();
    const restarted = { ...environment, desiredState: "running" as const, status: "starting" as const, ready: false };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValueOnce([environment]).mockResolvedValue([restarted]);
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan)
      .mockResolvedValueOnce({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "hidden", currentImage: "registry.example/development@sha256:old", targetImage: "registry.example/development@sha256:new", currentRevision: "1", targetRevision: "2", requiresStop: true, upgradeAvailable: true, upgradeInProgress: false })
      .mockResolvedValueOnce({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "hidden", currentImage: "registry.example/development@sha256:old", targetImage: "registry.example/development@sha256:new", currentRevision: "1", targetRevision: "2", requiresStop: true, upgradeAvailable: true, upgradeInProgress: false })
      .mockResolvedValue({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "hidden", currentImage: "registry.example/development@sha256:new", targetImage: "registry.example/development@sha256:new", currentRevision: "2", targetRevision: "2", requiresStop: false, upgradeAvailable: false, upgradeInProgress: false });
    vi.mocked(rpc.upgradeDevelopmentEnvironment).mockResolvedValue(restarted);
    renderPage();
    await user.click(await screen.findByRole("button", { name: "更新" }));
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    expect(within(dialog).getByText("升级将自动重启云电脑")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "确认升级" }));
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironment).toHaveBeenCalledWith("env-1", "registry.example/development@sha256:new", "2"));
    expect(rpc.stopDevelopmentEnvironment).not.toHaveBeenCalled();
    expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();
    expect(within(dialog).queryByText("hidden")).toBeNull();
    expect(await within(dialog).findByText("镜像升级完成")).toBeTruthy();
  });

  it("升级计划未知或目标漂移时不宣称最新，并要求重新确认", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, desiredState: "stopped", status: "stopped", ready: false }]);
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockRejectedValueOnce(new Error("offline")).mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "hidden", currentImage: "registry.example/development@sha256:old", targetImage: "registry.example/development@sha256:new", currentRevision: "1", targetRevision: "2", requiresStop: false, upgradeAvailable: true, upgradeInProgress: false });
    vi.mocked(rpc.upgradeDevelopmentEnvironment).mockRejectedValueOnce(new rpc.HTTPClientError(409, "development_environment.upgrade_plan_changed", "changed"));
    renderPage();
    await selectEnvironmentAction(user, "检查 frontend-lab 镜像更新");
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    expect(await within(dialog).findByText(/不会显示“已是最新”/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "重试检查" }));
    await user.click(await within(dialog).findByRole("button", { name: "确认升级" }));
    expect(await within(dialog).findByText(/目标镜像已变化/)).toBeTruthy();
    expect(rpc.upgradeDevelopmentEnvironment).toHaveBeenCalledTimes(1);
  });

  it("升级提交期间禁用重复操作和关闭，保留 Dialog 焦点边界", async () => {
    const user = userEvent.setup();
    let resolve!: (value: DevelopmentEnvironment) => void;
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, desiredState: "stopped", status: "stopped", ready: false }]);
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValue({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "hidden", currentImage: "registry.example/development@sha256:old", targetImage: "registry.example/development@sha256:new", currentRevision: "1", targetRevision: "2", requiresStop: false, upgradeAvailable: true, upgradeInProgress: false });
    vi.mocked(rpc.upgradeDevelopmentEnvironment).mockImplementation(() => new Promise((done) => { resolve = done; }));
    renderPage();
    await user.click(await screen.findByRole("button", { name: "更新" }));
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    await user.click(within(dialog).getByRole("button", { name: "确认升级" }));
    expect(within(dialog).getByRole("button", { name: "关闭" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "升级云电脑镜像" })).toBeTruthy();
    resolve({ ...environment, desiredState: "stopped", status: "stopped", ready: false });
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironment).toHaveBeenCalledTimes(1));
  });

  it("同一镜像仅修订变化不显示有更新，进行中的 journal 显示继续升级与正在升级徽章", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, desiredState: "stopped", status: "upgrading", ready: false }]);
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValue({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "hidden", currentImage: "registry.example/development@sha256:same", targetImage: "registry.example/development@sha256:same", currentRevision: "1", targetRevision: "2", requiresStop: false, upgradeAvailable: true, upgradeInProgress: false });
    renderPage();
    expect(await screen.findByText("正在升级")).toBeTruthy();
    expect((await screen.findByRole("button", { name: "frontend-lab 更多操作" })).textContent).not.toContain("有更新");
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValue({ environmentId: "env-1", pvcName: "dev-pvc-env-1", pvcUid: "hidden", currentImage: "registry.example/development@sha256:old", targetImage: "registry.example/development@sha256:new", currentRevision: "1", targetRevision: "2", requiresStop: false, upgradeAvailable: true, upgradeInProgress: true });
    await selectEnvironmentAction(user, "检查 frontend-lab 镜像更新");
    expect(await screen.findByText("升级尚未完成")).toBeTruthy();
  });

  it("创建时提供 15 分钟到 24 小时或永不停止，并不传 workspace", async () => {
    const user = userEvent.setup();
    renderPage();
    await screen.findByText(/还没有个人云电脑/);
    await user.click(screen.getAllByRole("button", { name: "新建云电脑" })[0]);
    await user.type(screen.getByRole("textbox", { name: "环境名称" }), "frontend-lab");
    await user.click(screen.getByRole("combobox", { name: "空闲自动停止" }));
    await user.click(screen.getByRole("option", { name: "永不停止" }));
    await user.click(screen.getByRole("button", { name: "创建云电脑" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledWith({ name: "frontend-lab", imageTemplateId: "ubuntu", size: "standard", idleTimeoutMinutes: null }));
  });

  it("软删除显示七天恢复窗口，永久删除需要名称强确认", async () => {
    const user = userEvent.setup();
    const deleted = { ...environment, desiredState: "stopped" as const, status: "deleted" as const, ready: false, deletedAt: "2026-09-03T09:00:00Z", purgeAfter: "2026-09-10T09:00:00Z" };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([deleted]);
    renderPage();
    expect(await screen.findByText(/可在 7 天内恢复/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "恢复 frontend-lab" }));
    await waitFor(() => expect(rpc.restoreDevelopmentEnvironment).toHaveBeenCalledWith("env-1"));
    await user.click(screen.getByRole("button", { name: "永久删除 frontend-lab" }));
    const dialog = screen.getByRole("dialog", { name: "永久删除云电脑" });
    await user.type(screen.getByRole("textbox", { name: "确认名称" }), "frontend-lab");
    await user.click(within(dialog).getByRole("button", { name: "永久删除" }));
    await waitFor(() => expect(rpc.purgeDevelopmentEnvironment).toHaveBeenCalledWith("env-1", "frontend-lab"));
  });

  it("终端访问仍保留当前 Workspace 作为访问授权上下文", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    renderPage();
    await user.click(await screen.findByRole("button", { name: "打开 frontend-lab WebTerminal" }));
    expect(screen.getByRole("dialog", { name: "frontend-lab WebTerminal" })).toBeTruthy();
    expect((await screen.findByLabelText("frontend-lab 终端会话")).getAttribute("data-terminal-url")).toBe("/api/v1/workspaces/workspace-a/development-environments/env-1/terminal/ws");
    await user.click(screen.getByRole("button", { name: "关闭 WebTerminal" }));
    expect(screen.queryByLabelText("frontend-lab 终端会话")).toBeNull();
  });

  it("支持在 Skill / MCP 面板批量安装、切换启用状态与卸载，同步提示在云电脑未创建或已停止时仍可管理", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, desiredState: "stopped", status: "stopped", ready: false }]);
    const initialItems = [
      {
        kind: "mcp" as const, id: "mcp-linear", sourceType: "asset" as const, name: "linear", displayName: "Linear MCP",
        description: "Track issues", scope: "public" as const, enabled: true, status: "auth_required" as const,
        installedAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z",
      },
      {
        kind: "skill" as const, id: "skill-reader", sourceType: "capability" as const, name: "reader", displayName: "Reader Skill",
        description: "Read docs", scope: "workspace" as const, enabled: true, status: "ready" as const,
        installedAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z",
      },
    ];
    vi.mocked(skybotCapsApi.skybotCapabilitiesList).mockResolvedValue({
      code: "ok", info: "", data: { revision: 3, syncStatus: "pending_sandbox", items: initialItems },
    });
    vi.mocked(skybotCapsApi.skybotCapabilityToggle).mockResolvedValue({
      code: "ok", info: "", data: { revision: 4, syncStatus: "pending_sandbox", items: [initialItems[0], { ...initialItems[1], enabled: false }] },
    });
    vi.mocked(skybotCapsApi.skybotCapabilityUninstall).mockResolvedValue({
      code: "ok", info: "", data: { revision: 5, syncStatus: "pending_sandbox", items: [initialItems[1]] },
    });
    vi.mocked(rpc.listMarketplaceAssets).mockImplementation(async ({ scope, kind }) =>
      scope === "workspace" && kind === "mcp"
        ? [{ id: "asset-new-mcp", kind: "mcp", name: "new-mcp", displayName: "New Workspace MCP", scope: "workspace", status: "active", authorUserId: "user-a", maintainerUserIds: [], latestVersion: "1.0.0", releases: [{ id: "r1", assetId: "asset-new-mcp", version: "1.0.0", scope: "workspace", content: {}, digest: "sha", notes: "", publishedBy: "user-a", publishedAt: "2026-11-01T00:00:00Z" }], tagRevision: 1, revision: 1, createdAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z" }]
        : [] as never,
    );
    renderPage();
    await user.click(await screen.findByRole("tab", { name: "Skill / MCP" }));
    expect(await screen.findByText("待云电脑启动自动同步")).toBeTruthy();
    const authLink = screen.getByRole("link", { name: "前往配置 Linear MCP 授权" });
    expect(authLink.getAttribute("href")).toBe("/w/workspace-a/connectors?connector=mcp%3Amcp-linear");

    const toggleSwitch = screen.getByRole("switch", { name: "切换 Reader Skill 启用状态" });
    await user.click(toggleSwitch);
    await waitFor(() => expect(skybotCapsApi.skybotCapabilityToggle).toHaveBeenCalledWith(
      { kind: "skill", id: "skill-reader", enabled: false },
      expect.objectContaining({ headers: expect.objectContaining({ "Idempotency-Key": expect.any(String) }) }),
    ));

    await user.click(screen.getByRole("button", { name: "安装 Skill / MCP" }));
    const dialog = await screen.findByRole("dialog", { name: "安装 Skill / MCP 到 SkyBot" });
    await user.click(await within(dialog).findByRole("checkbox", { name: /New Workspace MCP/ }));
    await user.click(within(dialog).getByRole("button", { name: "安装所选 (1)" }));
    await waitFor(() => expect(skybotCapsApi.skybotCapabilityInstall).toHaveBeenCalledWith(
      { kind: "mcp", id: "asset-new-mcp", workspaceId: "workspace-a" },
      expect.objectContaining({ headers: expect.objectContaining({ "Idempotency-Key": expect.any(String) }) }),
    ));

    await user.click(screen.getByRole("button", { name: "从 SkyBot 卸载 Linear MCP" }));
    await waitFor(() => expect(skybotCapsApi.skybotCapabilityUninstall).toHaveBeenCalledWith(
      { kind: "mcp", id: "mcp-linear" },
      expect.objectContaining({ headers: expect.objectContaining({ "Idempotency-Key": expect.any(String) }) }),
    ));
  });

  it("未创建个人云电脑时也可通过 Skill / MCP 页签离线管理能力并支持失败重试同步", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    vi.mocked(skybotCapsApi.skybotCapabilitiesList).mockResolvedValue({
      code: "ok", info: "", data: { revision: 2, syncStatus: "sync_failed", syncError: "sandbox unreachable", items: [] },
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/development-environments?tab=extensions"]}><Routes><Route path="/w/:workspaceId/development-environments" element={<DevelopmentEnvironmentsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("同步异常")).toBeTruthy();
    expect(screen.getByText("sandbox unreachable")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重试同步" }));
    await waitFor(() => expect(skybotCapsApi.skybotCapabilitiesSync).toHaveBeenCalledTimes(1));
  });

  it.each([
    ["connection_refused", "异常 · 连接被拒绝"],
    ["health_endpoint_unavailable", "异常 · 健康接口不可用"],
    ["protocol_mismatch", "异常 · 协议握手失败"],
    ["timeout", "异常 · 检查超时"],
  ] as const)("区分服务探测错误 %s", async (code, label) => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, managedServices: [{ id: "terminal", displayName: "Web Terminal", port: 17681, protocol: "websocket", exposure: "internal", userVisible: true, health: { state: "unhealthy", code } }] }]);
    renderPage();
    expect(await screen.findByText(label)).toBeTruthy();
    expect(screen.getByText("运行中 · 1 项服务异常")).toBeTruthy();
    if (code === "health_endpoint_unavailable") expect(screen.getByText(/请联系管理员检查镜像版本与接口配置/)).toBeTruthy();
  });

  it("分别展示平台托管服务健康且不把单项异常误报为开发机停止", async () => {
	const degraded = {
		...environment,
		managedServices: [
			{ id: "workspace-api", displayName: "Workspace API", port: 8081, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: "2026-09-05T08:00:00Z" } },
			{ id: "terminal", displayName: "Web Terminal", port: 17681, protocol: "websocket", exposure: "internal", userVisible: true, health: { state: "unhealthy", checkedAt: "2026-09-05T08:00:00Z", code: "probe_failed" } },
		],
	} as DevelopmentEnvironment;
	vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([degraded]);
	renderPage();
	const services = await screen.findByRole("region", { name: "平台托管服务" });
	expect(within(services).getByText("Workspace API")).toBeTruthy();
	expect(within(services).getByText("8081 · HTTP")).toBeTruthy();
	expect(within(services).getByText("Web Terminal")).toBeTruthy();
	expect(within(services).getByText("17681 · WebSocket")).toBeTruthy();
	expect(screen.getByText("运行中 · 1 项服务异常")).toBeTruthy();
	expect(screen.getByRole("button", { name: "打开 frontend-lab WebTerminal" }).hasAttribute("disabled")).toBe(true);
	await userEvent.setup().click(within(services).getByRole("button", { name: "刷新状态" }));
	await waitFor(() => expect(rpc.recheckDevelopmentEnvironmentServices).toHaveBeenCalledWith("env-1"));
	expect(screen.queryByText("10.244.2.37")).toBeNull();
  });
});

describe("Sandbox 可选浏览器", () => {
  const initial = { id: "browser" as const, version: "153.0.8010.12", state: "not_installed" as const, installed: false, downloadCachePresent: false, revision: 1, downloadedBytes: 0, totalBytes: 0, mode: "headless" as const, updatedAt: "2026-10-21T00:00:00Z" };

  it("默认不下载，真实父页面启用后显示进度并可以停止下载；切到 Skill / MCP 不轮询功能接口", async () => {
    const user = userEvent.setup();
    let current: Awaited<ReturnType<typeof rpc.getBrowserFeature>> = initial;
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockImplementation(async () => current);
    vi.mocked(rpc.controlBrowserFeature).mockImplementation(async (input) => {
      expect(input.id).toBe(environment.id);
      expect(input.expectedRevision).toBe(current.revision);
      current = { ...current, state: input.action === "enable" ? "downloading" : "not_installed", revision: current.revision + 1, downloadedBytes: 32 << 20, totalBytes: 196 << 20 };
      return current;
    });
    renderPage("/w/workspace-a/development-environments?tab=extensions");
    await screen.findByRole("tab", { name: "Skill / MCP" });
    expect(rpc.getBrowserFeature).not.toHaveBeenCalled();
    expect(rpc.getDevelopmentEnvironmentMetrics).not.toHaveBeenCalled();
    await user.click(screen.getByRole("tab", { name: "实例概览" }));
    expect(rpc.controlBrowserFeature).not.toHaveBeenCalled();
    await user.click(await screen.findByRole("button", { name: "下载并启用" }));
    expect(await screen.findByText("已下载 32 MiB / 196 MiB")).toBeTruthy();
    expect(screen.getByRole("progressbar", { name: "正在下载" }).getAttribute("value")).toBe(String(32 << 20));
    await user.click(screen.getByRole("button", { name: "停止下载" }));
    expect(await screen.findByRole("button", { name: "下载并启用" })).toBeTruthy();
    const calls = vi.mocked(rpc.controlBrowserFeature).mock.calls;
    expect(calls.map(([input]) => input.action)).toEqual(["enable", "stop"]);
    expect(calls[0][0].operationId).not.toBe(calls[1][0].operationId);
  });

  it("旧版已下载时停止保留缓存，再启动和清理使用当前版本", async () => {
    const user = userEvent.setup();
    let current: Awaited<ReturnType<typeof rpc.getBrowserFeature>> = { ...initial, state: "stopped", installed: true, downloadCachePresent: true, downloadedBytes: 196 << 20 };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockImplementation(async () => current);
    vi.mocked(rpc.controlBrowserFeature).mockImplementation(async (input) => {
      expect(input.expectedRevision).toBe(current.revision);
      current = { ...current, revision: current.revision + 1, installed: input.action !== "uninstall", state: input.action === "start" ? "running" : input.action === "stop" ? "stopped" : "not_installed" };
      return current;
    });
    renderPage();
    await user.click(await screen.findByRole("button", { name: "启动浏览器" }));
    await user.click(await screen.findByRole("button", { name: "停止浏览器" }));
    expect(await screen.findByText("已停止")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "清理下载缓存" }));
    expect(await screen.findByRole("button", { name: "下载并启用" })).toBeTruthy();
    expect(vi.mocked(rpc.controlBrowserFeature).mock.calls.map(([input]) => input.action)).toEqual(["start", "stop", "uninstall"]);
  });

  it("预装浏览器只提供按需启停，读取和停止均不发安装或卸载命令", async () => {
    const user = userEvent.setup();
    let current: Awaited<ReturnType<typeof rpc.getBrowserFeature>> = { ...initial, state: "stopped", installed: true };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockImplementation(async () => current);
    vi.mocked(rpc.controlBrowserFeature).mockImplementation(async (input) => {
      expect(input.expectedRevision).toBe(current.revision);
      current = { ...current, state: input.action === "start" ? "running" : "stopped", revision: current.revision + 1 };
      return current;
    });
    renderPage();
    await screen.findByRole("button", { name: "启动浏览器" });
    expect(rpc.controlBrowserFeature).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "下载并启用" })).toBeNull();
    expect(screen.queryByRole("button", { name: "清理下载缓存" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "启动浏览器" }));
    await user.click(await screen.findByRole("button", { name: "停止浏览器" }));
    expect(await screen.findByRole("button", { name: "启动浏览器" })).toBeTruthy();
    expect(vi.mocked(rpc.controlBrowserFeature).mock.calls.map(([input]) => input.action)).toEqual(["start", "stop"]);
  });

  it("停止状态展示当前模式，切换有头模式时带 mode 启动", async () => {
    const user = userEvent.setup();
    let current: Awaited<ReturnType<typeof rpc.getBrowserFeature>> = { ...initial, state: "stopped", installed: true };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockImplementation(async () => current);
    vi.mocked(rpc.controlBrowserFeature).mockImplementation(async (input) => {
      expect(input.expectedRevision).toBe(current.revision);
      current = { ...current, revision: current.revision + 1, state: "running", mode: input.mode ?? current.mode };
      return current;
    });
    renderPage();
    const toggle = await screen.findByRole("switch", { name: "有头模式" });
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(screen.getByText("无头模式")).toBeTruthy();
    await user.click(toggle);
    await waitFor(() => expect(rpc.controlBrowserFeature).toHaveBeenCalledWith(expect.objectContaining({ id: "env-1", action: "start", mode: "headed" })));
    expect(screen.queryByText("无头模式")).toBeNull();
    expect(screen.getAllByText("有头模式")).toHaveLength(2);
    expect(screen.getByRole("switch", { name: "有头模式" }).getAttribute("aria-checked")).toBe("true");
  });

  it.each([true, undefined])("人工预览产生的零下载进度缓存仍可清理：%s", async (downloadCachePresent) => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockResolvedValue({ ...initial, state: "stopped", installed: true, downloadCachePresent });
    vi.mocked(rpc.controlBrowserFeature).mockResolvedValue({ ...initial, revision: 2 });
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "清理下载缓存" }));
    expect(rpc.controlBrowserFeature).toHaveBeenCalledWith(expect.objectContaining({ action: "uninstall" }));
  });

  it("未安装时切换有头模式先启用并携带 mode", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockResolvedValue(initial);
    vi.mocked(rpc.controlBrowserFeature).mockResolvedValue({ ...initial, state: "downloading", revision: 2 });
    renderPage();
    await user.click(await screen.findByRole("switch", { name: "有头模式" }));
    await waitFor(() => expect(rpc.controlBrowserFeature).toHaveBeenCalledWith(expect.objectContaining({ action: "enable", mode: "headed" })));
  });

  it("运行中切换模式先确认重启浏览器，确认后发送 start 且带 mode", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockResolvedValue({ ...initial, state: "running", installed: true, revision: 4 });
    vi.mocked(rpc.controlBrowserFeature).mockResolvedValue({ ...initial, state: "starting", installed: true, revision: 5, mode: "headed" });
    renderPage();
    await user.click(await screen.findByRole("switch", { name: "有头模式" }));
    const dialog = await screen.findByRole("dialog", { name: "切换浏览器运行模式？" });
    expect(within(dialog).getByText(/切换到有头模式会重启浏览器并中断当前浏览器会话/)).toBeTruthy();
    expect(rpc.controlBrowserFeature).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(rpc.controlBrowserFeature).not.toHaveBeenCalled();
    await user.click(screen.getByRole("switch", { name: "有头模式" }));
    await user.click(within(await screen.findByRole("dialog", { name: "切换浏览器运行模式？" })).getByRole("button", { name: "重启并切换" }));
    await waitFor(() => expect(rpc.controlBrowserFeature).toHaveBeenCalledWith(expect.objectContaining({ id: "env-1", action: "start", mode: "headed", expectedRevision: 4 })));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("运行中切换模式失败时提示结果未确认", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockResolvedValue({ ...initial, state: "running", installed: true });
    vi.mocked(rpc.controlBrowserFeature).mockRejectedValue(new Error("connection lost"));
    renderPage();
    await user.click(await screen.findByRole("switch", { name: "有头模式" }));
    await user.click(within(await screen.findByRole("dialog", { name: "切换浏览器运行模式？" })).getByRole("button", { name: "重启并切换" }));
    expect(await screen.findByText("操作结果尚未确认，请刷新状态后重试。")).toBeTruthy();
  });

  it("响应缺少 mode 时按无头展示且不崩溃", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockResolvedValue({ ...initial, state: "running", installed: true, mode: "" as never });
    renderPage();
    expect(await screen.findByText("无头模式")).toBeTruthy();
    expect(screen.getByRole("switch", { name: "有头模式" }).getAttribute("aria-checked")).toBe("false");
    expect(screen.queryByText("Unexpected Application Error!")).toBeNull();
  });

  it("旧版本明确提示更新，不显示未安装或启动按钮", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockRejectedValue(new rpc.HTTPClientError(503, "runtime_feature.unsupported", "old runtime"));
    renderPage();
    expect(await screen.findByText("当前云电脑版本尚不支持附加功能，请先检查镜像更新。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "下载并启用" })).toBeNull();
  });

  it("Sandbox 停止时不调用功能接口或伪造安装状态", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, ready: false, status: "stopped", desiredState: "stopped" }]);
    renderPage();
    expect(await screen.findByText("启动云电脑后，可查看和管理附加功能。")).toBeTruthy();
    expect(rpc.getBrowserFeature).not.toHaveBeenCalled();
  });

  it("受理结果返回前禁用重复点击，失败后保留重试入口", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockResolvedValue(initial);
    let rejectCommand!: (error: Error) => void;
    vi.mocked(rpc.controlBrowserFeature).mockImplementation(() => new Promise((_resolve, reject) => { rejectCommand = reject; }));
    renderPage();
    const enable = await screen.findByRole("button", { name: "下载并启用" });
    await user.click(enable);
    expect(enable.hasAttribute("disabled")).toBe(true);
    await user.click(enable);
    expect(rpc.controlBrowserFeature).toHaveBeenCalledTimes(1);
    rejectCommand(new Error("connection lost"));
    expect(await screen.findByText("操作结果尚未确认，请刷新状态后重试。")).toBeTruthy();
    await waitFor(() => expect(enable.hasAttribute("disabled")).toBe(false));
  });

  it.each([
    [false, "installation_failed", "下载或校验未完成，可以重试。其他任务不受影响。", "重试下载"],
    [true, "browser_exited", "浏览器进程已退出，可以重新启动，已安装组件仍保留。", "启动浏览器"],
    [true, "uninstall_failed", "下载缓存未完全清理，可以重试。", "清理下载缓存"],
  ])("失败状态 %s/%s 显示真实恢复入口", async (installed, errorCode, message, action) => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getBrowserFeature).mockResolvedValue({ ...initial, state: "failed", installed, errorCode, downloadCachePresent: errorCode === "uninstall_failed" });
    renderPage();
    expect(await screen.findByText(message)).toBeTruthy();
    expect(screen.getByRole("button", { name: action }).hasAttribute("disabled")).toBe(false);
  });
});

describe("个人开发机资源升配组合入口", () => {
  const stopped = { ...environment, desiredState: "stopped" as const, status: "stopped", ready: false };
  const large = { ...stopped, size: "large", cpuMillis: 4000, memoryMiB: 8192 };
  const open = async (user: ReturnType<typeof userEvent.setup>, label = "升级规格") => {
    await selectEnvironmentAction(user, label);
    return screen.findByRole("dialog", { name: "升级云电脑规格" });
  };
  const selectLarge = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(screen.getByRole("combobox", { name: "选择新规格" }));
    await user.click(await screen.findByRole("option", { name: /大型/ }));
  };

  it("运行中先停止，等待实际 stopped 后确认，成功显示新 CPU/MEM 并可启动", async () => {
    const user = userEvent.setup();
    let resolveStop!: (value: DevelopmentEnvironment) => void;
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.stopDevelopmentEnvironment).mockImplementation(() => new Promise((resolve) => { resolveStop = resolve; }));
    vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mockResolvedValue(large);
    renderPage();
    const dialog = await open(user);
    await selectLarge(user);
    expect(within(dialog).getByText(/中断正在运行的进程/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "停止并继续" }));
    expect(rpc.upgradeDevelopmentEnvironmentResources).not.toHaveBeenCalled();
    expect(within(dialog).getByRole("button", { name: "停止并继续" }).hasAttribute("disabled")).toBe(true);
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
    await act(async () => resolveStop(stopped));
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "确认升配" }).hasAttribute("disabled")).toBe(false));
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([large]);
    await user.click(within(dialog).getByRole("button", { name: "确认升配" }));
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironmentResources).toHaveBeenCalledWith("env-1", "large", 7));
    expect(await within(dialog).findByText(/升配完成/)).toBeTruthy();
    expect(screen.getAllByText("4 vCPU / 8 GiB").length).toBeGreaterThanOrEqual(1);
    await user.click(within(dialog).getByRole("button", { name: "启动云电脑" }));
    await waitFor(() => expect(rpc.startDevelopmentEnvironment).toHaveBeenCalledWith("env-1"));
  });

  it("无候选、读取失败与恢复失败只给出刷新或继续入口", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockRejectedValueOnce(new Error("offline")).mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096, catalogRevision: 7, sizes: [], requiresStop: false, upgradeInProgress: false });
    renderPage();
    const dialog = await open(user);
    expect(await within(dialog).findByText(/无法读取升配计划/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "重新检查" }));
    expect(await within(dialog).findByText("当前没有可升配规格。")).toBeTruthy();
    expect(within(dialog).queryByRole("button", { name: "确认升配" })).toBeNull();
  });

  it("进行中显示继续升配并禁止镜像升级、删除和启动", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...stopped, status: "resizing" }]);
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({ environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096, catalogRevision: 7, sizes: [{ id: "large", name: "大型", cpuRequestMillis: 4000, memoryRequestMiB: 8192, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }], requiresStop: false, upgradeInProgress: true, targetSize: "large" });
    renderPage();
    expect((await screen.findByRole("button", { name: "启动 frontend-lab" })).hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "frontend-lab 更多操作" }));
    expect(screen.getByRole("menuitem", { name: "检查 frontend-lab 镜像更新" }).getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByRole("menuitem", { name: "删除 frontend-lab" }).getAttribute("aria-disabled")).toBe("true");
    await user.click(screen.getByRole("menuitem", { name: "继续升配" }));
    expect(await screen.findByRole("button", { name: "继续升配" })).toBeTruthy();
  });

  it("目录变化 409 刷新计划后再次选择，网络结果不明刷新后显式重试", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
    const initialPlan = { environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096, catalogRevision: 7, sizes: [{ id: "large", name: "大型", cpuRequestMillis: 4000, memoryRequestMiB: 8192, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }], requiresStop: false, upgradeInProgress: false };
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValueOnce(initialPlan).mockResolvedValueOnce(initialPlan).mockResolvedValue({ ...initialPlan, catalogRevision: 8 });
    vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mockRejectedValueOnce(new rpc.HTTPClientError(409, "development_environment.resource_upgrade_plan_changed", "changed")).mockRejectedValueOnce(new Error("offline"));
    renderPage();
    const dialog = await open(user);
    await selectLarge(user);
    await user.click(within(dialog).getByRole("button", { name: "确认升配" }));
    expect(await within(dialog).findByText(/规格目录已变化/)).toBeTruthy();
    expect(within(dialog).queryByRole("button", { name: "确认升配结果或重试原请求" })).toBeNull();
    await waitFor(() => expect(vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mock.calls.length).toBeGreaterThanOrEqual(3));
    await user.click(within(dialog).getByRole("button", { name: "重新检查" }));
    await selectLarge(user);
    await user.click(within(dialog).getByRole("button", { name: "确认升配" }));
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironmentResources).toHaveBeenLastCalledWith("env-1", "large", 8));
    expect(await within(dialog).findByText(/操作结果未确认/)).toBeTruthy();
    await waitFor(() => expect(vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mock.calls.length).toBeGreaterThanOrEqual(5));
  });

  it("POST 响应丢失但资源已升配时，使用原规格和 revision 确认结果后可启动", async () => {
    const user = userEvent.setup();
    const after = { ...large };
    const initialPlan = { environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096, catalogRevision: 7, sizes: [{ id: "large", name: "大型", cpuRequestMillis: 4000, memoryRequestMiB: 8192, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }], requiresStop: false, upgradeInProgress: false };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValueOnce([stopped]).mockResolvedValue([after]);
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValueOnce(initialPlan).mockResolvedValueOnce(initialPlan).mockResolvedValue({ ...initialPlan, currentSize: "large", currentCpuMillis: 4000, currentMemoryMiB: 8192, sizes: [] });
    vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mockRejectedValueOnce(new Error("response lost")).mockResolvedValue(after);
    renderPage();
    const dialog = await open(user);
    await selectLarge(user);
    await user.click(within(dialog).getByRole("button", { name: "确认升配" }));
    await waitFor(() => expect(within(dialog).getByText("当前没有可升配规格。")).toBeTruthy());
    await user.click(await within(dialog).findByRole("button", { name: "确认升配结果或重试原请求" }));
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironmentResources).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mock.calls).toEqual([["env-1", "large", 7], ["env-1", "large", 7]]);
    expect(await within(dialog).findByText(/升配完成/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "启动云电脑" }));
    expect(rpc.startDevelopmentEnvironment).toHaveBeenCalledWith("env-1");
  });

  it("失败 journal 保留冻结目标并允许明确继续；恢复失败资源没有入口", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...stopped, status: "resizing" }]);
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({ environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096, catalogRevision: 7, sizes: [{ id: "large", name: "大型", cpuRequestMillis: 4000, memoryRequestMiB: 8192, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }], requiresStop: false, upgradeInProgress: true, targetSize: "large" });
    vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mockRejectedValueOnce(new Error("network"));
    const { client } = renderPage();
    const dialog = await open(user, "继续升配");
    expect(within(dialog).getByText("升配未完成，请继续升配。")).toBeTruthy();
    expect(within(dialog).getByText("升配保留现有数据卷。")).toBeTruthy();
    expect(within(dialog).queryByText(/等待云电脑完全停止|中断正在运行的进程/)).toBeNull();
    expect(within(dialog).getByRole("combobox", { name: "选择新规格" }).hasAttribute("disabled")).toBe(true);
    await user.click(within(dialog).getByRole("button", { name: "继续升配" }));
    expect(await within(dialog).findByText(/操作结果未确认/)).toBeTruthy();
    expect(rpc.upgradeDevelopmentEnvironmentResources).toHaveBeenCalledWith("env-1", "large", 7);
    await user.click(within(dialog).getByRole("button", { name: "重新检查" }));
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "继续升配" }).hasAttribute("disabled")).toBe(false));
    await user.click(within(dialog).getByRole("button", { name: "关闭" }));
    await act(async () => client.setQueryData(["personal-development-environment"], [{ ...stopped, status: "recovery_failed" }]));
    await user.click(screen.getByRole("button", { name: "frontend-lab 更多操作" }));
    expect(screen.getByRole("menuitem", { name: /升级规格|继续升配/ }).getAttribute("aria-disabled")).toBe("true");
  });

  it("固定请求量仅升配上限后，详情概览展示新上限", async () => {
    const user = userEvent.setup();
    const boosted = { ...stopped, size: "boost", cpuMillis: 2000, memoryMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 16384 };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({
      environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096,
      currentCpuLimitMillis: 2000, currentMemoryLimitMiB: 4096, catalogRevision: 7,
      sizes: [{ id: "boost", name: "高限", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 16384 }],
      requiresStop: false, upgradeInProgress: false,
    });
    vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mockResolvedValue(boosted);
    renderPage();
    expect(await screen.findByText("2 vCPU / 4 GiB")).toBeTruthy();
    const dialog = await open(user);
    await user.click(screen.getByRole("combobox", { name: "选择新规格" }));
    await user.click(await screen.findByRole("option", { name: /高限 · 4 vCPU \/ 16 GiB/ }));
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([boosted]);
    await user.click(within(dialog).getByRole("button", { name: "确认升配" }));
    expect(await within(dialog).findByText(/升配完成/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "关闭" }));
    expect(await screen.findByText("4 vCPU / 16 GiB")).toBeTruthy();
  });

  it("空状态和新建开发机弹窗展示平台默认磁盘容量而非固定 50 GiB", async () => {
    const user = userEvent.setup();
    const base = await rpc.getSandboxRuntimeOptions();
    vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue({
      ...base,
      development: {
        ...base.development,
        disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
        defaultDiskId: "disk-100",
      },
    });
    renderPage();
    expect(await screen.findByText(/100 GiB 持久卷/)).toBeTruthy();
    expect(screen.queryByText(/50 GiB/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "新建云电脑" }));
    const dialog = await screen.findByRole("dialog", { name: "新建云电脑" });
    expect(within(dialog).getByText(/将创建一台个人云电脑和 100 GiB 持久卷/)).toBeTruthy();
    expect(within(dialog).getByText("100 GiB 持久卷")).toBeTruthy();
    expect(within(dialog).queryByText(/50 GiB/)).toBeNull();
  });

  it("轻量云电脑在实例概览展示单行本机协同入口，并在独立本机连接页签完整管理配对与升配互斥提示", async () => {
    const user = userEvent.setup();
    const companionEnv: DevelopmentEnvironment = {
      ...environment,
      tier: "companion",
      size: "companion-slim",
      cpuMillis: 250,
      memoryMiB: 768,
      storageGiB: 10,
      status: "stopped",
      ready: false,
      desiredState: "stopped",
    };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([companionEnv]);
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({
      environmentId: "env-1",
      currentSize: "companion-slim",
      currentCpuMillis: 250,
      currentMemoryMiB: 768,
      catalogRevision: 8,
      sizes: [{ id: "standard", name: "标准型", tier: "workstation", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }],
      requiresStop: false,
      upgradeInProgress: false,
    });
    renderPage();
    expect(await screen.findByText("轻量云电脑")).toBeTruthy();
    expect(screen.getByText("本机目录协同（local-connector）")).toBeTruthy();
    const connectorTab = screen.getByRole("tab", { name: /本机连接/ });
    expect(connectorTab).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "安装并配对开源 SkyBot 本机客户端" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "前往本机连接 →" }));
    expect(await screen.findByText("尚未配对本机设备")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "安装并配对开源 SkyBot 本机客户端" })).toBeTruthy();

    const dialog = await open(user);
    await user.click(within(dialog).getByRole("combobox", { name: "选择新规格" }));
    await user.click(await screen.findByRole("option", { name: /标准型/ }));
    expect(await within(dialog).findByText("升配至完全体云电脑（单向互斥切换）")).toBeTruthy();
    expect(within(dialog).getByText(/session\.journal/)).toBeTruthy();
  });

  it("目录含轻量云电脑规格时，空态与新建弹窗支持双形态选择并按 10 GiB 与 30 分钟创建", async () => {
    const user = userEvent.setup();
    const base = await rpc.getSandboxRuntimeOptions();
    vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue({
      ...base,
      development: {
        ...base.development,
        sizes: [
          { id: "companion-slim", name: "轻量协调型", tier: "companion", diskGiB: 10, cpuRequestMillis: 250, memoryRequestMiB: 768, cpuLimitMillis: 1000, memoryLimitMiB: 2048 },
          { id: "standard", name: "标准型", tier: "workstation", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 },
        ],
        disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
        defaultDiskId: "disk-100",
        defaultSizeId: "standard",
      },
    });
    renderPage();

    expect(await screen.findByRole("radiogroup", { name: "选择云电脑形态" })).toBeTruthy();
    expect(screen.getByText("轻量云电脑 + local-connector（推荐）")).toBeTruthy();
    expect(screen.getByText("完全体云电脑（纯云端）")).toBeTruthy();
    expect(screen.getByText(/10 GiB 持久卷/)).toBeTruthy();
    expect(screen.getByRole("heading", { name: "安装并配对开源 SkyBot 本机客户端" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: /CLI/i })).toBeNull();
    expect(screen.queryByText(/connector pair|chmod \+x/)).toBeNull();

    await user.click(screen.getByRole("radio", { name: /完全体云电脑（纯云端）/ }));
    expect(screen.getByText(/100 GiB 持久卷/)).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "安装并配对开源 SkyBot 本机客户端" })).toBeNull();

    await user.click(screen.getByRole("radio", { name: /轻量云电脑 \+ local-connector/ }));
    expect(screen.getByText(/10 GiB 持久卷/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "新建云电脑" }));

    const dialog = await screen.findByRole("dialog", { name: "新建云电脑" });
    expect(within(dialog).getByRole("radiogroup", { name: "选择云电脑形态" })).toBeTruthy();
    expect(within(dialog).getByText("10 GiB 持久卷")).toBeTruthy();
    expect(within(dialog).queryByText(/100 GiB 持久卷/)).toBeNull();

    await user.type(within(dialog).getByRole("textbox", { name: "环境名称" }), "my-companion");
    await user.click(within(dialog).getByRole("button", { name: "创建云电脑" }));
    await waitFor(() =>
      expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledWith(
        expect.objectContaining({
          name: "my-companion",
          imageTemplateId: "ubuntu",
          size: "companion-slim",
          tier: "companion",
          idleTimeoutMinutes: 30,
        }),
      ),
    );
  });

  it("轻量云电脑已配对离线状态在独立本机连接页签展示开源 SkyBot 双栏获取重绑与同步入口且无 CLI 命令行", async () => {
    const companionEnv: DevelopmentEnvironment = {
      ...environment,
      tier: "companion",
      size: "companion-slim",
      cpuMillis: 250,
      memoryMiB: 768,
      storageGiB: 10,
      status: "stopped",
      ready: false,
      desiredState: "stopped",
    };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([companionEnv]);
    vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
      state: "offline",
      environmentTier: "companion",
      paired: true,
      online: false,
      deviceId: "dev-mac",
      deviceName: "alex-macbook-pro.local",
      revision: 2,
      dispatchedDirectories: [],
    });

    renderPage("/w/workspace-a/development-environments?tab=connector");
    await screen.findByText("alex-macbook-pro.local");
    expect(screen.getByRole("tab", { name: /本机连接.*离线/ })).toBeTruthy();
    expect(screen.getByRole("link", { name: "同步本机配置 →" }).getAttribute("href")).toBe(
      "/w/workspace-a/my-ai?section=skybot&tab=import",
    );
    expect(screen.getByRole("heading", { name: "开源 SkyBot 本机客户端" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "更换电脑或重装系统？" })).toBeTruthy();
    const downloadLink = await screen.findByRole("link", { name: "前往开源 SkyBot 获取客户端" });
    expect(downloadLink.getAttribute("href")).toBe(lcApi.SKYBOT_OPEN_SOURCE_URL);
    expect(screen.queryByRole("link", { name: /CLI/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /CLI/i })).toBeNull();
    expect(screen.queryByText(/connector pair|skymythos connector start/)).toBeNull();
  });

  it("轻量云电脑已配对在线状态在本机连接页签渲染同步本机配置入口与已授权目录", async () => {
    const companionEnv: DevelopmentEnvironment = {
      ...environment,
      tier: "companion",
      size: "companion-slim",
      cpuMillis: 250,
      memoryMiB: 768,
      storageGiB: 10,
      status: "running",
      ready: true,
      desiredState: "running",
    };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([companionEnv]);
    vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
      state: "online",
      environmentTier: "companion",
      paired: true,
      online: true,
      deviceId: "dev-mac",
      deviceName: "Alex MacBook",
      revision: 3,
      dispatchedDirectories: [{ id: "d1", path: "~/Github/app", label: "app" }],
    });

    const { container } = renderPage("/w/workspace-a/development-environments?tab=connector");
    await screen.findByText("Alex MacBook");
    expect(screen.getByRole("tab", { name: /本机连接.*在线/ })).toBeTruthy();
    expect(screen.getByText("~/Github/app")).toBeTruthy();
    expect(screen.getByRole("link", { name: "同步本机配置 →" }).getAttribute("href")).toBe(
      "/w/workspace-a/my-ai?section=skybot&tab=import",
    );
    expect(screen.getByRole("button", { name: "选择本机目录与管理" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "移除目录授权 ~/Github/app" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: /CLI/i })).toBeNull();
    expect(screen.queryByText(/connector pair|skymythos connector start/)).toBeNull();
    expectValidPageComposition(container);
  });

  it("完全体云电脑在独立本机连接页签展示纯云端互斥停用说明", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    const { container } = renderPage("/w/workspace-a/development-environments?tab=connector");
    expect(await screen.findByText("本机 local-connector（已互斥停用）")).toBeTruthy();
    expect(screen.getByRole("tab", { name: /本机连接.*纯云端/ })).toBeTruthy();
    expectValidPageComposition(container);
  });

  it("实例概览展示三列实时资源监控带并支持切换 1 小时窗口与高水位预警", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([environment]);
    vi.mocked(rpc.getDevelopmentEnvironmentMetrics).mockImplementation(async (_id, window) => ({
      environmentId: "env-1",
      state: "running",
      window: window ?? "15m",
      sampledAt: "2026-10-21T00:05:00Z",
      cpuLimitMillis: 2000,
      cpuUsedMillis: window === "1h" ? 960 : 368,
      cpuUtilizationPercent: window === "1h" ? 48 : 18.4,
      memoryLimitBytes: 4096 * 1024 * 1024,
      memoryUsedBytes: 1360 * 1024 * 1024,
      memoryUtilizationPercent: 33.2,
      storageLimitBytes: 50 * 1024 * 1024 * 1024,
      storageUsedBytes: 42 * 1024 * 1024 * 1024,
      storageUtilizationPercent: 84,
      points: [
        { timestamp: "2026-10-21T00:00:00Z", cpuUsedMillis: 280, cpuUtilizationPercent: 14, memoryUsedBytes: 1200 * 1024 * 1024, memoryUtilizationPercent: 29.3 },
        { timestamp: "2026-10-21T00:05:00Z", cpuUsedMillis: window === "1h" ? 960 : 368, cpuUtilizationPercent: window === "1h" ? 48 : 18.4, memoryUsedBytes: 1360 * 1024 * 1024, memoryUtilizationPercent: 33.2 },
      ],
    }));

    const { container } = renderPage();
    const region = await screen.findByRole("region", { name: "实时资源监控" });
    await within(region).findByText("18.4%");
    expect(within(region).getByText("33.2%")).toBeTruthy();
    expect(within(region).getByText("84.0%")).toBeTruthy();
    expect(within(region).getByText("空间紧张，建议清理缓存或临时构建产物")).toBeTruthy();
    const diskBar = within(region).getByRole("progressbar", { name: "持久化云盘使用率" }) as HTMLProgressElement;
    expect(diskBar.value).toBe(84);
    expect(diskBar.getAttribute("data-tone")).toBe("warning");
    expect(within(region).getByRole("img", { name: /CPU 使用率趋势图/ })).toBeTruthy();
    expect(within(region).getByRole("img", { name: /内存用量趋势图/ })).toBeTruthy();

    await user.click(within(region).getByRole("radio", { name: "近 1 小时" }));
    await waitFor(() => expect(rpc.getDevelopmentEnvironmentMetrics).toHaveBeenCalledWith("env-1", "1h", expect.anything()));
    await within(region).findByText("48.0%");
    expect(within(region).getAllByText("60 分钟前").length).toBe(2);
    expectValidPageComposition(container);
  });

  it("已休眠实例保留缓存磁盘进度条且计算指标显示停机无采样", async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([
      { ...environment, status: "stopped", ready: false, desiredState: "stopped" },
    ]);
    vi.mocked(rpc.getDevelopmentEnvironmentMetrics).mockResolvedValue({
      environmentId: "env-1",
      state: "stopped",
      window: "15m",
      sampledAt: "2026-10-21T00:05:00Z",
      cpuLimitMillis: 2000,
      cpuUsedMillis: 0,
      cpuUtilizationPercent: 0,
      memoryLimitBytes: 4096 * 1024 * 1024,
      memoryUsedBytes: 0,
      memoryUtilizationPercent: 0,
      storageLimitBytes: 50 * 1024 * 1024 * 1024,
      storageUsedBytes: 16 * 1024 * 1024 * 1024,
      storageUtilizationPercent: 32,
      points: [],
    });

    renderPage();
    const region = await screen.findByRole("region", { name: "实时资源监控" });
    const headerMeta = document.querySelector('[data-slot="page-header"] [data-slot="page-meta"]');
    expect(headerMeta?.className).toContain("order-4");
    expect(headerMeta?.className).toContain("w-full");
    await within(region).findByText("32.0%");
    expect(within(region).getByText("实例已休眠，不占用计算资源；磁盘快照已保留")).toBeTruthy();
    const diskBar = within(region).getByRole("progressbar", { name: "持久化云盘使用率" }) as HTMLProgressElement;
    expect(diskBar.value).toBe(32);
    expect(within(region).getAllByText("—").length).toBe(2);
  });
});

function renderPage(path = "/w/workspace-a/development-environments") {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  return { client, ...render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><Routes><Route path="/w/:workspaceId/development-environments" element={<DevelopmentEnvironmentsPage />} /></Routes></MemoryRouter></QueryClientProvider>) };
}

async function selectEnvironmentAction(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name: "frontend-lab 更多操作" }));
  await user.click(await screen.findByRole("menuitem", { name }));
}

function LocationProbe() {
  const location = useLocation();
  return <output data-testid="location">{location.pathname}{location.search}</output>;
}
