// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { Dialog } from "./dialog";
import { Drawer, DrawerContent, DrawerDescription, DrawerTitle } from "./drawer";
import { Popover, SelectionPopover, SelectionPopoverContent, PopoverContent, PopoverTrigger } from "./popover";
import { ComboboxControl } from "./combobox";
import { EditableCombobox } from "./editable-combobox";
import { MultiSelect } from "./multi-select";
import { SelectControl } from "./select";

afterEach(cleanup);

it.each(["default", "nested"] as const)("%s Dialog 允许调用方响应 Escape 并保留弹窗", async layer => {
  const close = vi.fn();
  const onEscape = vi.fn();
  render(<Dialog open title="授权视图" layer={layer} onClose={close} onEscape={onEscape}>
    <button>退出全屏</button>
  </Dialog>);

  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "退出全屏" }));
  await user.keyboard("{Escape}");

  expect(onEscape).toHaveBeenCalledTimes(1);
  expect(close).not.toHaveBeenCalled();
});

it("非选择信息面板保留非模态默认值，父 Dialog 操作仍可访问", async () => {
  const parentAction = vi.fn();
  render(<Dialog open title="完整流程" onClose={() => {}}>
    <button onClick={parentAction}>结束流程配置</button>
    <Popover><PopoverTrigger>节点详情</PopoverTrigger><PopoverContent aria-label="节点信息">执行结果</PopoverContent></Popover>
  </Dialog>);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "节点详情" }));
  expect(screen.getByRole("dialog", { name: "节点信息" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "结束流程配置" }));
  expect(parentAction).toHaveBeenCalledTimes(1);
});

it.each(["select", "combobox", "editable", "multi"] as const)("Drawer 中的标准 %s 允许滚轮，关闭候选保留父层", async kind => {
  const close = vi.fn();
  function Field() {
    const [value, setValue] = useState(""); const [values, setValues] = useState<string[]>([]);
    const options = Array.from({ length: 60 }, (_, index) => ({ value: `resource-${index}`, label: `资源 ${index}` }));
    if (kind === "multi") return <MultiSelect label="资源" placeholder="选择资源" searchable options={options} value={values} onValueChange={setValues} />;
    if (kind === "editable") return <EditableCombobox ariaLabel="资源" placeholder="搜索资源" emptyText="无资源" options={options} value={value} onChange={setValue} />;
    if (kind === "combobox") return <ComboboxControl ariaLabel="资源" placeholder="选择资源" searchPlaceholder="搜索资源" emptyText="无资源" options={options} value={value} onChange={setValue} />;
    return <SelectControl ariaLabel="资源" placeholder="选择资源" options={options} value={value} onChange={setValue} />;
  }
  render(<Drawer open onOpenChange={next => { if (!next) close(); }}><DrawerContent><DrawerTitle>资源配置</DrawerTitle><DrawerDescription>选择资源</DrawerDescription><Field /></DrawerContent></Drawer>);
  const user = userEvent.setup(); const trigger = screen.getByRole(kind === "multi" ? "button" : "combobox", { name: "资源" });
  await user.click(trigger);
  if (kind !== "select") {
    await user.keyboard("资源");
    const input = screen.getByRole(kind === "multi" ? "textbox" : "combobox", { name: kind === "editable" ? "资源" : "搜索资源" });
    expect((input as HTMLInputElement).value).toBe("资源"); expect(document.activeElement).toBe(input);
  }
  const list = kind === "select" ? document.querySelector('[data-slot="select-viewport"]')! : screen.getByRole(kind === "multi" ? "group" : "listbox", kind === "multi" ? { name: "资源" } : undefined);
  Object.defineProperties(list, { clientHeight: { value: 200 }, scrollHeight: { value: 1600 } });
  (list as HTMLElement).style.overflowY = "auto";
  const wheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  screen.getAllByRole(kind === "multi" ? "checkbox" : "option")[0].dispatchEvent(wheel); expect(wheel.defaultPrevented).toBe(false);
  await user.keyboard("{Escape}"); await waitFor(() => expect(document.activeElement).toBe(trigger)); expect(close).not.toHaveBeenCalled();
});

