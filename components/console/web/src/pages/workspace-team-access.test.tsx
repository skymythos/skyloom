// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { dashboardFixture } from "../../fixtures/team-overview-live/data";
import { getCurrentIdentity, listOrganizations } from "../lib/http-api";
import type { AuthIdentity } from "../lib/types";
import { SettingsPage } from "./settings-page";
import { WorkspaceSettingsPage } from "./workspace-settings-page";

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
vi.mock("../lib/http-api", async original => ({
  ...await original<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  listOrganizations: vi.fn(),
}));

function identity(role: "workspace_admin" | "workspace_member" | "workspace_viewer", platformRole: AuthIdentity["platformRole"] = "member"): AuthIdentity {
  return { userId: "user", platformRole, workspaceMemberships: [
    { workspaceId: "current", workspaceName: "Current team", role },
    { workspaceId: "other", workspaceName: "Other team", role: "workspace_admin" },
  ] } as AuthIdentity;
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(getCurrentIdentity).mockResolvedValue(identity("workspace_admin"));
  vi.mocked(listOrganizations).mockRejectedValue(new Error("Organization directory is unavailable"));
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input), "http://fixture");
    const fixture = dashboardFixture(url);
    const data = fixture ?? (url.pathname.endsWith("/workspace/get")
      ? { id: "current", name: "Current team", status: "active", revision: 1 }
      : url.pathname.endsWith("/workspace-access/get") ? { members: [], invitations: [] }
      : url.pathname.endsWith("/governance/model-default-get") ? { workspaceId: "current", modelKey: "", revision: 0 } : []);
    return new Response(JSON.stringify({ code: "ok", data, ...(Array.isArray(data) ? { total: data.length } : {}) }), { status: 200 });
  }));
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

function mount(section = "team-overview") {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <MemoryRouter initialEntries={[`/w/current/settings?section=${section}`]}><Routes>
      <Route path="/w/:workspaceId/settings" element={<SettingsPage />} />
      <Route path="/w/:workspaceId/workspace-settings" element={<WorkspaceSettingsPage />} />
    </Routes></MemoryRouter>
  </QueryClientProvider>);
}

it.each(["member", "operations", "admin"] as const)("allows current Workspace Admin with platform role %s into the real dashboard", async platformRole => {
  vi.mocked(getCurrentIdentity).mockResolvedValue(identity("workspace_admin", platformRole));
  mount();
  expect(await screen.findByRole("heading", { name: "Workspace 工作成效" })).toBeTruthy();
  expect(await screen.findByText("Verification engineer")).toBeTruthy();
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  expect(listOrganizations).not.toHaveBeenCalled();
  const requests = vi.mocked(fetch).mock.calls.map(([url]) => new URL(String(url), "http://fixture"));
  for (const suffix of ["/work/overview", "/work/merge-requests", "/employees/work-summary", "/observability/workspace-overview"]) {
    expect(requests.some(url => url.pathname.endsWith(suffix) && url.searchParams.get("workspaceId") === "current")).toBe(true);
  }
});

it.each(["workspace_member", "workspace_viewer"] as const)("rejects %s even when the user administers another Workspace", async role => {
  vi.mocked(getCurrentIdentity).mockResolvedValue(identity(role));
  mount();
  await screen.findByText("需要当前工作区的管理员权限");
  expect(screen.queryByRole("heading", { name: "Workspace 工作成效" })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
  expect(listOrganizations).not.toHaveBeenCalled();
});

it.each(["team-roster", "members"])("routes legacy %s to current Workspace members without platform accounts", async section => {
  mount(section);
  await screen.findByRole("table", { name: "工作区成员列表" });
  expect(screen.queryByRole("button", { name: "创建账号" })).toBeNull();
  expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).includes("/workspace-access/get?workspaceId=current"))).toBe(true);
  expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).includes("/team/list"))).toBe(false);
  expect(listOrganizations).not.toHaveBeenCalled();
});

it.each(["team-models", "models"])("routes legacy %s to the shared model configuration", async section => {
  mount(section);
  await screen.findByRole("combobox", { name: "新任务默认模型" });
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  expect(listOrganizations).not.toHaveBeenCalled();
});

it("keeps platform member administration restricted for Workspace Admin", async () => {
  mount("platform-members");
  await waitFor(() => expect(screen.getByText("需要 Admin 权限")).toBeTruthy());
  expect(screen.queryByRole("button", { name: "创建账号" })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});
