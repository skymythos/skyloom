// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { ShellHeaderPreferences } from "../components/shell-header-preferences";
import * as identityLinkApi from "../lib/account-identity-link";
import * as passwordApi from "../lib/account-password";
import * as api from "../lib/http-api";
import { translate } from "../lib/i18n";
import { createQueryClient } from "../lib/query-feedback";
import type { AccountProfile } from "../lib/types";
import { AccountProfilePage } from "./account-profile-page";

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
vi.mock("../lib/http-api", () => ({ getAccountProfile: vi.fn(), getCurrentIdentity: vi.fn(), saveAccountProfile: vi.fn() }));
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
const profile: AccountProfile = {
  userId: "user-1",
  displayName: "Alex",
  title: "Engineer",
  department: "Platform",
  employeeId: "42",
  manager: "Lin",
  timezone: "Asia/Shanghai",
  language: "zh-CN",
  theme: "system",
  taskNotifications: true,
  approvalNotifications: false,
  revision: 2,
  userRevision: 3,
  updatedAt: "2026-10-14T07:00:00Z",
};
vi.mock("../lib/account-password", async original => ({ ...await original<typeof passwordApi>(), getAccountPassword: vi.fn(), setAccountPassword: vi.fn() }));
vi.mock("../lib/account-identity-link", async original => ({
  ...await original<typeof identityLinkApi>(),
  getAccountIdentityLink: vi.fn(),
  beginAccountIdentityLink: vi.fn(),
  unbindAccountIdentityLink: vi.fn(),
}));
beforeEach(() => {
  vi.mocked(passwordApi.getAccountPassword).mockResolvedValue({ hasPassword: true });
  vi.mocked(identityLinkApi.getAccountIdentityLink).mockResolvedValue({ hasPassword: true, canUnbind: false, activeProvider: null, linked: null });
  vi.mocked(api.getAccountProfile).mockResolvedValue(profile);
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: profile.userId, displayName: profile.displayName, email: "alex@example.com", isAdmin: false, workspaceMemberships: [] });
  vi.mocked(api.saveAccountProfile).mockImplementation(async input => ({ ...profile, ...input.profile, revision: 3, userRevision: 4 }));
});
afterEach(() => { cleanup(); vi.resetAllMocks(); window.localStorage.clear(); });

function page() {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><AccountProfilePage /></QueryClientProvider></ConsolePreferencesProvider>);
  return client;
}

it("puts personal details and sign-in methods on an account page without preferences or git timeout", async () => {
  page();
  expect(await screen.findByRole("heading", { name: "个人资料", level: 1 })).toBeTruthy();
  await screen.findByLabelText("显示名称");
  expect(screen.getByText("alex@example.com")).toBeTruthy();
  expect(screen.getByRole("heading", { name: "登录方式" })).toBeTruthy();
  expect(screen.queryByLabelText("职位")).toBeNull();
  expect(screen.queryByLabelText("Fusion 密码")).toBeNull();
  expect(screen.queryByText("界面与外观")).toBeNull();
  expect(screen.queryByRole("radiogroup", { name: "对话信息模式" })).toBeNull();
  expect(screen.queryByLabelText("Git 克隆超时（分钟）")).toBeNull();
  expect(document.body.textContent).not.toMatch(/revision/);
  expect((screen.getByRole("button", { name: "保存资料" }) as HTMLButtonElement).disabled).toBe(true);
});

it("saves changed profile fields with revision protection and preserves account preferences", async () => {
  const client = page();
  const input = await screen.findByLabelText("显示名称");
  await userEvent.clear(input);
  await userEvent.type(input, "Alex Chen");
  await userEvent.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledWith({ profile: { ...profile, displayName: "Alex Chen" }, expectedRevision: 2, expectedUserRevision: 3 }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(client.getQueryData<AccountProfile>(["account", "profile"])?.displayName).toBe("Alex Chen");
  expect((screen.getByRole("button", { name: "保存资料" }) as HTMLButtonElement).disabled).toBe(true);
});

it("保留失败输入并允许直接重试，原位错误不重复发通知", async () => {
  vi.mocked(api.saveAccountProfile).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ ...profile, displayName: "Retry name", revision: 3, userRevision: 4 });
  const user = userEvent.setup();
  page();
  const input = await screen.findByLabelText("显示名称");
  await user.clear(input);
  await user.type(input, "Retry name");
  await user.click(screen.getByRole("button", { name: "保存资料" }));
  await screen.findByRole("alert");
  expect(input).toHaveProperty("value", "Retry name");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(api.saveAccountProfile).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("alert")).toBeNull();
});

