// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as accessAPI from "../lib/workspace-access";
import * as platformAPI from "../lib/http-api";
import type { PlatformUser } from "../lib/types";
import type { WorkspaceMember } from "../lib/workspace-access";
import { WorkspaceMembersSettingsPage } from "./workspace-members-settings-page";

vi.mock("../lib/workspace-access", async () => {
  const actual = await vi.importActual<typeof import("../lib/workspace-access")>("../lib/workspace-access");
  return { ...actual, getWorkspaceAccess: vi.fn(), listWorkspaceCandidates: vi.fn() };
});
vi.mock("../lib/http-api", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  return { ...actual, listPlatformUsers: vi.fn(), setPlatformUserStatus: vi.fn(), deletePlatformUser: vi.fn() };
});

const admin = { userId: "admin-1", email: "admin@example.com", displayName: "Admin", status: "active" as const, platformRole: "admin" as const, workspaceMemberships: [] };
const member = { userId: "member-1", email: "member@example.com", displayName: "Member", status: "active" as const, platformRole: "member" as const, workspaceMemberships: [{ workspaceId: "workspace-1", workspaceName: "Product Team", role: "workspace_member" as const }] };
const joined = { userId: "member-1", email: "member@example.com", displayName: "Member", status: "active" as const, role: "workspace_member" as const, joinedAt: "2026-09-01T00:00:00Z" };

let platformUsers: PlatformUser[];
let workspaceMembers: WorkspaceMember[];

beforeEach(() => {
  platformUsers = [{ ...admin }, { ...member }];
  workspaceMembers = [{ ...joined }];
  vi.mocked(platformAPI.listPlatformUsers).mockImplementation(async () => [...platformUsers]);
  vi.mocked(accessAPI.getWorkspaceAccess).mockImplementation(async () => ({ members: [...workspaceMembers], invitations: [] }));
  vi.mocked(accessAPI.listWorkspaceCandidates).mockResolvedValue([]);
  vi.mocked(platformAPI.setPlatformUserStatus).mockImplementation(async (id, status) => {
    platformUsers = platformUsers.map((item) => item.userId === id ? { ...item, status } : item);
    workspaceMembers = workspaceMembers.map((item) => item.userId === id ? { ...item, status } : item);
  });
  vi.mocked(platformAPI.deletePlatformUser).mockImplementation(async (id) => {
    platformUsers = platformUsers.filter((item) => item.userId !== id);
    workspaceMembers = workspaceMembers.filter((item) => item.userId !== id);
  });
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

function renderPage(includePlatformUsers = true) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<MemoryRouter><QueryClientProvider client={client}><WorkspaceMembersSettingsPage workspaceId="workspace-1" currentUserId="admin-1" includePlatformUsers={includePlatformUsers} /></QueryClientProvider></MemoryRouter>);
  return client;
}

async function memberRow() {
  const details = await screen.findByRole("button", { name: "查看 member@example.com 的详情" });
  return { details, row: details.closest("tr") as HTMLTableRowElement };
}

