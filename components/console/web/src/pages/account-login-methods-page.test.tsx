// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { AccountLoginMethodsSection } from "./account-login-methods-page";
import * as identityLinkApi from "../lib/account-identity-link";
import * as passwordApi from "../lib/account-password";
import { createQueryClient } from "../lib/query-feedback";

const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
vi.mock("../lib/account-password", async original => ({ ...await original<typeof passwordApi>(), getAccountPassword: vi.fn(), setAccountPassword: vi.fn() }));
vi.mock("../lib/account-identity-link", async original => ({
  ...await original<typeof identityLinkApi>(),
  getAccountIdentityLink: vi.fn(),
  beginAccountIdentityLink: vi.fn(),
  unbindAccountIdentityLink: vi.fn(),
}));

beforeEach(() => {
  vi.mocked(passwordApi.getAccountPassword).mockResolvedValue({ hasPassword: true });
  vi.mocked(identityLinkApi.getAccountIdentityLink).mockResolvedValue({
    hasPassword: true,
    canUnbind: false,
    activeProvider: null,
    linked: null,
  });
});
afterEach(() => { cleanup(); vi.resetAllMocks(); vi.unstubAllGlobals(); vi.restoreAllMocks(); });

function page(passwordBlocked = false, initialEntry?: string) {
  const client = createQueryClient({ notify });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  const content = <AccountLoginMethodsSection passwordBlocked={passwordBlocked} />;
  return render(
    <QueryClientProvider client={client}>
      {initialEntry ? <MemoryRouter initialEntries={[initialEntry]}>{content}</MemoryRouter> : content}
    </QueryClientProvider>,
  );
}

it("keeps password management without requesting the retired account binding", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  page();
  expect(screen.getByRole("heading", { name: "登录方式" })).toBeTruthy();
  expect(await screen.findByRole("button", { name: "修改密码" })).toBeTruthy();
  expect(screen.queryByText(/ApiGo/)).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("allows externally authenticated users to set their first local password", async () => {
  vi.mocked(passwordApi.getAccountPassword).mockResolvedValue({ hasPassword: false });
  page();
  await userEvent.click(await screen.findByRole("button", { name: "设置密码" }));
  expect(screen.getByLabelText("新密码")).toBeTruthy();
  expect(screen.getByLabelText("确认新密码")).toBeTruthy();
  expect(screen.queryByLabelText("当前密码")).toBeNull();
});

it("preserves the profile draft guard before changing a password", async () => {
  page(true);
  expect((await screen.findByRole("button", { name: "修改密码" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText("请先保存或取消个人资料修改，再设置登录密码。")).toBeTruthy();
});

it("starts enterprise IM OAuth binding when unbound and active provider exists", async () => {
  vi.mocked(identityLinkApi.getAccountIdentityLink).mockResolvedValue({
    hasPassword: true,
    canUnbind: false,
    activeProvider: { id: "feishu", name: "飞书" },
    linked: null,
  });
  vi.mocked(identityLinkApi.beginAccountIdentityLink).mockResolvedValue({ url: "https://accounts.feishu.cn/authorize?state=s1" });
  const assign = vi.spyOn(identityLinkApi.accountIdentityLinkNavigation, "assign").mockImplementation(() => {});
  page();
  const bindBtn = await screen.findByRole("button", { name: "绑定 飞书" });
  await userEvent.click(bindBtn);
  await waitFor(() => expect(identityLinkApi.beginAccountIdentityLink).toHaveBeenCalledWith("feishu"));
  expect(assign).toHaveBeenCalledWith("https://accounts.feishu.cn/authorize?state=s1");
});

it("disables unbind when no password is set while keeping rebind enabled", async () => {
  vi.mocked(passwordApi.getAccountPassword).mockResolvedValue({ hasPassword: false });
  vi.mocked(identityLinkApi.getAccountIdentityLink).mockResolvedValue({
    hasPassword: false,
    canUnbind: false,
    activeProvider: { id: "feishu", name: "飞书" },
    linked: { provider: "feishu", providerName: "飞书", createdAt: "2026-12-04T08:00:00Z" },
  });
  page();
  const rebindBtn = await screen.findByRole("button", { name: "重新绑定" }) as HTMLButtonElement;
  const unbindBtn = await screen.findByRole("button", { name: "解除绑定" }) as HTMLButtonElement;
  expect(rebindBtn.disabled).toBe(false);
  expect(unbindBtn.disabled).toBe(true);
  expect(screen.getByText("请先设置登录密码后再解除企业 IM 绑定，避免无法登录。")).toBeTruthy();
});

it("confirms unbind in AlertDialog and displays callback conflict error inside Router", async () => {
  vi.mocked(identityLinkApi.getAccountIdentityLink)
    .mockResolvedValueOnce({
      hasPassword: true,
      canUnbind: true,
      activeProvider: { id: "feishu", name: "飞书" },
      linked: { provider: "feishu", providerName: "飞书", createdAt: "2026-12-04T08:00:00Z" },
    })
    .mockResolvedValueOnce({
      hasPassword: true,
      canUnbind: false,
      activeProvider: { id: "feishu", name: "飞书" },
      linked: null,
    });
  vi.mocked(identityLinkApi.unbindAccountIdentityLink).mockResolvedValue();

  page(false, "/account/profile?identityLinkError=identity_already_linked#login-methods");
  expect((await screen.findByRole("alert")).textContent).toContain("该企业 IM 账号已绑定到另一个平台账号");

  await userEvent.click(screen.getByRole("button", { name: "解除绑定" }));
  const dialog = await screen.findByRole("alertdialog");
  expect(dialog.textContent).toContain("解除企业 IM 绑定");
  await userEvent.click(screen.getByRole("button", { name: "确认解除" }));

  await waitFor(() => expect(identityLinkApi.unbindAccountIdentityLink).toHaveBeenCalledOnce());
  await waitFor(() => expect(notify.success).toHaveBeenCalledWith("已解除企业 IM 绑定。"));
  expect(await screen.findByRole("button", { name: "绑定 飞书" })).toBeTruthy();
});

it("emits unified feedback toast when OAuth link callback succeeds", async () => {
  vi.mocked(identityLinkApi.getAccountIdentityLink).mockResolvedValue({
    hasPassword: true,
    canUnbind: true,
    activeProvider: { id: "feishu", name: "飞书" },
    linked: { provider: "feishu", providerName: "飞书", createdAt: "2026-12-04T08:00:00Z" },
  });

  page(false, "/account/profile?identityLink=linked#login-methods");
  expect(await screen.findByText("已绑定 飞书，可使用该企业 IM 登录。")).toBeTruthy();
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("企业 IM 登录方式已绑定。"));
});
