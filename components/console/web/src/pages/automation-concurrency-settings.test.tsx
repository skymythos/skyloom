// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, MemoryRouter, RouterProvider } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { getCurrentIdentity, listManagedWorkspaces, requestHTTP } from "../lib/http-api";
import type { AuthIdentity, ManagedWorkspace } from "../lib/types";
import { PlatformSettingsSectionPage, type PlatformSettingsSection } from "./platform-settings-pages";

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
vi.mock("../lib/http-api", async original => ({ ...await original<typeof import("../lib/http-api")>(), getCurrentIdentity: mockGetCurrentIdentity, listManagedWorkspaces: vi.fn(), requestHTTP: vi.fn() }));
afterEach(() => { cleanup(); vi.clearAllMocks(); });
const identity = { userId: "ops", displayName: "Operations", platformRole: "operations", isAdmin: false, workspaceMemberships: [] } as unknown as AuthIdentity;
const platform = { workspaceId: "", workspaceLimit: 4, automationLimit: 8, revision: 1, defaultLimit: 4 };
const workspace = { workspaceId: "w", workspaceLimit: 4, automationLimit: 8, revision: 0, defaultLimit: 4, inherited: true };
beforeEach(() => {
  vi.mocked(getCurrentIdentity).mockResolvedValue(identity);
  vi.mocked(listManagedWorkspaces).mockResolvedValue([{ id: "w", name: "Workspace", status: "active", region: "local" } as ManagedWorkspace]);
  const values = new Map<string, Record<string, unknown>>([["", { ...platform }], ["w", { ...workspace }]]);
  vi.mocked(requestHTTP).mockImplementation(async (operation, input) => {
    const scope = String(input?.workspaceId ?? "");
    if (operation === "cowork.concurrency.save") {
      const value = { ...input, workspaceLimit: input?.workspaceLimit || platform.workspaceLimit, defaultLimit: scope ? platform.workspaceLimit : input?.workspaceLimit, inherited: scope !== "" && input?.workspaceLimit === 0, revision: Number(input?.revision) + 1 };
      values.set(scope, value);
    }
    return values.get(scope);
  });
});
function mount(section: PlatformSettingsSection, search: string) {
  const client = createQueryClient({ notify });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[`/?${search}`]}>
    <PlatformSettingsSectionPage section={section} workspaceId="w" identity={identity} organizations={[]} />
  </MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return userEvent.setup();
}

it("keeps workspace overview free of concurrency configuration and exposes run policy", async () => {
  mount("workspaces", "section=platform-workspaces&targetWorkspace=w");
  await screen.findByRole("heading", { name: "Workspace" });
  expect(screen.getByRole("tab", { name: "运行策略" })).toBeTruthy();
  expect(screen.queryByRole("spinbutton")).toBeNull();
  expect(requestHTTP).not.toHaveBeenCalled();
});

it("lets operations configure platform defaults from Automations concurrency policy", async () => {
  const user = mount("sandbox", "section=platform-sandbox&runtimeTab=agents&automationTab=concurrency");
  const ceiling = await screen.findByRole("spinbutton", { name: "单个 Automation 最高并发" });
  const defaults = screen.getByRole("spinbutton", { name: "Workspace 默认并发（每个 Automation）" });
  expect(screen.getByRole("tab", { name: "并发策略" }).getAttribute("aria-selected")).toBe("true");
  await user.clear(ceiling); await user.type(ceiling, "10");
  await user.clear(defaults); await user.type(defaults, "6");
  expect(screen.getAllByRole("button", { name: "保存设置" })).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "编辑配置" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(requestHTTP).toHaveBeenCalledWith("cowork.concurrency.save", { workspaceId: "", workspaceLimit: 6, automationLimit: 10, revision: 1 }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(screen.queryByText("设置已保存")).toBeNull();
});

it("stores a Workspace per-Automation override and can restore platform inheritance", async () => {
  const user = mount("workspace-policy", "section=platform-workspace-policy&targetWorkspace=w");
  const input = await screen.findByRole("spinbutton", { name: "单个 Automation 最高并发" });
  expect((input as HTMLInputElement).placeholder).toBe("继承平台：4");
  expect(screen.getAllByRole("spinbutton")).toHaveLength(1);
  await user.type(input, "3");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(requestHTTP).toHaveBeenCalledWith("cowork.concurrency.save", { workspaceId: "w", workspaceLimit: 3, automationLimit: 8, revision: 0 }));
  await waitFor(() => expect(screen.getByRole("button", { name: "保存设置" }).hasAttribute("disabled")).toBe(true));
  expect(screen.queryByRole("button", { name: "使用平台默认" })).toBeNull();
  await user.clear(input);
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(requestHTTP).toHaveBeenCalledWith("cowork.concurrency.save", { workspaceId: "w", workspaceLimit: 0, automationLimit: 8, revision: 1 }));
});

