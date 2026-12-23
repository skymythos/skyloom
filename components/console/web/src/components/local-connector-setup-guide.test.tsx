// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as lcApi from "../lib/local-connector-api";
import { LocalConnectorSetupGuide } from "./local-connector-setup-guide";

vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof import("../lib/local-connector-api")>()),
  createLocalConnectorPairing: vi.fn(),
}));

beforeEach(() => {
  vi.clearAllMocks();
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function renderGuide(props?: { serverUrl?: string }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return {
    user: userEvent.setup(),
    ...render(
      <QueryClientProvider client={client}>
        <LocalConnectorSetupGuide serverUrl={props?.serverUrl} />
      </QueryClientProvider>,
    ),
  };
}

it("提供开源 SkyBot 客户端获取入口、一键配对与复制字段，不引用内置桌面安装包", async () => {
  vi.mocked(lcApi.createLocalConnectorPairing).mockResolvedValue({
    code: "LC-MAC-9988",
    expiresAt: new Date(Date.now() + 300_000).toISOString(),
  });

  const { user } = renderGuide({ serverUrl: "https://fusion.skymythos.ai" });

  const openSourceLink = screen.getByRole("link", { name: "前往开源 SkyBot 获取客户端" });
  expect(openSourceLink.getAttribute("href")).toBe(lcApi.SKYBOT_OPEN_SOURCE_URL);
  expect(openSourceLink.getAttribute("target")).toBe("_blank");
  expect(openSourceLink.getAttribute("rel")).toBe("noopener noreferrer");
  expect(screen.queryByRole("link", { name: /SHA256SUMS/ })).toBeNull();
  expect(screen.queryByRole("combobox")).toBeNull();

  await user.click(screen.getByRole("button", { name: "生成一次性配对码" }));
  await waitFor(() => expect(lcApi.createLocalConnectorPairing).toHaveBeenCalledTimes(1));

  const pairLink = await screen.findByRole("link", { name: "打开本机客户端一键配对" });
  expect(pairLink.getAttribute("href")).toBe(
    "skymythos-connector://pair?server=https%3A%2F%2Ffusion.skymythos.ai&code=LC-MAC-9988",
  );
  expect(screen.getByText("https://fusion.skymythos.ai")).toBeTruthy();
  expect(screen.getByText("LC-MAC-9988")).toBeTruthy();
  expect(screen.getByRole("button", { name: "复制控制面地址" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "复制一次性配对码" })).toBeTruthy();
  expect(
    screen.getByText("也可直接在 SkyBot 本机客户端内填写上述地址和配对码完成绑定。"),
  ).toBeTruthy();
});

it("生成配对码失败时展示错误提示", async () => {
  vi.mocked(lcApi.createLocalConnectorPairing).mockRejectedValue(new Error("forbidden"));

  renderGuide();
  fireEvent.click(screen.getByRole("button", { name: "生成一次性配对码" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
});
