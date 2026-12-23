// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DevelopmentEnvironmentResourceUpgradeDialog } from "./development-environment-resource-upgrade-dialog";
import * as rpc from "../lib/http-api";
import type { DevelopmentEnvironment, DevelopmentEnvironmentResourceUpgradePlan } from "../lib/types";

vi.mock("../lib/http-api", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  return { ...actual, getDevelopmentEnvironmentResourceUpgradePlan: vi.fn(), upgradeDevelopmentEnvironmentResources: vi.fn() };
});

const environment: DevelopmentEnvironment = {
  id: "env-1", ownerId: "user-1", name: "lab", size: "standard", imageTemplateId: "ubuntu", operatingSystem: "linux", cpuMillis: 2000, memoryMiB: 4096, storageGiB: 50, pvcName: "pvc", storageClassName: "local-path", status: "stopped", desiredState: "stopped", ready: false, managedServices: [], createdAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z", generation: 1, idleTimeoutMinutes: 60, lastActivityAt: "2026-10-01T00:00:00Z", backupStatus: "disabled", legacyMigrationStatus: "not_applicable",
};
const plan: DevelopmentEnvironmentResourceUpgradePlan = {
  environmentId: "env-1", currentSize: "standard", currentCpuMillis: 2000, currentMemoryMiB: 4096, catalogRevision: 7,
  sizes: [{ id: "large", name: "大型", cpuRequestMillis: 4000, memoryRequestMiB: 8192, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }], requiresStop: false, upgradeInProgress: false,
};

function renderDialog() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><DevelopmentEnvironmentResourceUpgradeDialog environment={environment} lifecyclePending={false} onClose={vi.fn()} onStop={vi.fn()} onStart={vi.fn()} onLifecycleRefresh={vi.fn().mockResolvedValue(undefined)} /></QueryClientProvider>);
  return client;
}

beforeEach(() => {
  vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue(plan);
  vi.mocked(rpc.upgradeDevelopmentEnvironmentResources).mockResolvedValue(environment);
});
afterEach(async () => {
  cleanup();
  // Radix 卸载后会排入零延迟焦点恢复，在当前 jsdom 生命周期内等待它完成。
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); });
  vi.clearAllMocks();
});

describe("DevelopmentEnvironmentResourceUpgradeDialog", () => {
  it("相同预留量的升配展示当前与目标的实际上限", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({
      ...plan, currentCpuLimitMillis: 3000, currentMemoryLimitMiB: 6144,
      sizes: [{ id: "large", name: "大型", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 8192 }],
    });
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑规格" });
    const current = await within(dialog).findByText("当前使用上限");
    expect(current.parentElement?.textContent).toContain("3 vCPU / 6 GiB");
    await user.click(await within(dialog).findByRole("combobox", { name: "选择新规格" }));
    await user.click(await screen.findByRole("option", { name: "大型 · 4 vCPU / 8 GiB" }));
    expect(within(dialog).getByText("目标使用上限").parentElement?.textContent).toContain("4 vCPU / 8 GiB");
    await user.click(within(dialog).getByRole("button", { name: "确认升配" }));
    await waitFor(() => expect(rpc.upgradeDevelopmentEnvironmentResources).toHaveBeenCalledWith("env-1", "large", 7));
  });

  it("旧计划未提供上限时沿用原请求量显示", async () => {
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑规格" });
    const current = await within(dialog).findByText("当前使用上限");
    expect(current.parentElement?.textContent).toContain("2 vCPU / 4 GiB");
  });

  it("拒绝另一开发机的计划", async () => {
    vi.mocked(rpc.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({ ...plan, environmentId: "env-2" });
    renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑规格" });
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(within(dialog).queryByRole("button", { name: "确认升配" })).toBeNull();
    expect(rpc.upgradeDevelopmentEnvironmentResources).not.toHaveBeenCalled();
  });

  it("目录 revision 变化会清除旧选择并要求重新确认", async () => {
    const user = userEvent.setup();
    const client = renderDialog();
    const dialog = await screen.findByRole("dialog", { name: "升级云电脑规格" });
    await user.click(await within(dialog).findByRole("combobox", { name: "选择新规格" }));
    await user.click(await screen.findByRole("option", { name: /大型/ }));
    expect(within(dialog).getByRole("button", { name: "确认升配" }).hasAttribute("disabled")).toBe(false);
    await act(async () => client.setQueryData(["development-environment-resource-upgrade-plan", "env-1"], { ...plan, catalogRevision: 8 }));
    await waitFor(() => expect(within(dialog).queryByRole("button", { name: "确认升配" })).toBeNull());
    expect(rpc.upgradeDevelopmentEnvironmentResources).not.toHaveBeenCalled();
  });
});
