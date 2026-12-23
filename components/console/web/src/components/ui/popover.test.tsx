// @vitest-environment jsdom
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { OverlayLayerProvider, type OverlayLayer } from "./overlay-layer-context";
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "./popover";

afterEach(cleanup);

function AnchoredPopover({ redirectOnClose = false }: { redirectOnClose?: boolean }) {
  const [open, setOpen] = useState(false);
  const fallback = useRef<HTMLButtonElement>(null);
  const outside = useRef<HTMLInputElement>(null);
  return <><Popover open={open} onOpenChange={setOpen}>
    <PopoverAnchor asChild><div><button ref={fallback} onClick={() => setOpen(true)}>打开确认</button></div></PopoverAnchor>
    <PopoverContent aria-label="确认" fallbackFocusRef={fallback} onCloseAutoFocus={event => {
      if (redirectOnClose) { event.preventDefault(); outside.current?.focus(); }
    }}><button onClick={() => setOpen(false)}>取消</button></PopoverContent>
  </Popover><input ref={outside} aria-label="外部输入" /></>;
}

describe("Popover 浮层合同", () => {
  it("无 Trigger 时取消和 Escape 回焦，外部点击保留外部焦点", async () => {
    const user = userEvent.setup();
    render(<AnchoredPopover />);
    const trigger = screen.getByRole("button", { name: "打开确认" });
    await user.click(trigger);
    await user.click(within(screen.getByRole("dialog", { name: "确认" })).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    await user.click(trigger);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    await user.click(trigger);
    const outside = screen.getByRole("textbox", { name: "外部输入" });
    await user.click(outside);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(outside);
  });
  it("调用方阻止默认回焦时保留其选中的焦点", async () => {
    const user = userEvent.setup();
    render(<AnchoredPopover redirectOnClose />);
    await user.click(screen.getByRole("button", { name: "打开确认" }));
    await user.click(within(screen.getByRole("dialog", { name: "确认" })).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "外部输入" })));
  });
  it("原有 Trigger 在 Escape 后继续恢复焦点", async () => {
    const user = userEvent.setup();
    render(<Popover><PopoverTrigger>打开</PopoverTrigger><PopoverContent aria-label="面板"><button>操作</button></PopoverContent></Popover>);
    const trigger = screen.getByRole("button", { name: "打开" });
    await user.click(trigger);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(trigger));
  });
  it("候选内容可挂入所属容器，container 不透传给 DOM", () => {
    const container = document.createElement("div"); document.body.appendChild(container);
    try {
      render(<Popover open><PopoverTrigger>打开</PopoverTrigger><PopoverContent container={container} aria-label="归属当前弹窗">可选仓库</PopoverContent></Popover>);
      const content = screen.getByRole("dialog", { name: "归属当前弹窗" });
      expect(container.contains(content)).toBe(true);
      expect(content.hasAttribute("container")).toBe(false);
    } finally { cleanup(); container.remove(); }
  });
  it.each([ ["default", "z-[120]"], ["nested", "z-[140]"] ] as const)("跟随 %s 容器层级", (layer: OverlayLayer, expected) => {
    render(<OverlayLayerProvider layer={layer}><Popover open><PopoverTrigger>打开</PopoverTrigger><PopoverContent aria-label="仓库选项">可选仓库</PopoverContent></Popover></OverlayLayerProvider>);
    expect(screen.getByRole("dialog", { name: "仓库选项" }).className).toContain(expected);
  });
});
