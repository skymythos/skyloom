// @vitest-environment jsdom

import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Drawer, DrawerClose, DrawerContent, DrawerTitle } from "./drawer";
import { OverlayLayerProvider, useModalOverlay, useOverlayLayer } from "./overlay-layer-context";

afterEach(cleanup);

function OverlayContextProbe() {
  return <output data-testid="overlay-context">{`${useOverlayLayer()}:${useModalOverlay()}`}</output>;
}

describe("Drawer", () => {
  it("在 Drawer 中标记模态层，同时保留祖先 layer 和模态状态", () => {
    const { unmount } = render(<Drawer><OverlayContextProbe /></Drawer>);
    expect(screen.getByTestId("overlay-context").textContent).toBe("default:true");
    unmount();

    render(<OverlayLayerProvider layer="nested" modal><Drawer modal={false}><OverlayContextProbe /></Drawer></OverlayLayerProvider>);
    expect(screen.getByTestId("overlay-context").textContent).toBe("nested:true");
  });

  it("允许非模态 Drawer 保持页面级交互", () => {
    render(<Drawer modal={false}><OverlayContextProbe /></Drawer>);
    expect(screen.getByTestId("overlay-context").textContent).toBe("default:false");
  });

  it("原入口随筛选结果移除时归还到仍可用的工具栏", async () => {
    const user = userEvent.setup();
    function Fixture() {
      const [open, setOpen] = useState(false);
      const [visible, setVisible] = useState(true);
      const fallback = useRef<HTMLButtonElement>(null);
      return (
        <>
          <button ref={fallback}>目录工具栏</button>
          {visible && <button onClick={() => setOpen(true)}>编辑结果</button>}
          <Drawer open={open} onOpenChange={setOpen}>
            <DrawerContent fallbackFocusRef={fallback}>
              <DrawerTitle>结果编辑</DrawerTitle>
              <button onClick={() => setVisible(false)}>移除原入口</button>
              <DrawerClose>关闭</DrawerClose>
            </DrawerContent>
          </Drawer>
        </>
      );
    }
    render(<Fixture />);
    await user.click(screen.getByRole("button", { name: "编辑结果" }));
    await user.click(screen.getByRole("button", { name: "移除原入口" }));
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByRole("button", { name: "目录工具栏" }),
      ),
    );
  });
  it("关闭无 DrawerTrigger 的受控抽屉后归还入口焦点，Escape 不传播到页面快捷键", async () => {
    const user = userEvent.setup();
    const onPageEscape = vi.fn();
    function Fixture() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button onClick={() => setOpen(true)}>打开详情</button>
          <Drawer open={open} onOpenChange={setOpen}>
            <DrawerContent>
              <DrawerTitle>详情</DrawerTitle>
              <DrawerClose>关闭</DrawerClose>
            </DrawerContent>
          </Drawer>
        </>
      );
    }
    render(<Fixture />);
    const trigger = screen.getByRole("button", { name: "打开详情" });
    await user.click(trigger);
    document.addEventListener("keydown", onPageEscape);
    try {
      await user.keyboard("{Escape}");
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      expect(onPageEscape).not.toHaveBeenCalled();
      await waitFor(() => expect(document.activeElement).toBe(trigger));
    } finally {
      document.removeEventListener("keydown", onPageEscape);
    }
  });

  it("保留调用方的关闭阻止和自定义回焦", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    const restored = vi.fn();
    render(
      <Drawer open onOpenChange={onOpenChange}>
        <DrawerContent
          onEscapeKeyDown={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            restored();
          }}
        >
          <DrawerTitle>保存中</DrawerTitle>
          <DrawerClose>关闭</DrawerClose>
        </DrawerContent>
      </Drawer>,
    );
    await user.keyboard("{Escape}");
    expect(onOpenChange).not.toHaveBeenCalled();
    cleanup();
    await waitFor(() => expect(restored).toHaveBeenCalledTimes(1));
  });

  it("uses Radix focus, Escape, and desktop containment contracts", () => {
    const onOpenChange = vi.fn();
    render(
      <Drawer open onOpenChange={onOpenChange}>
        <DrawerContent>
          <DrawerTitle>Task Context</DrawerTitle>
          <DrawerClose>关闭</DrawerClose>
        </DrawerContent>
      </Drawer>,
    );

    const drawer = screen.getByRole("dialog", { name: "Task Context" });
    expect(drawer.getAttribute("data-slot")).toBe("drawer-content");
    expect(drawer.className).toContain("w-[min(38rem,92vw)]");
    expect(document.querySelector('[data-slot="drawer-overlay"]')).toBeTruthy();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });
});
