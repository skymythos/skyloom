// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as lcApi from "../lib/local-connector-api";
import { LocalConnectorPairDialog } from "./local-connector-pair-dialog";

vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof import("../lib/local-connector-api")>()),
  getLocalConnectorStatus: vi.fn(),
  createLocalConnectorPairing: vi.fn(),
  unpairLocalConnector: vi.fn(),
  pickLocalConnectorDirectory: vi.fn(),
  browseLocalConnectorDirectories: vi.fn(),
  saveLocalConnectorWorkspaces: vi.fn(),
}));

beforeEach(() => {
  vi.clearAllMocks();
});
afterEach(cleanup);

function renderDialog() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <LocalConnectorPairDialog open onClose={() => {}} />
    </QueryClientProvider>,
  );
}

it("未配对状态显示开源 SkyBot 获取入口与一次性配对指引", async () => {
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "unpaired",
    environmentTier: "companion",
    paired: false,
    online: false,
    revision: 0,
    dispatchedDirectories: [],
  });
  vi.mocked(lcApi.createLocalConnectorPairing).mockResolvedValue({
    code: "LC-ABCD1234",
    expiresAt: new Date(Date.now() + 300_000).toISOString(),
  });

  renderDialog();
  const pairButton = await screen.findByRole("button", { name: "生成一次性配对码" });
  const downloadLink = screen.getByRole("link", { name: "前往开源 SkyBot 获取客户端" });
  expect(downloadLink.getAttribute("href")).toBe(lcApi.SKYBOT_OPEN_SOURCE_URL);
  fireEvent.click(pairButton);
  await waitFor(() => expect(lcApi.createLocalConnectorPairing).toHaveBeenCalledTimes(1));
  const deepLink = await screen.findByRole("link", { name: "打开本机客户端一键配对" });
  expect(deepLink.getAttribute("href")).toContain("skymythos-connector://pair?");
  expect(deepLink.getAttribute("href")).toContain("code=LC-ABCD1234");
  expect(screen.getByText("LC-ABCD1234")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /CLI/i })).toBeNull();
  expect(screen.queryByText(/connector pair/)).toBeNull();
});

it("离线状态提示恢复连接并提供获取开源 SkyBot 本机客户端入口", async () => {
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "offline",
    environmentTier: "companion",
    paired: true,
    online: false,
    deviceId: "dev-1",
    deviceName: "Alex MacBook",
    revision: 2,
    dispatchedDirectories: [{ id: "d1", path: "~/Github/fusion-harness", label: "fusion-harness", branch: "main" }],
  });

  renderDialog();
  await screen.findByText("本机 local-connector 当前离线");
  expect(screen.queryByRole("button", { name: "生成一次性配对码" })).toBeNull();
  expect(screen.getByText("~/Github/fusion-harness")).toBeTruthy();
  expect(screen.getByText("获取开源 SkyBot 本机客户端")).toBeTruthy();
  const desktopLink = await screen.findByRole("link", { name: "前往开源 SkyBot 获取客户端" });
  expect(desktopLink.getAttribute("href")).toBe(lcApi.SKYBOT_OPEN_SOURCE_URL);
  expect(screen.queryByText(/skymythos connector start/)).toBeNull();
});

it("在线状态支持原生目录选择及无头 Linux 目录树兜底", async () => {
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "online",
    environmentTier: "companion",
    paired: true,
    online: true,
    deviceId: "dev-1",
    deviceName: "Alex MacBook",
    revision: 3,
    dispatchedDirectories: [],
  });
  vi.mocked(lcApi.pickLocalConnectorDirectory)
    .mockResolvedValueOnce({ cancelled: false, headlessFallbackRequired: false, path: "/Users/alice/Github/app", label: "app", branch: "main" })
    .mockResolvedValueOnce({ cancelled: false, headlessFallbackRequired: true });
  vi.mocked(lcApi.saveLocalConnectorWorkspaces).mockResolvedValue({
    state: "online",
    environmentTier: "companion",
    paired: true,
    online: true,
    deviceId: "dev-1",
    deviceName: "Alex MacBook",
    revision: 4,
    dispatchedDirectories: [{ id: "d2", path: "/Users/alice/Github/app", label: "app", branch: "main" }],
  });
  vi.mocked(lcApi.browseLocalConnectorDirectories).mockResolvedValue({
    parentPath: "/home/alice",
    currentPath: "/home/alice/projects",
    entries: [{ name: "worker", path: "/home/alice/projects/worker", branch: "feat/x" }],
  });

  renderDialog();
  const pickBtn = await screen.findByRole("button", { name: "在电脑上选择文件夹…" });
  fireEvent.click(pickBtn);
  await waitFor(() =>
    expect(lcApi.saveLocalConnectorWorkspaces).toHaveBeenCalledWith(3, [
      { id: "", path: "/Users/alice/Github/app", label: "app", branch: "main" },
    ]),
  );

  fireEvent.click(pickBtn);
  await screen.findByText(/worker/);
  fireEvent.click(screen.getByRole("button", { name: "授权并下发" }));
  await waitFor(() => expect(lcApi.saveLocalConnectorWorkspaces).toHaveBeenCalledTimes(2));
});

it("完全体工作站状态显示互斥停用说明", async () => {
  vi.mocked(lcApi.getLocalConnectorStatus).mockResolvedValue({
    state: "disabled_workstation",
    environmentTier: "workstation",
    paired: false,
    online: false,
    revision: 1,
    dispatchedDirectories: [],
  });

  renderDialog();
  await screen.findByText("local-connector 已互斥停用");
});
