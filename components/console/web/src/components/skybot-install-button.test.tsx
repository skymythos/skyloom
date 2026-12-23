// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import * as skybotCapsApi from "../api/generated/skybot-capabilities/skybot-capabilities";
import { HTTPClientError } from "../lib/http-error";
import { SkybotInstallButton } from "./skybot-install-button";

vi.mock("../api/generated/skybot-capabilities/skybot-capabilities", () => ({
  skybotCapabilitiesList: vi.fn(),
  skybotCapabilityInstall: vi.fn(),
  skybotCapabilityToggle: vi.fn(),
  skybotCapabilityUninstall: vi.fn(),
  skybotCapabilitiesSync: vi.fn(),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

function mount(props: { kind: "skill" | "mcp"; id: string; name: string }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <SkybotInstallButton workspaceId="ws-1" {...props} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("SkybotInstallButton", () => {
  it("支持一键安装并在 auth_required MCP 时直接提供前往授权入口与卸载操作", async () => {
    const user = userEvent.setup();
    const installedItem = {
      kind: "mcp" as const, id: "mcp-linear", sourceType: "asset" as const,
      name: "linear", displayName: "Linear MCP", description: "", scope: "public" as const,
      enabled: true, status: "auth_required" as const,
      installedAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z",
    };
    vi.mocked(skybotCapsApi.skybotCapabilitiesList)
      .mockResolvedValueOnce({ code: "ok", info: "", data: { revision: 1, syncStatus: "synced", items: [] } })
      .mockResolvedValue({ code: "ok", info: "", data: { revision: 2, syncStatus: "synced", items: [installedItem] } });
    vi.mocked(skybotCapsApi.skybotCapabilityInstall).mockResolvedValue({
      code: "ok", info: "", data: { revision: 2, syncStatus: "synced", items: [installedItem] },
    });
    vi.mocked(skybotCapsApi.skybotCapabilityUninstall).mockResolvedValue({
      code: "ok", info: "", data: { revision: 3, syncStatus: "synced", items: [] },
    });

    mount({ kind: "mcp", id: "mcp-linear", name: "Linear MCP" });
    await user.click(await screen.findByRole("button", { name: "将 Linear MCP 安装到 SkyBot" }));
    await waitFor(() => expect(skybotCapsApi.skybotCapabilityInstall).toHaveBeenCalledWith(
      { kind: "mcp", id: "mcp-linear", workspaceId: "ws-1" },
      expect.objectContaining({ headers: expect.objectContaining({ "Idempotency-Key": expect.any(String) }) }),
    ));

    const authLink = await screen.findByRole("link", { name: "前往配置 Linear MCP 授权" });
    expect(authLink.getAttribute("href")).toBe("/w/ws-1/connectors?connector=mcp%3Amcp-linear");

    await user.click(screen.getByRole("button", { name: "管理已安装的 Linear MCP" }));
    await user.click(await screen.findByRole("menuitem", { name: "从 SkyBot 卸载" }));
    await waitFor(() => expect(skybotCapsApi.skybotCapabilityUninstall).toHaveBeenCalledWith(
      { kind: "mcp", id: "mcp-linear" },
      expect.objectContaining({ headers: expect.objectContaining({ "Idempotency-Key": expect.any(String) }) }),
    ));
  });

  it("系统内置保留 Skill 安装返回 409 时提示无需重复安装", async () => {
    const user = userEvent.setup();
    vi.mocked(skybotCapsApi.skybotCapabilitiesList).mockResolvedValue({
      code: "ok", info: "", data: { revision: 1, syncStatus: "synced", items: [] },
    });
    vi.mocked(skybotCapsApi.skybotCapabilityInstall).mockRejectedValue(
      new HTTPClientError(409, "skybot_capabilities.reserved_skill", "reserved"),
    );

    mount({ kind: "skill", id: "skymythos-core", name: "SkyMythos Core" });
    await user.click(await screen.findByRole("button", { name: "将 SkyMythos Core 安装到 SkyBot" }));
    expect((await screen.findByRole("alert")).textContent).toContain("系统内置 Skill 已默认提供，无需重复安装。");
  });
});
