// @vitest-environment jsdom

import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TeamSettingsSectionPage } from "./team-settings-pages";
import { HTTPClientError } from "../lib/http-error";

vi.mock("../lib/workspace-access", () => ({ getWorkspaceAccess: vi.fn(), listWorkspaceCandidates: vi.fn() }));
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listAvailableModels: vi.fn(), listObservabilityRuns: vi.fn(), listWorkspaceModelPolicies: vi.fn(), listPlatformUsers: vi.fn(), saveWorkspaceModelPolicy: vi.fn(), setPlatformUserRole: vi.fn(), setPlatformUserStatus: vi.fn(), deletePlatformUser: vi.fn() }));
const access = await import("../lib/workspace-access");
const rpc = await import("../lib/http-api");

beforeEach(() => {
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "user-a", displayName: "User A", platformRole: "member", isAdmin: false, workspaceMemberships: [] } as never);
  vi.mocked(access.getWorkspaceAccess).mockResolvedValue({ members: [], invitations: [] });
  vi.mocked(access.listWorkspaceCandidates).mockResolvedValue([]);
  vi.mocked(rpc.listObservabilityRuns).mockResolvedValue([]);
  vi.mocked(rpc.listWorkspaceModelPolicies).mockResolvedValue([]);
  vi.mocked(rpc.listPlatformUsers).mockResolvedValue([]);
});

it("团队成员管理只读取当前工作区成员", async () => {
  vi.mocked(access.getWorkspaceAccess).mockResolvedValue({ members: [
    { userId: "member-1", email: "member@example.com", displayName: "Member", status: "active", role: "workspace_member", joinedAt: "2026-08-13T00:00:00Z" },
  ], invitations: [] });
  vi.mocked(rpc.listPlatformUsers).mockResolvedValue([
    { userId: "member-1", email: "member@example.com", displayName: "Member", status: "active", platformRole: "member", workspaceMemberships: [{ workspaceId: "workspace-a", role: "workspace_member" }] },
    { userId: "outside-1", email: "outside@example.com", displayName: "Outside", status: "active", platformRole: "operations", workspaceMemberships: [] },
  ]);
  const client = createQueryClient({ notify });
  render(<QueryClientProvider client={client}><TeamSettingsSectionPage section="roster" workspaceId="workspace-a" currentUserId="user-a" /></QueryClientProvider>);

  expect(await screen.findByRole("button", { name: "查看 member@example.com 的详情" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "查看 outside@example.com 的详情" })).toBeNull();
  expect(screen.getAllByRole("table")).toHaveLength(1);
  expect(screen.getByRole("table", { name: "工作区成员列表" })).toBeTruthy();
  expect(screen.getAllByRole("button", { name: "查看 member@example.com 的详情" })).toHaveLength(1);
  expect(access.getWorkspaceAccess).toHaveBeenCalledWith("workspace-a");
  expect(access.listWorkspaceCandidates).toHaveBeenCalledWith("workspace-a");
  expect(rpc.listPlatformUsers).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "创建账号" })).toBeNull();
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

it("does not keep member usage loading after an unfinished Models request is disabled", async () => {
  vi.mocked(rpc.listAvailableModels).mockReturnValue(new Promise(() => {}));
  const client = createQueryClient({ notify });
  const view = render(<QueryClientProvider client={client}><TeamSettingsSectionPage section="models" workspaceId="workspace-a" currentUserId="user-a" /></QueryClientProvider>);
  await screen.findByText("正在读取模型目录…");
  await waitFor(() => expect(client.getQueryState(["workspace-access", "workspace-a"])?.status).toBe("success"));
  await waitFor(() => expect(client.getQueryState(["observability-runs", "workspace-a"])?.status).toBe("success"));
  view.rerender(<QueryClientProvider client={client}><TeamSettingsSectionPage section="members" workspaceId="workspace-a" currentUserId="user-a" /></QueryClientProvider>);
  expect(await screen.findByText("当前工作区没有成员")).toBeTruthy();
  expect(screen.queryByText("正在读取成员用量…")).toBeNull();
});


it("团队模型配额保存失败保留输入，重试后统一通知", async () => {
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "user-a", displayName: "Admin", platformRole: "member", isAdmin: false, workspaceMemberships: [{ workspaceId: "workspace-a", role: "workspace_admin" }] } as never);
  vi.mocked(access.getWorkspaceAccess).mockResolvedValue({ members: [{ userId: "user-a", email: "admin@example.com", displayName: "Admin", status: "active", role: "workspace_admin", joinedAt: "2026-11-08T00:00:00Z" }], invitations: [] });
  vi.mocked(rpc.listAvailableModels).mockResolvedValue([{ gatewayId: "gateway", gatewayName: "Gateway", logicalName: "model", providerId: "provider", modelId: "model", protocol: "openai-chat-completions" }]);
  vi.mocked(rpc.saveWorkspaceModelPolicy).mockRejectedValueOnce(new HTTPClientError(409, "workspace_governance.revision_conflict", "conflict")).mockResolvedValue({ workspaceId: "workspace-a", modelKey: "gateway:model", enabled: true, monthlyTokenLimit: 123, monthlyCostLimitUsd: 0, revision: 1, updatedBy: "user-a", updatedAt: "2026-11-08T00:00:00Z" });
  const client = createQueryClient({ notify });
  render(<QueryClientProvider client={client}><TeamSettingsSectionPage section="models" workspaceId="workspace-a" currentUserId="user-a" /></QueryClientProvider>);
  const user = userEvent.setup();
  const input = await screen.findByRole("textbox", { name: "model 月 Token 配额" });
  await user.clear(input); await user.type(input, "123");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await screen.findByText("Revision 已变化，请刷新");
  expect((input as HTMLInputElement).value).toBe("123");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(rpc.saveWorkspaceModelPolicy).toHaveBeenLastCalledWith({ workspaceId: "workspace-a", modelKey: "gateway:model", enabled: true, monthlyTokenLimit: 123, monthlyCostLimitUsd: 0, expectedRevision: 0 });
});