describe("成员账户动作", () => {
  it("列表末列禁用先确认；取消回焦到动作，且不打开成员详情", async () => {
    const user = userEvent.setup();
    renderPage();
    const { row } = await memberRow();
    const disable = within(row).getByRole("button", { name: "禁用 member@example.com" });
    await user.click(disable);
    expect(screen.getByRole("dialog", { name: "禁用账户" })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "成员详情" })).toBeNull();
    expect(platformAPI.setPlatformUserStatus).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(document.activeElement).toBe(disable));
    expect(screen.queryByRole("dialog", { name: "禁用账户" })).toBeNull();
  });

  it("确认禁用后列表呈已禁用，并可在末列重新启用", async () => {
    const user = userEvent.setup();
    renderPage();
    const { row } = await memberRow();
    await user.click(within(row).getByRole("button", { name: "禁用 member@example.com" }));
    await user.click(screen.getByRole("button", { name: "确认禁用" }));
    await waitFor(() => expect(platformAPI.setPlatformUserStatus).toHaveBeenCalledWith("member-1", "suspended"));
    await waitFor(() => expect(within(row).getByText("已禁用")).toBeTruthy());
    await user.click(within(row).getByRole("button", { name: "启用 member@example.com" }));
    await waitFor(() => expect(platformAPI.setPlatformUserStatus).toHaveBeenCalledWith("member-1", "active"));
    await waitFor(() => expect(within(row).getByText("正常")).toBeTruthy());
  });

  it("删除成功后移除列表和缓存中的账户、更新计数，并回焦到创建账户", async () => {
    const user = userEvent.setup();
    const client = renderPage();
    const { row } = await memberRow();
    await user.click(within(row).getByRole("button", { name: "删除 member@example.com" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(platformAPI.deletePlatformUser).toHaveBeenCalledWith("member-1"));
    await waitFor(() => expect(screen.queryByRole("button", { name: "查看 member@example.com 的详情" })).toBeNull());
    expect(screen.getByText("1 位平台成员")).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "创建账号" }));
    expect(client.getQueryData<(typeof admin | typeof member)[]>(["admin", "platform-users"])?.map((item) => item.userId)).toEqual(["admin-1"]);
  });

  it("删除失败保留账户；请求未完成时阻止重复提交和 Escape 关闭", async () => {
    let rejectDelete!: (reason: Error) => void;
    vi.mocked(platformAPI.deletePlatformUser).mockImplementation(() => new Promise((_, reject) => { rejectDelete = reject; }));
    const user = userEvent.setup();
    renderPage();
    const { row } = await memberRow();
    await user.click(within(row).getByRole("button", { name: "删除 member@example.com" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    expect(screen.getByRole("button", { name: "正在处理…" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "删除账户" })).toBeTruthy();
    expect(platformAPI.deletePlatformUser).toHaveBeenCalledTimes(1);
    rejectDelete(new Error("仍有未结束任务"));
    expect((await screen.findByRole("alert")).textContent).toContain("请求失败，请稍后重试");
    expect(row.isConnected).toBe(true);
    expect(row.querySelector('[aria-label="查看 member@example.com 的详情"]')).toBeTruthy();
    expect(screen.getByText("2 位平台成员")).toBeTruthy();
  });

  it("成员详情提供相同的禁用和删除动作，当前账户不可操作", async () => {
    const user = userEvent.setup();
    renderPage();
    const { details } = await memberRow();
    await user.click(details);
    const drawer = screen.getByRole("dialog", { name: "成员详情" });
    expect(within(drawer).getByRole("link", { name: "Product Team / 工作区成员 (workspace-1)" }).getAttribute("href")).toBe("/w/workspace-1/settings?section=platform-workspace-members&targetWorkspace=workspace-1");
    await user.click(within(drawer).getByRole("button", { name: "禁用账户" }));
    expect(screen.getByRole("dialog", { name: "禁用账户" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.click(within(drawer).getByRole("button", { name: "删除账户" }));
    expect(screen.getByRole("dialog", { name: "删除账户" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.click(within(drawer).getByRole("button", { name: "关闭成员详情" }));
    await user.click(screen.getByRole("button", { name: "查看 admin@example.com 的详情" }));
    const selfDrawer = screen.getByRole("dialog", { name: "成员详情" });
    expect(within(selfDrawer).getByRole("button", { name: "禁用账户" }).hasAttribute("disabled")).toBe(true);
    expect(within(selfDrawer).getByRole("button", { name: "删除账户" }).hasAttribute("disabled")).toBe(true);
    expect(platformAPI.deletePlatformUser).not.toHaveBeenCalled();
  });

  it("Workspace 独立页没有平台账户删除入口", async () => {
    renderPage(false);
    const { row } = await memberRow();
    expect(within(row).queryByRole("button", { name: "删除 member@example.com" })).toBeNull();
    expect(within(row).queryByRole("button", { name: "禁用 member@example.com" })).toBeNull();
    expect(within(row).getByRole("button", { name: "查看" })).toBeTruthy();
  });
});
