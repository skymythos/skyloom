// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { saveAccountProfile } from "../lib/http-api";
import { translate } from "../lib/i18n";
import { createQueryClient } from "../lib/query-feedback";
import type { AccountProfile } from "../lib/types";
import { ConsolePreferencesProvider } from "./console-preferences";
import { ShellHeaderPreferences } from "./shell-header-preferences";

vi.mock("../lib/http-api", () => ({ saveAccountProfile: vi.fn() }));
afterEach(() => { cleanup(); vi.resetAllMocks(); localStorage.clear(); });
const profile: AccountProfile = { userId: "user", displayName: "User", title: "", department: "", employeeId: "", manager: "", timezone: "UTC", language: "zh-CN", theme: "system", taskNotifications: true, approvalNotifications: true, revision: 2, userRevision: 3, updatedAt: "" };

function setup() {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setQueryData(["account", "profile"], profile);
  render(<QueryClientProvider client={client}><ConsolePreferencesProvider><ShellHeaderPreferences /></ConsolePreferencesProvider></QueryClientProvider>);
  return { client, notify, user: userEvent.setup() };
}

it("顶栏语言切换等待真实保存完成后只通知一次", async () => {
  let finish!: (value: AccountProfile) => void;
  vi.mocked(saveAccountProfile).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const { client, notify, user } = setup();
  await user.click(screen.getByRole("button", { name: translate("zh-CN", "language.label") }));
  await user.click(screen.getByRole("menuitemradio", { name: "English" }));
  expect(localStorage.getItem("fusion-language")).toBe("en");
  expect(notify.success).not.toHaveBeenCalled();
  expect(saveAccountProfile).toHaveBeenCalledExactlyOnceWith({ profile: { ...profile, language: "en" }, expectedRevision: 2, expectedUserRevision: 3 });
  await act(async () => { finish({ ...profile, language: "en", revision: 3, userRevision: 4 }); });
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(client.getQueryData<AccountProfile>(["account", "profile"])?.revision).toBe(3);
});

it("顶栏语言保存失败显示通知并回滚语言和账号缓存", async () => {
  vi.mocked(saveAccountProfile).mockRejectedValueOnce(new Error("offline"));
  const { client, notify, user } = setup();
  await user.click(screen.getByRole("button", { name: translate("zh-CN", "language.label") }));
  await user.click(screen.getByRole("menuitemradio", { name: "English" }));
  await waitFor(() => expect(notify.error).toHaveBeenCalledTimes(1));
  expect(notify.success).not.toHaveBeenCalled();
  await waitFor(() => expect(localStorage.getItem("fusion-language")).toBe("zh-CN"));
  expect(client.getQueryData(["account", "profile"])).toEqual(profile);
});

it("顶栏外观菜单支持切换外观模式且不再展示界面密度", async () => {
  const { user } = setup();
  await user.click(screen.getByRole("button", { name: translate("zh-CN", "theme.label") }));
  expect(screen.queryByText("界面密度")).toBeNull();
  expect(screen.queryByRole("menuitemradio", { name: "紧凑" })).toBeNull();
  expect(screen.queryByRole("menuitemradio", { name: "标准" })).toBeNull();
  await user.click(screen.getByRole("menuitemradio", { name: translate("zh-CN", "theme.dark") }));
  expect(localStorage.getItem("fusion-theme")).toBe("dark");
  expect(document.documentElement.dataset.theme).toBe("dark");
});
