// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as lcApi from "../lib/local-connector-api";
import * as httpApi from "../lib/http-api";
import type { DevelopmentEnvironment } from "../lib/types";
import { LocalConnectorTargetBar } from "./local-connector-target-bar";

vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof import("../lib/local-connector-api")>()),
  getLocalConnectorStatus: vi.fn(),
  saveLocalConnectorWorkspaces: vi.fn(),
}));

vi.mock("../lib/http-api", async (original) => ({
  ...(await original<typeof import("../lib/http-api")>()),
  getDevelopmentEnvironmentResourceUpgradePlan: vi.fn(),
}));

beforeEach(() => {
  vi.clearAllMocks();
});
afterEach(cleanup);

function makeEnv(tier: "companion" | "workstation"): DevelopmentEnvironment {
  return {
    id: "env-1",
    ownerId: "user-1",
    name: "my-cloud",
    size: tier === "companion" ? "companion-slim" : "standard",
    tier,
    imageTemplateId: "ubuntu",
    operatingSystem: "ubuntu",
    cpuMillis: tier === "companion" ? 1000 : 2000,
    memoryMiB: tier === "companion" ? 2048 : 4096,
    storageGiB: tier === "companion" ? 10 : 50,
    pvcName: "pvc-1",
    storageClassName: "standard",
    status: "running",
    ready: true,
    managedServices: [],
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
    generation: 1,
    desiredState: "running",
    idleTimeoutMinutes: tier === "companion" ? 30 : 60,
    lastActivityAt: new Date().toISOString(),
    backupStatus: "disabled",
    legacyMigrationStatus: "not_applicable",
  };
}

it("本机离线时支持一键切换仅云端轻量大脑讨论且不再重复提示授权模式", async () => {
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "offline",
    environmentTier: "companion",
    paired: true,
    online: false,
    deviceId: "dev-1",
    deviceName: "WorkMac",
    revision: 1,
    dispatchedDirectories: [{ id: "d1", path: "~/Github/app", label: "app" }],
  });

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <LocalConnectorTargetBar enabled environment={makeEnv("companion")} environmentState="ready" />
    </QueryClientProvider>,
  );

  await screen.findByRole("button", { name: "WorkMac 离线 · 恢复连接" });
  expect(screen.getByRole("button", { name: "轻量云电脑 · 1C2G" })).toBeTruthy();
  expect(screen.queryByText(/全自动（工程内变更直写直跑/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "仅用云端大脑讨论方案" }));
  await screen.findByText("已切为仅云端轻量大脑讨论（后续追问不重复触发离线提示）");
  fireEvent.click(screen.getByRole("button", { name: "恢复本机目录目标" }));
  await screen.findByRole("button", { name: "WorkMac 离线 · 恢复连接" });
});

it("轻量云电脑在线多目录时支持通过向上弹层切换主目录并可打开升配弹窗", async () => {
  const user = userEvent.setup();
  const dirs = [
    { id: "d1", path: "~/Github/fusion-harness", label: "fusion-harness", branch: "main" },
    { id: "d2", path: "~/Github/skymythos-cli", label: "skymythos-cli", branch: "feat/ws" },
  ];
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "online",
    environmentTier: "companion",
    paired: true,
    online: true,
    deviceId: "dev-1",
    deviceName: "WorkMac",
    revision: 3,
    dispatchedDirectories: dirs,
  });
  vi.mocked(lcApi.saveLocalConnectorWorkspaces).mockResolvedValue({
    state: "online",
    environmentTier: "companion",
    paired: true,
    online: true,
    deviceId: "dev-1",
    deviceName: "WorkMac",
    revision: 4,
    dispatchedDirectories: [dirs[1], dirs[0]],
  });
  vi.mocked(httpApi.getDevelopmentEnvironmentResourceUpgradePlan).mockResolvedValue({
    environmentId: "env-1",
    currentSize: "companion-slim",
    currentCpuMillis: 1000,
    currentMemoryMiB: 2048,
    catalogRevision: 1,
    requiresStop: true,
    upgradeInProgress: false,
    sizes: [{ id: "standard", name: "标准型", tier: "workstation", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }],
  });

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <LocalConnectorTargetBar enabled environment={makeEnv("companion")} environmentState="ready" />
    </QueryClientProvider>,
  );

  const dirTrigger = await screen.findByRole("button", { name: /fusion-harness\s*·\s*main/ });
  expect(dirTrigger.textContent).toContain("+1");
  expect(dirTrigger.getAttribute("title")).toContain("WorkMac");
  expect(dirTrigger.getAttribute("title")).toContain("~/Github/fusion-harness");
  await user.click(dirTrigger);
  await user.click(await screen.findByRole("button", { name: /skymythos-cli/ }));
  await waitFor(() => expect(lcApi.saveLocalConnectorWorkspaces).toHaveBeenCalledWith(3, [dirs[1], dirs[0]]));

  await user.click(screen.getByRole("button", { name: "轻量云电脑 · 1C2G" }));
  await user.click(await screen.findByRole("button", { name: "升配至完全体云电脑" }));
  await screen.findByRole("dialog", { name: "升级云电脑规格" });
});

