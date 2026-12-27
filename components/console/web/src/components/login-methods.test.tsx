// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { EnterpriseProviderStatus } from "../lib/types";
import { isEnterpriseLoginProvider, LoginMethods } from "./login-methods";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

function renderMethods(provider: EnterpriseProviderStatus | null = null) {
  const ui = (value: EnterpriseProviderStatus | null) => <LoginMethods passwordForm={<p>Password form</p>} enterpriseProvider={value} organizationId="org-1" returnTo="/w/test/settings?section=platform-im" qrPending={false} qrError="" onQRLogin={vi.fn()} />;
  const view = render(ui(provider));
  return { ...view, setProvider: (value: EnterpriseProviderStatus | null) => view.rerender(ui(value)) };
}

it.each(["lark", "feishu", "slack", "wecom", "dingtalk"] as const)("accepts active %s login and rejects content-only or inactive configuration", (id) => {
  const provider = { id, name: id, enabled: true, active: true };
  expect(isEnterpriseLoginProvider(provider)).toBe(true);
  expect(isEnterpriseLoginProvider({ ...provider, active: false })).toBe(false);
  expect(isEnterpriseLoginProvider({ ...provider, loginEnabled: false, contentGrantEnabled: true })).toBe(false);
});

it("renders password login immediately without requesting a retired sign-in status", () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  renderMethods();
  expect(screen.getByText("Password form")).toBeTruthy();
  expect(screen.queryByRole("tablist")).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("defaults to an asynchronously loaded Lark entry and keeps password last and selectable by keyboard", async () => {
  const view = renderMethods();
  expect(screen.getByText("Password form")).toBeTruthy();
  const provider: EnterpriseProviderStatus = { id: "lark", name: "Lark", active: true, enabled: true };
  view.setProvider(provider);
  const tab = screen.getByRole("tab", { name: /^Lark$/ });
  expect(screen.getAllByRole("tab").map((value) => value.textContent)).toEqual(["Lark", "邮箱密码"]);
  expect(tab.getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByText("Password form")).toBeNull();
  await userEvent.click(tab);
  await userEvent.keyboard("{ArrowRight}");
  const password = screen.getByRole("tab", { name: "邮箱密码" });
  expect(password.getAttribute("aria-selected")).toBe("true");
  expect(document.activeElement).toBe(password);
  view.setProvider({ ...provider });
  expect(password.getAttribute("aria-selected")).toBe("true");
  expect(screen.getByText("Password form")).toBeTruthy();
  await userEvent.keyboard("{ArrowLeft}");
  expect(tab.getAttribute("aria-selected")).toBe("true");
});

it("shows Slack browser authorization without a phone scanning option", async () => {
  renderMethods({ id: "slack", name: "Slack", active: true, enabled: true });
  await userEvent.click(screen.getByRole("tab", { name: "Slack" }));
  const link = screen.getByRole("link", { name: "使用 Slack 快捷登录" });
  const target = new URL(link.getAttribute("href")!, "https://fusion.localhost");
  expect(target.pathname).toBe("/auth/enterprise/slack");
  expect(target.searchParams.get("organizationId")).toBe("org-1");
  expect(target.searchParams.get("returnTo")).toBe("/w/test/settings?section=platform-im");
  expect(screen.queryByRole("button", { name: "扫码登录" })).toBeNull();
});

it("cancels an active in-place QR flow when switching to the password tab", async () => {
  const onCancelQRLogin = vi.fn();
  render(
    <LoginMethods
      passwordForm={<p>Password form</p>}
      enterpriseProvider={{ id: "feishu", name: "飞书", active: true, enabled: true }}
      organizationId="org-1"
      returnTo="/"
      qrLogin={{ id: "challenge-1", authorizationUrl: "https://open.feishu.cn/authorize?state=1", expiresAt: "2026-09-04T13:00:00+08:00" }}
      qrPending={false}
      qrError=""
      onQRLogin={vi.fn()}
      onCancelQRLogin={onCancelQRLogin}
    />,
  );
  expect(screen.getByRole("heading", { name: "使用 飞书 扫码登录" })).toBeTruthy();
  await userEvent.click(screen.getByRole("tab", { name: "邮箱密码" }));
  expect(onCancelQRLogin).toHaveBeenCalledOnce();
});


it("keeps the expired QR regeneration control outside the image", () => {
  render(<LoginMethods
    passwordForm={<p>Password form</p>}
    enterpriseProvider={{ id: "feishu", name: "飞书", active: true, enabled: true }}
    organizationId="org-1" returnTo="/"
    qrLogin={{ id: "challenge-1", authorizationUrl: "https://example.com/qr", expiresAt: "2026-09-04T13:00:00+08:00", expired: true }}
    qrPending={false} qrError="" onQRLogin={vi.fn()} onCancelQRLogin={vi.fn()}
  />);
  const image = screen.getByRole("img", { name: /飞书/ });
  const regenerate = screen.getByRole("button", { name: "重新生成" });
  expect(image.contains(regenerate)).toBe(false);
});
