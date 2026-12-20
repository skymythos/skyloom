// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as lcApi from "../lib/local-connector-api";
import type { DevelopmentEnvironment } from "../lib/types";
import { PersonalEnvironmentConnectorPanel } from "./personal-environment-connector-panel";

vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof import("../lib/local-connector-api")>()),
  getLocalConnectorStatus: vi.fn(),
  createLocalConnectorPairing: vi.fn(),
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
    cpuMillis: tier === "companion" ? 250 : 2000,
    memoryMiB: tier === "companion" ? 768 : 4096,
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
    idleTimeoutMinutes: 30,
    lastActivityAt: new Date().toISOString(),
    backupStatus: "disabled",
    legacyMigrationStatus: "not_applicable",
  };
}

it("完全体工作站显示互斥停用说明", () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <PersonalEnvironmentConnectorPanel environment={makeEnv("workstation")} />
    </QueryClientProvider>,
  );
  expect(screen.getByText("本机 local-connector（已互斥停用）")).toBeTruthy();
  expect(lcApi.getLocalConnectorStatus).not.toHaveBeenCalled();
});

it("轻量云电脑在线状态展示目录管理、同步本机配置入口并折叠客户端更新下载", async () => {
  const user = userEvent.setup();
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "online",
    environmentTier: "companion",
    paired: true,
    online: true,
    deviceId: "dev-mac",
    deviceName: "Alex MacBook",
    revision: 2,
    dispatchedDirectories: [{ id: "d1", path: "~/Github/app", label: "app" }],
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <PersonalEnvironmentConnectorPanel environment={makeEnv("companion")} workspaceId="ws-1" />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByText("Alex MacBook");
  expect(screen.getByRole("button", { name: "选择本机目录与管理" })).toBeTruthy();
  const syncLink = screen.getByRole("link", { name: "同步本机配置 →" });
  expect(syncLink.getAttribute("href")).toBe("/w/ws-1/my-ai?section=skybot&tab=import");
  expect(screen.queryByRole("link", { name: "前往开源 SkyBot 获取客户端" })).toBeNull();

  const toggle = await screen.findByRole("button", { name: /开源客户端获取与换机重绑/ });
  await user.click(toggle);
  const desktopLink = await screen.findByRole("link", { name: "前往开源 SkyBot 获取客户端" });
  expect(desktopLink.getAttribute("href")).toBe(lcApi.SKYBOT_OPEN_SOURCE_URL);
  expect(screen.queryByRole("link", { name: /CLI/i })).toBeNull();
});

it("已配对离线状态并排常驻展示客户端获取与换机重绑操作（传入 workspaceId）", async () => {
  const user = userEvent.setup();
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
  vi.mocked(lcApi.createLocalConnectorPairing).mockResolvedValue({
    code: "SM-REBIND1",
    expiresAt: new Date(Date.now() + 300_000).toISOString(),
  });

  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <PersonalEnvironmentConnectorPanel environment={makeEnv("companion")} workspaceId="ws-offline" />
      </MemoryRouter>
    </QueryClientProvider>,
  );

  await screen.findByText("alex-macbook-pro.local");
  expect(screen.getByText(/启动 SkyBot 本机客户端即可自动恢复连接/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "同步本机配置 →" }).getAttribute("href")).toBe(
    "/w/ws-offline/my-ai?section=skybot&tab=import",
  );
  expect(screen.getByRole("heading", { name: "开源 SkyBot 本机客户端" })).toBeTruthy();
  const repoLink = await screen.findByRole("link", { name: "前往开源 SkyBot 获取客户端" });
  expect(repoLink.getAttribute("href")).toBe(lcApi.SKYBOT_OPEN_SOURCE_URL);

  expect(screen.getByRole("heading", { name: "更换电脑或重装系统？" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "生成一次性配对码" }));
  await waitFor(() => expect(lcApi.createLocalConnectorPairing).toHaveBeenCalledTimes(1));
  const deepLink = await screen.findByRole("link", { name: "打开本机客户端一键配对" });
  expect(deepLink.getAttribute("href")).toContain("skymythos-connector://pair?");
  expect(deepLink.getAttribute("href")).toContain("code=SM-REBIND1");
  expect(screen.queryByText(/connector pair|skymythos connector start/)).toBeNull();
});

it("未配对状态展示完整开源客户端获取与配对引导，且兼容不传 workspaceId", async () => {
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
      <PersonalEnvironmentConnectorPanel environment={makeEnv("companion")} />
    </QueryClientProvider>,
  );

  expect(await screen.findByRole("heading", { name: "安装并配对开源 SkyBot 本机客户端" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "生成一次性配对码" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: /同步本机配置/ })).toBeNull();
});