it("完全体云电脑互斥停用本机连接器且不发起状态请求", () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <LocalConnectorTargetBar enabled environment={makeEnv("workstation")} environmentState="ready" />
    </QueryClientProvider>,
  );
  expect(screen.getByRole("button", { name: "云端工作站 · 2C4G" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: /选择本机目录|配对本机目录|恢复连接/ })).toBeNull();
  expect(lcApi.getLocalConnectorStatus).not.toHaveBeenCalled();
});

it("未配对状态打开配对弹窗展示开源 SkyBot 获取入口且无 CLI 下载或命令行", async () => {
  const user = userEvent.setup();
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "unpaired",
    environmentTier: "companion",
    paired: false,
    online: false,
    revision: 0,
    dispatchedDirectories: [],
  });

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <LocalConnectorTargetBar enabled environment={makeEnv("companion")} environmentState="ready" />
    </QueryClientProvider>,
  );

  await user.click(await screen.findByRole("button", { name: "配对本机目录" }));
  const dialog = await screen.findByRole("dialog", { name: "配对本机 local-connector" });
  expect(within(dialog).getByRole("link", { name: "前往开源 SkyBot 获取客户端" }).getAttribute("href")).toBe(
    lcApi.SKYBOT_OPEN_SOURCE_URL,
  );
  expect(within(dialog).queryByRole("button", { name: /CLI/i })).toBeNull();
  expect(within(dialog).queryByText(/connector pair/)).toBeNull();
});

it("休眠态胶囊显示已休眠并在弹层内提供说明与立即唤醒操作", async () => {
  const user = userEvent.setup();
  const onWake = vi.fn();
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "unpaired",
    environmentTier: "companion",
    paired: false,
    online: false,
    revision: 0,
    dispatchedDirectories: [],
  });

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <LocalConnectorTargetBar
        enabled
        environment={makeEnv("companion")}
        environmentState="stopped"
        onWakeEnvironment={onWake}
      />
    </QueryClientProvider>,
  );

  const pill = await screen.findByRole("button", { name: "轻量云电脑 · 已休眠" });
  expect(pill.className).toContain("bg-warning-soft");
  await user.click(pill);
  expect(await screen.findByText("当前处于休眠状态；发送新消息将自动唤醒，也可立即手动唤醒。")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "立即唤醒" }));
  expect(onWake).toHaveBeenCalledTimes(1);
});

it("唤醒中胶囊保留琥珀色提示并在弹层内展示后台唤醒说明与禁用状态按钮", async () => {
  const user = userEvent.setup();
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "unpaired",
    environmentTier: "companion",
    paired: false,
    online: false,
    revision: 0,
    dispatchedDirectories: [],
  });

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <LocalConnectorTargetBar
        enabled
        environment={makeEnv("companion")}
        environmentState="starting"
        wakingEnvironment
      />
    </QueryClientProvider>,
  );

  const pill = await screen.findByRole("button", { name: "轻量云电脑 · 唤醒中" });
  expect(pill.className).toContain("bg-warning-soft");
  await user.click(pill);
  expect(await screen.findByText("正在后台无感唤醒个人云电脑，就绪后将自动开始执行。")).toBeTruthy();
  const wakingBtn = screen.getByRole("button", { name: "正在唤醒…" }) as HTMLButtonElement;
  expect(wakingBtn.disabled).toBe(true);
});

it("首次无感创建唤醒尚无环境实体时左下角显示个人云电脑唤醒中且不轮询本机连接器", () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <LocalConnectorTargetBar enabled wakingEnvironment />
    </QueryClientProvider>,
  );

  expect(screen.getByText("个人云电脑 · 唤醒中")).toBeTruthy();
  expect(lcApi.getLocalConnectorStatus).not.toHaveBeenCalled();
});