it("retains a draft and its original revisions when a background refresh arrives, then restores the latest value on discard", async () => {
  const client = page();
  const input = await screen.findByLabelText("显示名称");
  await userEvent.clear(input); await userEvent.type(input, "My draft");
  act(() => client.setQueryData(["account", "profile"], { ...profile, displayName: "Changed elsewhere", revision: 9 }));
  expect((input as HTMLInputElement).value).toBe("My draft");
  vi.mocked(api.getAccountProfile).mockResolvedValue({ ...profile, displayName: "Changed elsewhere", revision: 9 });
  vi.mocked(api.saveAccountProfile).mockRejectedValue(new Error("conflict"));
  await userEvent.click(screen.getByRole("button", { name: "保存资料" }));
  expect((await screen.findByRole("alert")).textContent).toContain("输入已保留");
  expect(api.saveAccountProfile).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 2, expectedUserRevision: 3 }));
  expect((input as HTMLInputElement).value).toBe("My draft");
  await userEvent.click(screen.getByRole("button", { name: "取消修改" }));
  expect((input as HTMLInputElement).value).toBe("Changed elsewhere");
  expect(screen.queryByRole("alert")).toBeNull();
});

it("does not submit a blank display name and disables edits during saving", async () => {
  vi.mocked(api.saveAccountProfile).mockReturnValue(new Promise(() => {})); page();
  const input = await screen.findByLabelText("显示名称");
  await userEvent.clear(input); await userEvent.type(input, "   ");
  expect((screen.getByRole("button", { name: "保存资料" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.clear(input); await userEvent.type(input, "Updated");
  await userEvent.click(screen.getByRole("button", { name: "保存资料" }));
  const saving = await screen.findByRole("button", { name: "正在保存…" });
  expect(saving.getAttribute("aria-busy")).toBe("true");
  expect(saving.querySelector("svg")).toBeTruthy();
  expect(notify.success).not.toHaveBeenCalled();
  expect((input as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "取消修改" }) as HTMLButtonElement).disabled).toBe(true);
  expect(api.saveAccountProfile).toHaveBeenCalledTimes(1);
});

it("shows a failed profile read without hiding sign-in methods and can retry", async () => {
  vi.mocked(api.getAccountProfile).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(profile); page();
  expect((await screen.findByRole("alert")).textContent).toContain("无法读取账号资料");
  expect(await screen.findByRole("button", { name: "修改密码" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "重试" }));
  await screen.findByLabelText("显示名称");
});

it("keeps editing after a background profile read fails", async () => {
  const client = page();
  const input = await screen.findByLabelText("显示名称");
  await userEvent.clear(input); await userEvent.type(input, "Kept draft");
  vi.mocked(api.getAccountProfile).mockRejectedValue(new Error("offline"));
  await act(async () => { await client.invalidateQueries({ queryKey: ["account", "profile"] }); });
  await waitFor(() => expect(client.getQueryState(["account", "profile"])?.status).toBe("error"));
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("Kept draft");
  expect((screen.getByRole("button", { name: "保存资料" }) as HTMLButtonElement).disabled).toBe(false);
});

it("places one profile save inside basic profile before login methods and removes work information", async () => {
  page();
  const save = await screen.findByRole("button", { name: "保存资料" });
  expect(screen.getAllByRole("button", { name: "保存资料" })).toHaveLength(1);
  expect(screen.queryByText("工作信息")).toBeNull();
  expect(screen.getByRole("heading", { name: "登录方式" }).compareDocumentPosition(save) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
  expect(save.getAttribute("form")).toBe("account-profile-form");
  expect(await screen.findByRole("button", { name: "修改密码" })).toBeTruthy();
});

it("lets an IM-only account set a first password from the real profile page", async () => {
  vi.mocked(passwordApi.getAccountPassword).mockResolvedValue({ hasPassword: false });
  vi.mocked(passwordApi.setAccountPassword).mockResolvedValue({ hasPassword: true });
  page();
  await screen.findByLabelText("显示名称");
  await userEvent.click(await screen.findByRole("button", { name: "设置密码" }));
  expect(screen.queryByLabelText("当前密码")).toBeNull();
  expect(screen.getByRole("dialog").textContent).not.toMatch(/5\s*分钟|五分钟|重新登录/);
  await userEvent.type(screen.getByLabelText("新密码"), "first-password-123");
  await userEvent.type(screen.getByLabelText("确认新密码"), "first-password-123");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("登录密码已保存。"));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(passwordApi.setAccountPassword).toHaveBeenCalledWith({ currentPassword: "", newPassword: "first-password-123" });
  expect(await screen.findByRole("button", { name: "修改密码" })).toBeTruthy();
  expect(api.saveAccountProfile).not.toHaveBeenCalled();
});

it("requires saving or discarding profile edits before changing the password", async () => {
  page();
  const input = await screen.findByLabelText("显示名称");
  await userEvent.type(input, " draft");
  const password = await screen.findByRole("button", { name: "修改密码" });
  expect((password as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText("请先保存或取消个人资料修改，再设置登录密码。")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect((password as HTMLButtonElement).disabled).toBe(false));
});

it("drops a reverted draft so a later password revision does not poison the next profile edit", async () => {
  const client = page();
  const input = await screen.findByLabelText("显示名称");
  await userEvent.type(input, " draft");
  await userEvent.clear(input); await userEvent.type(input, profile.displayName);
  expect((screen.getByRole("button", { name: "修改密码" }) as HTMLButtonElement).disabled).toBe(false);
  act(() => client.setQueryData(["account", "profile"], { ...profile, userRevision: 4 }));
  await userEvent.type(input, " updated");
  await userEvent.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledWith(expect.objectContaining({ expectedUserRevision: 4 })));
});

function pageWithHeader() {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  client.setQueryData(["account", "profile"], profile);
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><ShellHeaderPreferences /><AccountProfilePage /></QueryClientProvider></ConsolePreferencesProvider>);
  return client;
}

it("rebases an existing display name draft after the header saves language", async () => {
  const user = userEvent.setup();
  const client = pageWithHeader();
  const input = await screen.findByLabelText("显示名称");
  await user.type(input, " draft");
  await user.click(screen.getByRole("button", { name: "语言" }));
  await user.click(screen.getByRole("menuitemradio", { name: "English" }));
  await waitFor(() => expect(client.getQueryData<AccountProfile>(["account", "profile"])?.revision).toBe(3));
  await user.click(screen.getByRole("button", { name: "Save profile" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenLastCalledWith({ profile: { ...profile, language: "en", displayName: "Alex draft", revision: 3, userRevision: 4 }, expectedRevision: 3, expectedUserRevision: 4 }));
});

it("blocks the profile while the header language request is pending and then uses its revision", async () => {
  let finish!: (value: AccountProfile) => void;
  vi.mocked(api.saveAccountProfile).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const user = userEvent.setup();
  pageWithHeader();
  const input = await screen.findByLabelText("显示名称") as HTMLInputElement;
  await user.click(screen.getByRole("button", { name: "语言" }));
  await user.click(screen.getByRole("menuitemradio", { name: "English" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledTimes(1));
  expect(input.disabled).toBe(true);
  expect((screen.getByRole("button", { name: "Save profile" }) as HTMLButtonElement).disabled).toBe(true);
  await act(async () => finish({ ...profile, language: "en", revision: 7, userRevision: 8 }));
  await waitFor(() => expect(input.disabled).toBe(false));
  await user.type(input, " updated");
  await user.click(screen.getByRole("button", { name: "Save profile" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenLastCalledWith({ profile: { ...profile, language: "en", displayName: "Alex updated", revision: 7, userRevision: 8 }, expectedRevision: 7, expectedUserRevision: 8 }));
});

it("keeps a successful profile save when a queued header language save fails", async () => {
  let finish!: (value: AccountProfile) => void;
  vi.mocked(api.saveAccountProfile).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; })).mockRejectedValueOnce(new Error("offline"));
  const user = userEvent.setup();
  const client = pageWithHeader();
  await user.type(await screen.findByLabelText("显示名称"), " saved");
  await user.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledTimes(1));
  await user.click(screen.getByRole("button", { name: "语言" }));
  await user.click(screen.getByRole("menuitemradio", { name: "English" }));
  expect(api.saveAccountProfile).toHaveBeenCalledTimes(1);
  await act(async () => finish({ ...profile, displayName: "Alex saved", revision: 7, userRevision: 8 }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledTimes(2));
  await waitFor(() => expect(client.getQueryData<AccountProfile>(["account", "profile"])?.language).toBe("zh-CN"));
  expect(client.getQueryData<AccountProfile>(["account", "profile"])).toEqual(expect.objectContaining({ displayName: "Alex saved", revision: 7, userRevision: 8 }));
});

it("unlocks IM unbind after an IM-only user sets a password and blocks IM actions during profile drafts", async () => {
  let hasPassword = false;
  vi.mocked(passwordApi.getAccountPassword).mockImplementation(async () => ({ hasPassword }));
  vi.mocked(passwordApi.setAccountPassword).mockImplementation(async () => {
    hasPassword = true;
    return { hasPassword: true };
  });
  vi.mocked(identityLinkApi.getAccountIdentityLink).mockImplementation(async () => ({
    hasPassword,
    canUnbind: hasPassword,
    activeProvider: { id: "feishu", name: "飞书" },
    linked: { provider: "feishu", providerName: "飞书", createdAt: "2026-12-04T08:00:00Z" },
  }));

  page();
  const displayName = await screen.findByLabelText("显示名称");
  const unbindBtn = await screen.findByRole("button", { name: "解除绑定" }) as HTMLButtonElement;
  expect(unbindBtn.disabled).toBe(true);

  // 未保存个人资料草稿同时阻止重新绑定与解除绑定。
  await userEvent.type(displayName, " draft");
  expect((screen.getByRole("button", { name: "重新绑定" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText("请先保存或取消个人资料修改，再调整企业 IM 绑定。")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "取消修改" }));

  // 首次设置密码后，自动刷新绑定状态并解锁解除绑定按钮。
  await userEvent.click(screen.getByRole("button", { name: "设置密码" }));
  await userEvent.type(screen.getByLabelText("新密码"), "first-password-123");
  await userEvent.type(screen.getByLabelText("确认新密码"), "first-password-123");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect((screen.getByRole("button", { name: "解除绑定" }) as HTMLButtonElement).disabled).toBe(false));
});

it("keeps identity link callback error alert visible across profile loading to loaded transition", async () => {
  let resolveProfile!: (value: AccountProfile) => void;
  vi.mocked(api.getAccountProfile).mockImplementationOnce(() => new Promise(resolve => { resolveProfile = resolve; }));
  vi.mocked(identityLinkApi.getAccountIdentityLink).mockResolvedValue({
    hasPassword: true,
    canUnbind: false,
    activeProvider: { id: "feishu", name: "飞书" },
    linked: null,
  });
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/account/profile?identityLinkError=identity_already_linked#login-methods"]}>
          <AccountProfilePage />
        </MemoryRouter>
      </QueryClientProvider>
    </ConsolePreferencesProvider>,
  );

  expect((await screen.findByRole("alert")).textContent).toContain("该企业 IM 账号已绑定到另一个平台账号");
  await act(async () => resolveProfile(profile));
  await screen.findByLabelText("显示名称");
  expect((await screen.findByRole("alert")).textContent).toContain("该企业 IM 账号已绑定到另一个平台账号");
});
