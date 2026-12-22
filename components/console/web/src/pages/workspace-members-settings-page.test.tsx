// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WorkspaceMembersSettingsPage } from "./workspace-members-settings-page";
import * as accessAPI from "../lib/workspace-access";
import * as platformAPI from "../lib/http-api";

vi.mock("../lib/workspace-access", async () => ({ ...await vi.importActual<typeof import("../lib/workspace-access")>("../lib/workspace-access"), getWorkspaceAccess: vi.fn(), listWorkspaceCandidates: vi.fn(), addExistingWorkspaceMember: vi.fn(), createPlatformAccount: vi.fn(), removeWorkspaceMember: vi.fn(), updateWorkspaceMember: vi.fn(), revokeWorkspaceInvitation: vi.fn() }));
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
vi.mock("../lib/http-api", async () => ({ ...await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api"), getCurrentIdentity: vi.fn(), listPlatformUsers: vi.fn(), setPlatformUserRole: vi.fn(), setPlatformUserStatus: vi.fn(), deletePlatformUser: vi.fn() }));

const member = { userId: "member-1", email: "member@example.com", displayName: "Member", status: "active" as const, role: "workspace_member" as const, joinedAt: "2026-09-01T00:00:00Z" };
const account = { userId: "member-1", email: "member@example.com", displayName: "Member", status: "active" as const, platformRole: "member" as const, workspaceMemberships: [] };

function renderPage(scope: "platform" | "workspace") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<MemoryRouter><QueryClientProvider client={client}><WorkspaceMembersSettingsPage workspaceId="workspace-a" currentUserId="admin-1" scope={scope} /></QueryClientProvider></MemoryRouter>);
  return client;
}

beforeEach(() => {
  vi.mocked(platformAPI.getCurrentIdentity).mockResolvedValue({ userId: "admin-1", displayName: "Admin", email: "admin@example.com", platformRole: "admin", isAdmin: true, isSystemAdmin: true, workspaceMemberships: [{ workspaceId: "workspace-a", role: "workspace_admin" }] } as never);
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("成员管理范围", () => {
  it("全局成员分别显示平台角色与每个工作区名称和角色，详情保持对应关系", async () => {
    const memberships = [
      { workspaceId: "workspace-a", workspaceName: "Public", role: "workspace_admin" as const },
      { workspaceId: "workspace-b", workspaceName: "产品团队", role: "workspace_viewer" as const },
      { workspaceId: "workspace-c", workspaceName: "产品团队", role: "workspace_member" as const },
    ];
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([{ ...account, workspaceMemberships: memberships }]);
    const user = userEvent.setup();
    renderPage("platform");
    const trigger = await screen.findByRole("button", { name: "查看 member@example.com 的详情" });
    const row = within(trigger.closest("tr")!);
    expect(screen.getByRole("columnheader", { name: "平台角色" }).getAttribute("scope")).toBe("col");
    expect(screen.getByRole("columnheader", { name: "工作区 / 角色" }).getAttribute("scope")).toBe("col");
    expect(row.getByText("普通成员")).toBeTruthy();
    const expected = ["工作区管理员", "只读成员", "工作区成员"];
    const items = row.getAllByRole("listitem");
    memberships.forEach((membership, index) => {
      const label = `${membership.workspaceName} / ${expected[index]}`;
      const link = within(items[index]).getByRole("link", { name: `${label} (${membership.workspaceId})` });
      expect(link.getAttribute("href")).toBe(`/w/workspace-a/settings?section=platform-workspace-members&targetWorkspace=${membership.workspaceId}`);
      expect(link.querySelector('[data-slot="badge"]')?.textContent).toBe(label);
    });
    expect(row.queryByText("平台管理员")).toBeNull();
    await user.click(trigger);
    const drawer = within(screen.getByRole("dialog", { name: "成员详情" }));
    expect(drawer.getByRole("combobox", { name: "设置 member@example.com 的平台角色" }).textContent).toContain("普通成员");
    memberships.forEach((membership, index) => {
      const label = `${membership.workspaceName} / ${expected[index]}`;
      const link = drawer.getByRole("link", { name: `${label} (${membership.workspaceId})` });
      expect(link.querySelector('[data-slot="badge"]')?.textContent).toBe(label);
      expect(within(link.closest("li")!).getByText(membership.workspaceId)).toBeTruthy();
    });
    expect(accessAPI.getWorkspaceAccess).not.toHaveBeenCalled();
  });

  it("空归属与缺失名称分别呈现，旧 ID 只作辅助识别", async () => {
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([
      account,
      { ...account, userId: "legacy-user", email: "legacy@example.com", workspaceMemberships: [{ workspaceId: "legacy-id", workspaceName: "  ", role: "workspace_admin" }] },
    ]);
    renderPage("platform");
    const empty = (await screen.findByRole("button", { name: "查看 member@example.com 的详情" })).closest("tr")!;
    expect(within(empty).getByText("尚未加入任何工作区")).toBeTruthy();
    const legacy = screen.getByRole("button", { name: "查看 legacy@example.com 的详情" }).closest("tr")!;
    expect(within(legacy).getByRole("link", { name: "名称不可用 / 工作区管理员 (legacy-id)" })).toBeTruthy();
    expect(within(legacy).getByText("legacy-id")).toBeTruthy();
    expect(within(legacy).getByText("名称不可用 / 工作区管理员")).toBeTruthy();
    expect(within(legacy).getByText("普通成员")).toBeTruthy();
  });

  it.each(["not-a-date", "", null, 0])("成员和邀请的非法日期 %s 显示未知，列表与详情仍可用", async invalid => {
    vi.mocked(accessAPI.getWorkspaceAccess).mockResolvedValue({ members: [{ ...member, joinedAt: invalid }], invitations: [{ id: "invite", email: "invite@example.com", role: "workspace_member", expiresAt: invalid }] } as never);
    vi.mocked(accessAPI.listWorkspaceCandidates).mockResolvedValue([]);
    const user = userEvent.setup(); renderPage("workspace");
    const trigger = await screen.findByRole("button", { name: "查看 member@example.com 的详情" });
    expect(screen.getAllByText(/时间未知/)).toHaveLength(2);
    expect(screen.getByText("invite@example.com")).toBeTruthy();
    expect(screen.getByRole("button", { name: "撤销 invite@example.com 的邀请" })).toBeTruthy();
    await user.click(trigger);
    expect(screen.getByRole("button", { name: "移除 member@example.com" })).toBeTruthy();
  });

  it("全局只读取平台账号，创建账号后不增加工作区成员关系", async () => {
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([account]);
    vi.mocked(accessAPI.createPlatformAccount).mockResolvedValue({ user: { userId: "new-1", email: "new@example.com", displayName: "New", status: "active", platformRole: "member", workspaceMemberships: [] } });
    const user = userEvent.setup();
    const client = renderPage("platform");
    expect(await screen.findByRole("table", { name: "平台成员列表" })).toBeTruthy();
    expect(accessAPI.getWorkspaceAccess).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "创建账号" }));
    const password = (screen.getByLabelText("初始密码") as HTMLInputElement).value;
    expect(password.length).toBe(43);
    await user.type(screen.getByLabelText("姓名"), "New");
    await user.type(screen.getByLabelText("账号邮箱"), "new@example.com");
    await user.click(screen.getByRole("button", { name: "创建账号" }));
    await waitFor(() => expect(accessAPI.createPlatformAccount).toHaveBeenCalledWith("new@example.com", "New", "member", password));
    expect((await screen.findByLabelText("初始密码") as HTMLInputElement).value).toBe(password);
    expect(JSON.stringify(client.getQueryCache().getAll().map((query) => query.state.data))).not.toContain(password);
    await user.click(screen.getByRole("button", { name: "完成" }));
    expect(screen.queryByLabelText("初始密码")).toBeNull();
  });

  it("工作区只列成员，并从真实候选账号加入", async () => {
    vi.mocked(accessAPI.getWorkspaceAccess).mockResolvedValue({ members: [member], invitations: [] });
    vi.mocked(accessAPI.listWorkspaceCandidates).mockResolvedValue([{ userId: "member-1", email: "member@example.com", displayName: "Member", status: "active" }, { userId: "new-1", email: "new@example.com", displayName: "New", status: "active" }]);
    vi.mocked(accessAPI.addExistingWorkspaceMember).mockResolvedValue({ ...member, userId: "new-1", email: "new@example.com", displayName: "New" });
    const user = userEvent.setup();
    renderPage("workspace");
    expect(await screen.findByRole("table", { name: "工作区成员列表" })).toBeTruthy();
    expect(platformAPI.listPlatformUsers).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "添加成员" }));
    await user.click(screen.getByRole("combobox", { name: "平台账号" }));
    await user.click(screen.getByRole("option", { name: "New · new@example.com" }));
    await user.click(screen.getByRole("button", { name: "添加成员" }));
    await waitFor(() => expect(accessAPI.addExistingWorkspaceMember).toHaveBeenCalledWith("workspace-a", "new-1", "workspace_member"));
  });

  it("候选读取失败时保留工作区成员并阻止添加", async () => {
    vi.mocked(accessAPI.getWorkspaceAccess).mockResolvedValue({ members: [member], invitations: [] });
    vi.mocked(accessAPI.listWorkspaceCandidates).mockRejectedValue(new Error("denied"));
    const user = userEvent.setup();
    renderPage("workspace");
    expect(await screen.findByRole("button", { name: "查看 member@example.com 的详情" })).toBeTruthy();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("无法读取平台账号");
    expect(alert.className).toContain("text-destructive");
    await user.click(screen.getByRole("button", { name: "添加成员" }));
    expect(screen.getByRole("button", { name: "添加成员" }).hasAttribute("disabled")).toBe(true);
  });

  it("创建失败保留输入和密码，放弃草稿后清空", async () => {
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([]);
    vi.mocked(accessAPI.createPlatformAccount).mockRejectedValue(Object.assign(new Error("private diagnostic"), { code: "workspace_access.account_exists" }));
    const user = userEvent.setup();
    renderPage("platform");
    await user.click(await screen.findByRole("button", { name: "创建账号" }));
    const password = (screen.getByLabelText("初始密码") as HTMLInputElement).value;
    await user.type(screen.getByLabelText("姓名"), "New");
    await user.type(screen.getByLabelText("账号邮箱"), "new@example.com");
    await user.click(screen.getByRole("button", { name: "创建账号" }));
    expect((await screen.findByRole("alert")).textContent).toContain("该邮箱已有账号");
    expect((screen.getByLabelText("初始密码") as HTMLInputElement).value).toBe(password);
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(screen.getByRole("dialog", { name: "放弃未保存的成员修改？" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "放弃修改" }));
    expect(screen.queryByLabelText("初始密码")).toBeNull();
    await user.click(screen.getByRole("button", { name: "创建账号" }));
    expect((screen.getByLabelText("账号邮箱") as HTMLInputElement).value).toBe("");
    expect((screen.getByLabelText("初始密码") as HTMLInputElement).value).not.toBe(password);
  });

  it("创建提交期间禁止重复提交与关闭", async () => {
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([]);
    let finish!: (value: accessAPI.CreatedPlatformAccount) => void;
    vi.mocked(accessAPI.createPlatformAccount).mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    const user = userEvent.setup();
    renderPage("platform");
    await user.click(await screen.findByRole("button", { name: "创建账号" }));
    await user.type(screen.getByLabelText("姓名"), "New");
    await user.type(screen.getByLabelText("账号邮箱"), "new@example.com");
    await user.click(screen.getByRole("button", { name: "创建账号" }));
    expect(screen.getByRole("button", { name: "正在创建…" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "创建平台账号" })).toBeTruthy();
    expect(accessAPI.createPlatformAccount).toHaveBeenCalledTimes(1);
    finish({ user: { userId: "new-1", email: "new@example.com", displayName: "New", status: "active", platformRole: "member", workspaceMemberships: [] } });
    expect(await screen.findByText(/账号已创建/)).toBeTruthy();
  });

  it("工作区角色修改与移出保留服务端错误和焦点", async () => {
    vi.mocked(accessAPI.getWorkspaceAccess).mockResolvedValue({ members: [member], invitations: [] });
    vi.mocked(accessAPI.listWorkspaceCandidates).mockResolvedValue([]);
    vi.mocked(accessAPI.updateWorkspaceMember).mockResolvedValue({ updated: true });
    vi.mocked(accessAPI.removeWorkspaceMember).mockRejectedValue(Object.assign(new Error("private diagnostic"), { code: "workspace_access.last_admin" }));
    const user = userEvent.setup();
    renderPage("workspace");
    const trigger = await screen.findByRole("button", { name: "查看 member@example.com 的详情" });
    await user.click(trigger);
    await user.click(screen.getByRole("combobox", { name: "设置 member@example.com 的角色" }));
    await user.click(screen.getByRole("option", { name: "只读" }));
    await waitFor(() => expect(accessAPI.updateWorkspaceMember).toHaveBeenCalledWith("workspace-a", "member-1", "workspace_viewer"));
    await user.click(screen.getByRole("button", { name: "移除 member@example.com" }));
    await user.click(screen.getByRole("button", { name: "移除成员" }));
    expect((await screen.findByRole("alert")).textContent).toContain("工作区必须保留至少一位管理员");
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.keyboard("{Escape}");
    expect(document.activeElement).toBe(trigger);
  });

  it("无可添加平台成员时禁用候选下拉并展示前往全局成员管理入口", async () => {
    vi.mocked(platformAPI.getCurrentIdentity).mockResolvedValue({ userId: "admin-1", displayName: "Admin", platformRole: "admin", isAdmin: true, workspaceMemberships: [] } as never);
    vi.mocked(accessAPI.getWorkspaceAccess).mockResolvedValue({ members: [member], invitations: [] });
    vi.mocked(accessAPI.listWorkspaceCandidates).mockResolvedValue([{ userId: "member-1", email: "member@example.com", displayName: "Member", status: "active" }]);
    const user = userEvent.setup();
    renderPage("workspace");
    await screen.findByRole("table", { name: "工作区成员列表" });
    await user.click(screen.getByRole("button", { name: "添加成员" }));
    const candidateSelect = screen.getByRole("combobox", { name: "平台账号" });
    expect(candidateSelect.hasAttribute("disabled")).toBe(true);
    expect(candidateSelect.textContent).toContain("暂无可添加的平台账号");
    const link = screen.getByRole("link", { name: "前往全局成员管理" });
    expect(link.getAttribute("href")).toBe("/w/workspace-a/settings?section=platform-members");
  });

  it("平台账号创建成功后展示前往分配工作区按钮", async () => {
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([account]);
    vi.mocked(accessAPI.createPlatformAccount).mockResolvedValue({ user: { userId: "new-2", email: "new2@example.com", displayName: "New2", status: "active", platformRole: "member", workspaceMemberships: [] } });
    const user = userEvent.setup();
    renderPage("platform");
    await screen.findByRole("table", { name: "平台成员列表" });
    await user.click(screen.getByRole("button", { name: "创建账号" }));
    await user.type(screen.getByLabelText("姓名"), "New2");
    await user.type(screen.getByLabelText("账号邮箱"), "new2@example.com");
    await user.click(screen.getByRole("button", { name: "创建账号" }));
    const assignLink = await screen.findByRole("link", { name: "前往分配工作区" });
    expect(assignLink.getAttribute("href")).toBe("/w/workspace-a/settings?section=platform-workspaces");
  });

  it("默认工作区未自定义改名时按当前语言显示为「默认 / 角色」", async () => {
    const memberships = [
      { workspaceId: "ws-default", workspaceName: "Default", workspacePublic: true, role: "workspace_admin" as const },
      { workspaceId: "ws-custom", workspaceName: "Default", workspacePublic: false, role: "workspace_member" as const },
    ];
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([{ ...account, workspaceMemberships: memberships }]);
    renderPage("platform");
    const trigger = await screen.findByRole("button", { name: "查看 member@example.com 的详情" });
    const row = within(trigger.closest("tr")!);
    expect(row.getByRole("link", { name: "默认 / 工作区管理员 (ws-default)" })).toBeTruthy();
    expect(row.getByRole("link", { name: "Default / 工作区成员 (ws-custom)" })).toBeTruthy();
  });

  it("在非 HTTPS 私有化环境缺少 navigator.clipboard 时仍可复制创建账号的登录信息", async () => {
    vi.mocked(platformAPI.listPlatformUsers).mockResolvedValue([account]);
    vi.mocked(accessAPI.createPlatformAccount).mockResolvedValue({ user: { userId: "new-3", email: "new3@example.com", displayName: "New3", status: "active", platformRole: "member", workspaceMemberships: [] } });
    let copiedText = "";
    document.execCommand = vi.fn((command: string) => {
      if (command !== "copy") return false;
      copiedText = (document.activeElement as HTMLTextAreaElement | null)?.value ?? "";
      return true;
    });
    const user = userEvent.setup();
    vi.stubGlobal("navigator", { userAgent: navigator.userAgent });
    try {
      renderPage("platform");
      await screen.findByRole("table", { name: "平台成员列表" });
      await user.click(screen.getByRole("button", { name: "创建账号" }));
      const password = (screen.getByLabelText("初始密码") as HTMLInputElement).value;
      await user.type(screen.getByLabelText("姓名"), "New3");
      await user.type(screen.getByLabelText("账号邮箱"), "new3@example.com");
      await user.click(screen.getByRole("button", { name: "创建账号" }));
      await screen.findByRole("button", { name: "完成" });
      await user.click(screen.getByRole("button", { name: "复制登录信息" }));
      expect(await screen.findByText("登录信息已复制")).toBeTruthy();
      expect(document.execCommand).toHaveBeenCalledWith("copy");
      expect(copiedText).toContain("new3@example.com");
      expect(copiedText).toContain(password);
    } finally {
      vi.unstubAllGlobals();
      delete (document as { execCommand?: unknown }).execCommand;
    }
  });
});
