// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountPasswordSection } from "./account-password-section";
import * as api from "../lib/account-password";
import { createQueryClient } from "../lib/query-feedback";
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
vi.mock("../lib/account-password", async original => ({ ...await original<typeof api>(), getAccountPassword: vi.fn(), setAccountPassword: vi.fn() }));
beforeEach(() => {
  vi.mocked(api.getAccountPassword).mockResolvedValue({ hasPassword: false });
  vi.mocked(api.setAccountPassword).mockResolvedValue({ hasPassword: true });
});
afterEach(() => { cleanup(); vi.resetAllMocks(); });
function page() { render(<QueryClientProvider client={createQueryClient({ notify })}><AccountPasswordSection /></QueryClientProvider>); }
it("sets a first password only after length and confirmation match, then clears secrets", async () => {
  page(); await userEvent.click(await screen.findByRole("button", { name: "设置密码" }));
  expect(screen.queryByLabelText("当前密码")).toBeNull();
  const password = screen.getByLabelText("新密码");
  await waitFor(() => expect(document.activeElement).toBe(password));
  await userEvent.type(password, "short");
  expect((screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(true);
  expect(password.getAttribute("aria-invalid")).toBe("true");
  await userEvent.clear(password); await userEvent.type(password, "new-password-123");
  await userEvent.type(screen.getByLabelText("确认新密码"), "different");
  expect(screen.getByText("两次输入的密码不一致。")).toBeTruthy();
  await userEvent.clear(screen.getByLabelText("确认新密码")); await userEvent.type(screen.getByLabelText("确认新密码"), "new-password-123");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("登录密码已保存。"));
  expect(screen.queryByText("登录密码已保存。")).toBeNull();
  expect(api.setAccountPassword).toHaveBeenCalledWith({ currentPassword: "", newPassword: "new-password-123" });
  await userEvent.click(screen.getByRole("button", { name: "修改密码" }));
  expect((screen.getByLabelText("新密码") as HTMLInputElement).value).toBe("");
});
it("keeps errors in the dialog, prevents duplicate submits, and clears on Escape", async () => {
  vi.mocked(api.getAccountPassword).mockResolvedValue({ hasPassword: true });
  vi.mocked(api.setAccountPassword).mockRejectedValueOnce(new api.AccountPasswordError("current_password_invalid"));
  page(); const trigger = await screen.findByRole("button", { name: "修改密码" }); await userEvent.click(trigger);
  await userEvent.type(screen.getByLabelText("当前密码"), "wrong");
  await userEvent.type(screen.getByLabelText("新密码"), "new-password-123");
  await userEvent.type(screen.getByLabelText("确认新密码"), "new-password-123");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  expect((await screen.findByRole("alert")).textContent).toContain("当前密码不正确");
  expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("wrong");
  expect(notify.error).not.toHaveBeenCalled();
  expect(notify.success).not.toHaveBeenCalled();
  await userEvent.keyboard("{Escape}");
  expect(document.activeElement).toBe(trigger);
  await userEvent.click(trigger);
  expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("");
  expect(screen.queryByRole("alert")).toBeNull();
});


it("密码提交等待时显示加载反馈并阻止重复保存，成功使用密码专用通知", async () => {
  let complete!: () => void;
  vi.mocked(api.setAccountPassword).mockImplementationOnce(() => new Promise(resolve => { complete = () => resolve({ hasPassword: true }); }));
  page(); const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "设置密码" }));
  await user.type(screen.getByLabelText("新密码"), "new-password-123");
  await user.type(screen.getByLabelText("确认新密码"), "new-password-123");
  const save = screen.getByRole("button", { name: "保存设置" });
  await user.click(save);
  expect(save.getAttribute("aria-busy")).toBe("true");
  expect(save.textContent).toBe("正在保存…");
  expect(save.hasAttribute("disabled")).toBe(true);
  await user.click(save);
  expect(api.setAccountPassword).toHaveBeenCalledOnce();
  expect(notify.success).not.toHaveBeenCalled();
  complete();
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("登录密码已保存。"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});