it("keeps the concurrency draft after cancelling a tab switch without reopening the dialog on focus return", async () => {
  const client = createQueryClient({ notify });
  const router = createMemoryRouter([{ path: "/", element: <SettingsDraftNavigationProvider><PlatformSettingsSectionPage section="sandbox" workspaceId="w" identity={identity} organizations={[]} /></SettingsDraftNavigationProvider> }], { initialEntries: ["/?section=platform-sandbox&runtimeTab=agents&automationTab=concurrency"] });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider></ConsolePreferencesProvider>);
  const user = userEvent.setup();
  const input = await screen.findByRole("spinbutton", { name: "Workspace 默认并发（每个 Automation）" });
  await user.clear(input); await user.type(input, "5");
  await user.click(screen.getByRole("tab", { name: "环境" }));
  await screen.findByRole("dialog", { name: "放弃未保存的设置？" });
  await user.click(screen.getByRole("button", { name: "继续编辑" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect((screen.getByRole("spinbutton", { name: "Workspace 默认并发（每个 Automation）" }) as HTMLInputElement).value).toBe("5");
  expect(router.state.location.search).toContain("automationTab=concurrency");
});

it("shows the actual platform ceiling in Workspace settings and explains invalid values", async () => {
  vi.mocked(requestHTTP).mockResolvedValue({ ...workspace, automationLimit: 12 });
  const user = mount("workspace-policy", "section=platform-workspace-policy&targetWorkspace=w");
  const input = await screen.findByRole("spinbutton", { name: "单个 Automation 最高并发" });
  expect(screen.getByText("平台最高允许 12 个并发运行")).toBeTruthy();
  expect(input.getAttribute("max")).toBe("12");
  expect(input.getAttribute("aria-describedby")).toBe("automation-concurrency-limit");
  await user.type(input, "13");
  expect(screen.getByRole("alert").textContent).toBe("不能超过平台上限 12");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(screen.getByRole("button", { name: "保存设置" }).hasAttribute("disabled")).toBe(true);
  expect(requestHTTP).not.toHaveBeenCalledWith("cowork.concurrency.save", expect.anything());
  await user.clear(input); await user.type(input, "6");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByText("平台最高允许 12 个并发运行")).toBeTruthy();
  expect(screen.getByRole("button", { name: "保存设置" }).hasAttribute("disabled")).toBe(false);
});


it("并发设置保存失败保留草稿，重试成功后统一通知", async () => {
  const user = mount("workspace-policy", "section=platform-workspace-policy&targetWorkspace=w");
  const input = await screen.findByRole("spinbutton", { name: "单个 Automation 最高并发" });
  await user.type(input, "3");
  vi.mocked(requestHTTP).mockRejectedValueOnce(new Error("offline"));
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect((input as HTMLInputElement).value).toBe("3");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(requestHTTP).toHaveBeenLastCalledWith("cowork.concurrency.get", { workspaceId: "w" });
});
