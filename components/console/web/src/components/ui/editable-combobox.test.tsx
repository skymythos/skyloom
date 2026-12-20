// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { Dialog } from "./dialog";
import { Drawer, DrawerContent, DrawerDescription, DrawerTitle } from "./drawer";
import { EditableCombobox } from "./editable-combobox";

afterEach(cleanup);
const options = [{ value: "https://git.test/org/frontend.git", label: "org/frontend" }, { value: "https://git.test/org/backend.git", label: "org/backend" }];
function Controlled({ onCommit = vi.fn(), disabled = false, choices = options }: { onCommit?: (value: string) => void; disabled?: boolean; choices?: typeof options }) {
  const [value, setValue] = useState("");
  return <EditableCombobox ariaLabel="仓库" value={value} placeholder="搜索或输入URL" options={choices} emptyText="无匹配" onChange={setValue} onCommit={onCommit} disabled={disabled} />;
}
it.each(["dialog", "drawer", "nested"] as const)("%s 中长候选属于当前模态范围，滚轮可用且搜索输入保持焦点", async surface => {
  const close = vi.fn();
  const field = <Controlled choices={Array.from({ length: 40 }, (_, i) => ({ value: `https://git.test/org/repo-${i}.git`, label: `org/repo-${i}` }))} />;
  const dialog = <Dialog open title="仓库配置" layer={surface === "nested" ? "nested" : "default"} onClose={close}>{field}</Dialog>;
  render(surface === "dialog" ? dialog : <Drawer open onOpenChange={nextOpen => { if (!nextOpen) close(); }}><DrawerContent><DrawerTitle>代码抽屉</DrawerTitle><DrawerDescription>选择仓库</DrawerDescription>{surface === "nested" ? dialog : field}</DrawerContent></Drawer>);
  const user = userEvent.setup(); const input = screen.getByRole("combobox", { name: "仓库" });
  await user.click(input); await user.keyboard("org");
  const list = screen.getByRole("listbox", { name: "仓库" });
  Object.defineProperties(list, { clientHeight: { value: 200 }, scrollHeight: { value: 1200 } });
  list.style.overflowY = "auto";
  const wheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  screen.getAllByRole("option")[0].dispatchEvent(wheel);
  expect(wheel.defaultPrevented).toBe(false);
  expect(input.closest('[data-slot="dialog-content"], [data-slot="drawer-content"]')?.contains(list)).toBe(true);
  expect(document.activeElement).toBe(input);
  const backgroundWheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  document.body.dispatchEvent(backgroundWheel); expect(backgroundWheel.defaultPrevented).toBe(true);
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
  expect(close).not.toHaveBeenCalled();
  expect(input.closest('[data-slot="dialog-content"], [data-slot="drawer-content"]')?.isConnected).toBe(true);
  expect(document.activeElement).toBe(input);
  await user.keyboard("{Escape}"); expect(close).toHaveBeenCalledTimes(1);
});
it("只有一个可输入字段，搜索后鼠标选择回填真实URL并保留焦点", async () => {
  const user = userEvent.setup(); render(<Controlled />);
  const input = screen.getByRole("combobox", { name: "仓库" });
  await user.click(input); await user.type(input, "front");
  expect(screen.getAllByRole("combobox")).toHaveLength(1);
  expect(screen.queryByRole("option", { name: /org\/backend/ })).toBeNull();
  await user.click(screen.getByRole("option", { name: /org\/frontend/ }));
  expect((input as HTMLInputElement).value).toBe(options[0].value);
  expect(document.activeElement).toBe(input);
  expect(screen.queryByRole("listbox")).toBeNull();
});
it("完整URL可直接提交，保留原文且不需要模式切换", async () => {
  const user = userEvent.setup(); const onCommit = vi.fn(); render(<Controlled onCommit={onCommit} />);
  const input = screen.getByRole("combobox", { name: "仓库" });
  await user.type(input, "git@git.test:org/custom.git");
  expect(document.activeElement).toBe(input);
  expect((input as HTMLInputElement).value).toBe("git@git.test:org/custom.git");
  expect(screen.getByText("无匹配")).toBeTruthy();
  await user.keyboard("{Enter}");
  expect(onCommit).toHaveBeenLastCalledWith("git@git.test:org/custom.git");
  expect((input as HTMLInputElement).value).toBe("git@git.test:org/custom.git");
});
it("支持键盘选择，禁用选项不可选", async () => {
  const user = userEvent.setup(); render(<Controlled />);
  const input = screen.getByRole("combobox", { name: "仓库" });
  await user.type(input, "back"); await user.keyboard("{ArrowDown}{Enter}");
  expect((input as HTMLInputElement).value).toBe(options[1].value);
  cleanup();
  const change = vi.fn(); render(<EditableCombobox ariaLabel="禁用" value="" placeholder="" emptyText="无匹配" options={[{ ...options[0], disabled: true }]} onChange={change} />);
  await user.click(screen.getByRole("combobox", { name: "禁用" }));
  expect(screen.getByRole("option").getAttribute("aria-disabled")).toBe("true");
  await user.click(screen.getByRole("option")); expect(change).not.toHaveBeenCalled();
});
it("Dialog中输入不丢焦点，Escape仅关选项并保留父弹窗", async () => {
  const user = userEvent.setup(); const close = vi.fn(); render(<Dialog open title="新会话" onClose={close}><Controlled /></Dialog>);
  const input = screen.getByRole("combobox", { name: "仓库" });
  await user.click(input); await user.type(input, "front");
  expect(document.activeElement).toBe(input);
  expect(screen.getByRole("listbox").closest('[data-slot="popover-content"]')).toBeTruthy();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
  expect(close).not.toHaveBeenCalled();
  expect(screen.getByRole("dialog", { name: "新会话" })).toBeTruthy();
});
it("禁用输入与字段错误使用真实输入ARIA合同", () => {
  render(<EditableCombobox ariaLabel="仓库" value="bad" placeholder="" emptyText="" options={[]} disabled invalid maxLength={200} describedBy="error" onChange={vi.fn()} />);
  const input = screen.getByRole("combobox", { name: "仓库" });
  expect(input.hasAttribute("disabled")).toBe(true);
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(input.getAttribute("aria-describedby")).toBe("error");
  expect(input.getAttribute("maxlength")).toBe("200");
});
