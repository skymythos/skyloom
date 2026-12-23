// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { createQueryClient } from "../lib/query-feedback";
import { getAccountProfile, getChatActionModeSettings, saveAccountProfile, updateChatActionMode } from "../lib/http-api";
import type { AccountProfile, AgentActionModeSettings, AuthIdentity } from "../lib/types";
import { AccountSettingsPage } from "./account-settings-page";

vi.mock("../lib/http-api", async original => ({ ...await original<typeof import("../lib/http-api")>(), getAccountProfile: vi.fn(), saveAccountProfile: vi.fn(), getChatActionModeSettings: vi.fn(), updateChatActionMode: vi.fn() }));
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
const profile: AccountProfile = { userId: "user-1", displayName: "User", timezone: "Asia/Shanghai", language: "zh-CN", theme: "system", taskNotifications: true, approvalNotifications: false, revision: 2, userRevision: 3, updatedAt: "2026-11-08T00:00:00Z" };
const modes: AgentActionModeSettings = { userDefault: { mode: "confirm_each", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "confirm_each", effectiveMode: "confirm_each", limitedByWorkspace: false, policyRevision: "1" };
beforeEach(() => {
  vi.mocked(getAccountProfile).mockResolvedValue(profile);
  vi.mocked(getChatActionModeSettings).mockResolvedValue(modes);
});
afterEach(() => { cleanup(); vi.resetAllMocks(); });
function mount() {
  const client = createQueryClient({ notify });
  render(<QueryClientProvider client={client}><AccountSettingsPage section="preferences" workspaceId="w" identity={{ userId: "user-1" } as AuthIdentity} /></QueryClientProvider>);
  return userEvent.setup();
}

it("账号偏好保存中禁用提交，失败保留输入且只原位报错，重试成功统一通知", async () => {
  let fail!: (error: Error) => void;
  vi.mocked(saveAccountProfile).mockImplementationOnce(() => new Promise((_resolve, reject) => { fail = reject; })).mockResolvedValue({ ...profile, timezone: "UTC", revision: 3 });
  const user = mount();
  const input = await screen.findByRole("textbox", { name: "时区" });
  await user.clear(input); await user.type(input, "UTC");
  const save = screen.getByRole("button", { name: "保存设置" });
  await user.click(save);
  expect(save.getAttribute("aria-busy")).toBe("true");
  expect(save.hasAttribute("disabled")).toBe(true);
  expect(save.textContent).toBe("正在保存…");
  await user.click(save);
  expect(saveAccountProfile).toHaveBeenCalledOnce();
  expect(notify.success).not.toHaveBeenCalled();
  fail(new Error("offline"));
  await screen.findByText("保存失败：资料可能已在其他页面更新，请刷新后重试。");
  expect((input as HTMLInputElement).value).toBe("UTC");
  expect(notify.error).not.toHaveBeenCalled();
  expect(notify.success).not.toHaveBeenCalled();
  await user.click(save);
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(saveAccountProfile).toHaveBeenLastCalledWith({ profile: { ...profile, timezone: "UTC" }, expectedRevision: 2, expectedUserRevision: 3 });
});

it("默认授权即时保存统一通知且不增加额外保存按钮", async () => {
  vi.mocked(updateChatActionMode).mockResolvedValue({ ...modes, userDefault: { mode: "automatic", revision: 2 }, requestedMode: "automatic", effectiveMode: "automatic" });
  const user = mount();
  const automatic = await screen.findByRole("radio", { name: /^自动执行/ });
  await user.click(automatic);
  await waitFor(() => expect(updateChatActionMode).toHaveBeenCalledWith({ workspaceId: "w", scope: "user_default", mode: "automatic", expectedRevision: 1 }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(screen.getAllByRole("button", { name: "保存设置" })).toHaveLength(1);
});
