// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DevelopmentEnvironmentUpgradeDialog } from "./development-environment-upgrade-dialog";
import * as rpc from "../lib/http-api";
import type { DevelopmentEnvironment, DevelopmentEnvironmentUpgradePlan } from "../lib/types";

vi.mock("../lib/http-api", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  return { ...actual, getDevelopmentEnvironmentUpgradePlan: vi.fn(), upgradeDevelopmentEnvironment: vi.fn() };
});

const running: DevelopmentEnvironment = {
  id: "env-1", ownerId: "user-1", name: "frontend", size: "standard", imageTemplateId: "ubuntu", operatingSystem: "linux", cpuMillis: 1000, memoryMiB: 2048, storageGiB: 50, pvcName: "hidden-pvc", storageClassName: "local-path", status: "running", desiredState: "running", ready: true, managedServices: [], createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z", generation: 1, idleTimeoutMinutes: 60, lastActivityAt: "2026-09-12T00:00:00Z", backupStatus: "disabled", legacyMigrationStatus: "not_applicable",
};
const stopped: DevelopmentEnvironment = { ...running, status: "stopped", desiredState: "stopped", ready: false };
const starting: DevelopmentEnvironment = { ...running, status: "starting", desiredState: "running", ready: false };
const plan = (overrides: Partial<DevelopmentEnvironmentUpgradePlan> = {}): DevelopmentEnvironmentUpgradePlan => ({
  environmentId: "env-1", pvcName: "hidden-pvc", pvcUid: "never-rendered", currentImage: "registry.example/dev@sha256:old", targetImage: "registry.example/dev@sha256:new", currentRevision: "1", targetRevision: "2", requiresStop: false, upgradeAvailable: true, upgradeInProgress: false, ...overrides,
});

function renderDialog(props: Partial<Parameters<typeof DevelopmentEnvironmentUpgradeDialog>[0]> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const onLifecycleRefresh = vi.fn(() => Promise.resolve());
  const onClose = vi.fn();
  render(<QueryClientProvider client={client}><DevelopmentEnvironmentUpgradeDialog environment={stopped} open lifecyclePending={false} onClose={onClose} onLifecycleRefresh={onLifecycleRefresh} {...props} /></QueryClientProvider>);
  return { client, onClose, onLifecycleRefresh };
}

beforeEach(() => {
  vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValue(plan());
  vi.mocked(rpc.upgradeDevelopmentEnvironment).mockResolvedValue(starting);
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("DevelopmentEnvironmentUpgradeDialog", () => {
  it("运行中的环境提示自动重启，并可直接一次点击确认升级", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValue(plan({ requiresStop: true }));
    renderDialog({ environment: running });
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    expect(await within(dialog).findByText("升级将自动重启云电脑")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "确认升级" }));
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironment).toHaveBeenCalledWith("env-1", "registry.example/dev@sha256:new", "2"));
    expect(await within(dialog).findByText("镜像升级完成")).toBeTruthy();
  });

  it("已停止环境点击确认升级后完成镜像替换并展示重启中状态", async () => {
    const user = userEvent.setup();
    renderDialog({ environment: stopped });
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    expect(await within(dialog).findByText("已停止，确认后升级并启动")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "确认升级" }));
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironment).toHaveBeenCalledWith("env-1", "registry.example/dev@sha256:new", "2"));
    expect(await within(dialog).findByText(/正在重新启动/)).toBeTruthy();
    expect(within(dialog).queryByRole("button", { name: "确认升级" })).toBeNull();
  });

  it("计划读取失败时没有升级或继续动作，只能重试读取", async () => {
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockRejectedValue(new Error("offline"));
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "重试检查" })).toBeTruthy();
    expect(within(dialog).queryByRole("button", { name: /确认升级|继续升级/ })).toBeNull();
  });

  it("目标漂移后自动读取新计划，展示新目标并要求用户再次确认", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValueOnce(plan()).mockResolvedValue(plan({ targetImage: "registry.example/dev@sha256:replacement", targetRevision: "3" }));
    vi.mocked(rpc.upgradeDevelopmentEnvironment).mockRejectedValueOnce(new rpc.HTTPClientError(409, "development_environment.upgrade_plan_changed", "changed"));
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    await user.click(await within(dialog).findByRole("button", { name: "确认升级" }));
    expect(await within(dialog).findByText(/目标镜像已变化/)).toBeTruthy();
    await waitFor(() => expect(rpc.getDevelopmentEnvironmentUpgradePlan).toHaveBeenCalledTimes(2));
    expect(within(dialog).getByText("sha256:replacement")).toBeTruthy();
    expect(rpc.upgradeDevelopmentEnvironment).toHaveBeenCalledTimes(1);
  });

  it("升级提交 pending 时阻止关闭和重复操作并显示进行中状态", async () => {
    const user = userEvent.setup();
    let resolve!: (value: DevelopmentEnvironment) => void;
    vi.mocked(rpc.upgradeDevelopmentEnvironment).mockImplementation(() => new Promise((done) => { resolve = done; }));
    renderDialog({ environment: running });
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    await user.click(await within(dialog).findByRole("button", { name: "确认升级" }));
    expect(within(dialog).getByText("正在自动升级云电脑")).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "关闭" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "升级云电脑镜像" })).toBeTruthy();
    resolve(running);
  });

  it("journal 失败时即使非停止状态也提供继续升级和错误恢复提示", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getDevelopmentEnvironmentUpgradePlan).mockResolvedValue(plan({ upgradeInProgress: true }));
    vi.mocked(rpc.upgradeDevelopmentEnvironment).mockRejectedValueOnce(new Error("network"));
    renderDialog({ environment: { ...running, status: "upgrading", desiredState: "stopped", ready: false } });
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑镜像" });
    await user.click(await within(dialog).findByRole("button", { name: "继续升级" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
  });
});
