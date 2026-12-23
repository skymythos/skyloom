// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { LoginPage } from "./login-page";
import { navigateLoginDestination } from "../lib/oidc-login";

vi.mock("../lib/oidc-login", async (original) => ({ ...await original<typeof import("../lib/oidc-login")>(), navigateLoginDestination: vi.fn() }));
vi.mock("../lib/auth-api", async (original) => ({ ...await original<typeof import("../lib/auth-api")>(), getCurrentIdentity: vi.fn(async () => ({ userId: "admin", displayName: "Admin", workspaceMemberships: [] })) }));
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.clearAllMocks(); });

it("keeps the same server resume transaction through password and enterprise login entries", async () => {
  const target = "/oidc/resume?id=" + "a".repeat(43);
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org", slug: "test", name: "Test" }] }) };
    if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ id: "lark", name: "飞书 / Lark", active: true, enabled: true, loginEnabled: true }] }) };
    return { ok: true, json: async () => ({ available: false }) };
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/login?next=" + encodeURIComponent(target)]}><LoginPage /></MemoryRouter></QueryClientProvider>);
  const enterprise = await screen.findByRole("link", { name: "使用 飞书 / Lark 快捷登录" });
  const link = new URL(enterprise.getAttribute("href")!, "https://fusion.example");
  expect(link.searchParams.get("returnTo")).toBe(target);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "邮箱密码" }));
  await user.type(screen.getByLabelText("邮箱"), "admin@example.test");
  await user.type(screen.getByLabelText("密码"), "TestPassword123!");
  await user.click(screen.getByRole("button", { name: /^登录$/ }));
  expect(navigateLoginDestination).toHaveBeenCalledWith(target, expect.any(Function));
});
