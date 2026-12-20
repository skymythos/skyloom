// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { EnvironmentVariable } from "../../lib/environment-config-api";
import { EnvironmentVariableSaveError } from "../../lib/environment-variable-save";
import { translate } from "../../lib/i18n";
import { createQueryClient } from "../../lib/query-feedback";
import { PersonalVariableBatchDialog } from "./personal-variable-batch-dialog";

afterEach(cleanup);
function setup(onSave = vi.fn().mockResolvedValue(undefined), existingKeys: string[] = []) {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  const onClose = vi.fn();
  render(<QueryClientProvider client={client}><PersonalVariableBatchDialog open onClose={onClose} existingKeys={existingKeys} onSave={onSave} /></QueryClientProvider>);
  return { onSave, onClose, notify };
}
function fill(row: number, key: string, value: string) {
  fireEvent.change(screen.getByLabelText(`第 ${row} 行变量名`), { target: { value: key } });
  fireEvent.change(screen.getByLabelText(`第 ${row} 行值`), { target: { value } });
}

it("完整校验后才提交并聚焦第一处错误", async () => {
  const { onSave } = setup(undefined, ["EXISTING"]);
  fill(1, "existing", "a"); fill(2, "bad-key", "b"); fill(3, "", "c");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  expect(onSave).not.toHaveBeenCalled();
  expect(screen.getByText("变量名已存在。")).toBeTruthy();
  expect(screen.getByLabelText("第 1 行变量名")).toBe(document.activeElement);
  expect(screen.getByText("请输入变量名。")).toBeTruthy();
});

it("双列表单有容器宿主，新增行后聚焦新变量名", async () => {
  setup();
  const firstKey = screen.getByLabelText("第 1 行变量名");
  const grid = firstKey.closest('[data-slot="page-form-grid"]');
  expect(grid?.classList.contains("@xl:grid-cols-2")).toBe(true);
  expect(grid?.parentElement?.classList.contains("@container")).toBe(true);
  await userEvent.click(screen.getByRole("button", { name: "添加一行" }));
  await waitFor(() => expect(screen.getByLabelText("第 4 行变量名")).toBe(document.activeElement));
  expect(screen.getByLabelText("第 1 行变量名")).toBe(firstKey);
});

it("删除其他行时保留对应值和敏感显示状态", async () => {
  setup(); fill(2, "token", "secret");
  await userEvent.click(screen.getByRole("button", { name: "显示第 2 行的值" }));
  await userEvent.click(screen.getByRole("button", { name: "删除第 1 行" }));
  expect((screen.getByLabelText("第 1 行值") as HTMLInputElement).value).toBe("secret");
  expect(screen.getByRole("button", { name: "隐藏第 1 行的值" })).toBeTruthy();
});

it("部分成功只重试剩余行，且失败不发送成功通知", async () => {
  const saved: EnvironmentVariable = { key: "FIRST", binding: { kind: "literal" }, secret: true, configured: true, revision: 1, resolution: { status: "resolved", secret: true, missingKeys: [] } };
  const onSave = vi.fn().mockRejectedValueOnce(new EnvironmentVariableSaveError([saved], [saved], new Error("secret"))).mockResolvedValueOnce(undefined);
  const { notify, onClose } = setup(onSave);
  fill(1, "first", "secret-one"); fill(2, "second", "secret-two");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByText(/部分变量已保存：FIRST/);
  expect(notify.success).not.toHaveBeenCalled();
  expect(document.body.textContent).not.toContain("secret-one");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
  expect(onSave.mock.calls[1][0].map((draft: { key: string }) => draft.key)).toEqual(["SECOND"]);
});

it("完全失败时保留输入，重试不泄露原始异常", async () => {
  const onSave = vi.fn().mockRejectedValueOnce(new Error("secret-exception")).mockResolvedValueOnce(undefined);
  const { notify, onClose } = setup(onSave);
  fill(1, "token", " secret value ");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByRole("alert");
  expect(document.body.textContent).not.toContain("secret-exception");
  expect((screen.getByLabelText("第 1 行值") as HTMLInputElement).value).toBe(" secret value ");
  expect(notify.success).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
  expect(onSave.mock.calls[1][0][0].binding.value).toBe(" secret value ");
});

it("等待保存时禁止关闭和修改", async () => {
  let resolve!: () => void;
  const onSave = vi.fn(() => new Promise<void>((done) => { resolve = done; }));
  const { onClose } = setup(onSave);
  fill(1, "name", "value");
  await userEvent.type(screen.getByLabelText("第 1 行值"), "{Enter}");
  await waitFor(() => expect(onSave).toHaveBeenCalledOnce());
  expect((screen.getByLabelText("第 1 行值") as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.keyDown(document, { key: "Escape" });
  expect(onClose).not.toHaveBeenCalled();
  resolve();
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
});

it("输入法确认不会提前保存，普通回车仍可提交", async () => {
  const { onSave } = setup();
  fill(1, "REGION", "上海");
  const input = screen.getByLabelText("第 1 行值");
  await userEvent.click(input);
  fireEvent.compositionStart(input);
  await act(async () => {
    fireEvent.keyDown(input, { key: "Enter", code: "Enter", isComposing: true, keyCode: 13 });
    fireEvent.keyDown(input, { key: "Enter", code: "Enter", isComposing: false, keyCode: 229 });
  });
  expect(onSave).not.toHaveBeenCalled();
  fireEvent.compositionEnd(input, { data: "上海" });
  await userEvent.keyboard("{Enter}");
  await waitFor(() => expect(onSave).toHaveBeenCalledOnce());
});

it("值缺失时聚焦对应行且不写入，补齐后忽略全空行", async () => {
  const { onSave } = setup();
  fill(1, "NAME", "");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByText("请输入值。");
  expect(document.activeElement).toBe(screen.getByLabelText("第 1 行值"));
  expect(onSave).not.toHaveBeenCalled();
  fill(1, "NAME", "value");
  await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(onSave).toHaveBeenCalledOnce());
  expect(onSave.mock.calls[0][0]).toHaveLength(1);
});

it("取消关闭弹窗且不保存", async () => {
  const { onSave, onClose } = setup();
  fill(1, "name", "value");
  await userEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(onClose).toHaveBeenCalledOnce();
  expect(onSave).not.toHaveBeenCalled();
});