it.each(["dialog", "drawer", "nested"] as const)("%s 内的领域选择面板继承模态滚动锁，首次输入和逐层 Escape 正常", async surface => {
  const close = vi.fn();
  function Panel() {
    return <SelectionPopover><PopoverTrigger>选择能力</PopoverTrigger><SelectionPopoverContent aria-label="能力候选">
      <input aria-label="搜索能力" />
      <div role="group" aria-label="候选能力">{Array.from({ length: 40 }, (_, i) => <button key={i}>能力 {i}</button>)}</div>
    </SelectionPopoverContent></SelectionPopover>;
  }
  function Host() {
    const [open, setOpen] = useState(true);
    const onClose = () => { close(); setOpen(false); };
    const dialog = <Dialog open={open} title="能力配置" layer={surface === "nested" ? "nested" : "default"} onClose={onClose}><Panel /></Dialog>;
    return surface === "dialog" ? dialog : <Drawer open={surface === "nested" || open} onOpenChange={next => { if (!next) onClose(); }}><DrawerContent><DrawerTitle>能力抽屉</DrawerTitle><DrawerDescription>配置工具</DrawerDescription>{surface === "nested" ? dialog : <Panel />}</DrawerContent></Drawer>;
  }
  render(<Host />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "选择能力" });
  await user.click(trigger);
  const search = screen.getByRole("textbox", { name: "搜索能力" });
  await waitFor(() => expect(document.activeElement).toBe(search));
  await user.keyboard("skill"); expect((search as HTMLInputElement).value).toBe("skill");
  const list = screen.getByRole("group", { name: "候选能力" });
  Object.defineProperties(list, { clientHeight: { value: 200 }, scrollHeight: { value: 1200 } });
  list.style.overflowY = "auto";
  const wheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  screen.getByRole("button", { name: "能力 0" }).dispatchEvent(wheel);
  expect(wheel.defaultPrevented).toBe(false);
  const background = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  document.body.dispatchEvent(background); expect(background.defaultPrevented).toBe(true);
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(screen.queryByRole("group", { name: "候选能力" })).toBeNull();
  expect(close).not.toHaveBeenCalled();
  await user.keyboard("{Escape}"); expect(close).toHaveBeenCalledTimes(1);
});

it("指定容器内的子 Popover 消费 Escape，同时保留调用方阻止关闭的能力", async () => {
  const close = vi.fn();
  function Host() {
    const [container, setContainer] = useState<HTMLDivElement | null>(null);
    const [preventClose, setPreventClose] = useState(true);
    return <Dialog open layer="nested" title="嵌套配置" onClose={close}><div ref={setContainer}>
      <Popover><PopoverTrigger>打开候选</PopoverTrigger><PopoverContent container={container} aria-label="内部候选" onEscapeKeyDown={event => { if (preventClose) event.preventDefault(); }}>
        <button onClick={() => setPreventClose(false)}>允许关闭</button>
      </PopoverContent></Popover>
    </div></Dialog>;
  }
  render(<Host />); const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "打开候选" });
  await user.click(trigger); await user.keyboard("{Escape}");
  expect(screen.getByRole("dialog", { name: "内部候选" })).toBeTruthy(); expect(close).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "允许关闭" })); await user.keyboard("{Escape}");
  expect(screen.queryByRole("dialog", { name: "内部候选" })).toBeNull(); expect(close).not.toHaveBeenCalled();
  await waitFor(() => expect(document.activeElement).toBe(trigger));
});

it("PopoverContent 支持 frameless 以消除复合多卡片外层容器边框和阴影", () => {
  render(<>
    <Popover open><PopoverTrigger>默认</PopoverTrigger><PopoverContent aria-label="默认浮层">内容</PopoverContent></Popover>
    <Popover open><PopoverTrigger>无框</PopoverTrigger><PopoverContent frameless aria-label="无框复合浮层">内容</PopoverContent></Popover>
  </>);
  const defaultDialog = screen.getByRole("dialog", { name: "默认浮层" });
  const framelessDialog = screen.getByRole("dialog", { name: "无框复合浮层" });
  expect(defaultDialog.className).toContain("bg-surface-overlay");
  expect(defaultDialog.className).toContain("shadow-popover");
  expect(defaultDialog.className).toContain("border-border-overlay");
  expect(framelessDialog.className).not.toContain("bg-surface-overlay");
  expect(framelessDialog.className).not.toContain("shadow-popover");
  expect(framelessDialog.className).not.toContain("border-border-overlay");
});

it("SelectControl 下拉浮层受可用宽度与最大宽度约束，超长无空格文本也可换行并正常选中", async () => {
  const longLabel = "A".repeat(300);
  const longDescription = "B".repeat(220);
  function Host() {
    const [value, setValue] = useState("");
    return (
      <SelectControl
        ariaLabel="超长选项测试"
        placeholder="请选择"
        value={value}
        onChange={setValue}
        options={[
          { value: "long", label: longLabel, description: longDescription },
          { value: "short", label: "短选项" },
        ]}
      />
    );
  }
  render(<Host />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("combobox", { name: "超长选项测试" });
  await user.click(trigger);
  const content = document.querySelector('[data-slot="select-content"]');
  expect(content).toBeTruthy();
  expect(content?.className).toContain("max-w-[min(var(--radix-select-content-available-width),max(36rem,var(--radix-select-trigger-width)))]");
  const option = screen.getByRole("option", { name: new RegExp(longLabel) });
  await user.click(option);
  expect(trigger.textContent).toContain(longLabel);
});

it("条件挂载的 Dialog 在 Escape 同步卸载后仍能恢复焦点到原触发按钮", async () => {
  function Host() {
    const [open, setOpen] = useState(false);
    return (
      <>
        <button type="button" onClick={() => setOpen(true)}>打开条件弹窗</button>
        {open && <Dialog open title="条件挂载弹窗" onClose={() => setOpen(false)}>内容</Dialog>}
      </>
    );
  }
  render(<Host />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "打开条件弹窗" });
  await user.click(trigger);
  await screen.findByRole("dialog", { name: "条件挂载弹窗" });
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(trigger));
});
