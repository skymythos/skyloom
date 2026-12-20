/** @vitest-environment jsdom */
import { useLayoutEffect, useRef, useState } from "react";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { Button } from "./button";
import { Dialog } from "./dialog";
import { Input } from "./input";
import { SelectControl } from "./select";

afterEach(cleanup);

it("深链直接打开 Dialog 时，关闭回到调用方的可聚焦兜底，而不是 body", async () => {
  function Harness() {
    const [open, setOpen] = useState(true);
    const fallback = useRef<HTMLDivElement>(null);
    return <><div ref={fallback} tabIndex={-1}>连接列表</div><Dialog open={open} title="直接打开连接" fallbackFocusRef={fallback} onClose={() => setOpen(false)}><Input aria-label="连接设置" /></Dialog></>;
  }
  render(<Harness />);
  const user = userEvent.setup();
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "连接设置" })));
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByText("连接列表")));
});

function NestedDialogs({ onParentClose, onChildClose }: { onParentClose: () => void; onChildClose: () => void }) {
  const [child, setChild] = useState(false);
  const closeChild = () => { onChildClose(); setChild(false); };
  return <Dialog layer="nested" open title="资源设置" onClose={onParentClose}>
    <Input aria-label="资源名称" />
    <Button onClick={() => setChild(true)}>打开确认</Button>
    {child && <Dialog layer="nested" open title="关联确认" onClose={closeChild} footer={<Button onClick={() => setChild(false)}>完成</Button>}>
      <Input aria-label="确认名称" />
      <SelectControl ariaLabel="确认选项" placeholder="选择确认选项" value="" onChange={() => undefined} options={[{ value: "keep", label: "保留" }]} />
    </Dialog>}
  </Dialog>;
}

it("内层卸载后再次打开，Escape 只关闭内层并恢复原触发焦点", async () => {
  const user = userEvent.setup();
  const onParentClose = vi.fn(), onChildClose = vi.fn();
  render(<NestedDialogs onParentClose={onParentClose} onChildClose={onChildClose} />);
  const trigger = screen.getByRole("button", { name: "打开确认" });
  await user.click(trigger);
  await user.click(within(screen.getByRole("dialog", { name: "关联确认" })).getByRole("button", { name: "完成" }));
  for (const count of [1, 2]) {
    await user.click(trigger);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("确认名称")));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "关联确认" })).toBeNull());
    expect(screen.getByRole("dialog", { name: "资源设置" })).toBeTruthy();
    expect(onParentClose).not.toHaveBeenCalled();
    expect(onChildClose).toHaveBeenCalledTimes(count);
    expect(document.activeElement).toBe(trigger);
  }
});

function EscapeOnMount() {
  const input = useRef<HTMLInputElement>(null);
  useLayoutEffect(() => { if (input.current) { input.current.focus(); fireEvent.keyDown(input.current, { key: "Escape" }); } }, []);
  return <Input ref={input} aria-label="挂载时确认" />;
}

it.each([false, true])("新 Portal 尚未注册 Radix layer 时，子层响应 Escape（自定义操作 %s）", async handleEscape => {
  const user = userEvent.setup();
  const onParentClose = vi.fn(), onChildClose = vi.fn(), onChildEscape = vi.fn();
  function Harness() {
    const [child, setChild] = useState(false);
    return <Dialog layer="nested" open title="父层设置" onClose={onParentClose}>
      <Button onClick={() => setChild(true)}>开始关联</Button>
      {child && <Dialog layer="nested" open title="新建确认" onEscape={handleEscape ? onChildEscape : undefined}
        onClose={() => { onChildClose(); setChild(false); }}><EscapeOnMount /></Dialog>}
    </Dialog>;
  }
  render(<Harness />);
  await user.click(screen.getByRole("button", { name: "开始关联" }));
  await waitFor(() => expect(handleEscape ? onChildEscape : onChildClose).toHaveBeenCalledTimes(1));
  expect(handleEscape ? onChildClose : onChildEscape).not.toHaveBeenCalled();
  expect(onParentClose).not.toHaveBeenCalled();
  expect(screen.getByText("父层设置").closest('[role="dialog"]')?.getAttribute("data-state")).toBe("open");
  expect(Boolean(screen.queryByRole("dialog", { name: "新建确认" }))).toBe(handleEscape);
});

it("控件变为禁用后焦点回到 body，Escape 仍关闭当前 Dialog", () => {
  const onClose = vi.fn();
  render(<Dialog layer="nested" open title="编辑仓库" onClose={onClose}><Button disabled>正在解析</Button></Dialog>);
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
  fireEvent.keyDown(document.body, { key: "Escape" });
  expect(onClose).toHaveBeenCalledTimes(1);
});

it("内层原语处理的 Escape 不再关闭任何父 Dialog", async () => {
  const user = userEvent.setup();
  const onParentClose = vi.fn(), onChildClose = vi.fn();
  render(<NestedDialogs onParentClose={onParentClose} onChildClose={onChildClose} />);
  await user.click(screen.getByRole("button", { name: "打开确认" }));
  await user.click(screen.getByRole("combobox", { name: "确认选项" }));
  await screen.findByRole("listbox");
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(screen.getByRole("dialog", { name: "关联确认" })).toBeTruthy();
  expect(onParentClose).not.toHaveBeenCalled();
  expect(onChildClose).not.toHaveBeenCalled();
});

it("headerLeading、titleAside 与 description 保持弹窗可访问名称等于 title", () => {
  render(
    <Dialog
      open
      title="飞书"
      headerLeading={<span data-testid="leading">icon</span>}
      titleAside={<span>已连接</span>}
      description="此用户授权的企业文档"
      footer={<Button>关闭</Button>}
      onClose={() => undefined}
    >
      <div>正文</div>
    </Dialog>,
  );
  const dialog = screen.getByRole("dialog", { name: "飞书" });
  expect(within(dialog).getByTestId("leading")).toBeTruthy();
  expect(within(dialog).getByText("已连接")).toBeTruthy();
  expect(within(dialog).getByText("此用户授权的企业文档")).toBeTruthy();
});
