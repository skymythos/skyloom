// @vitest-environment jsdom

import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { buttonVariants } from "./button";
import { Dialog } from "./dialog";
import { Drawer, DrawerContent, DrawerTitle } from "./drawer";
import { Toaster, toast } from "./sonner";
import { ignoreToastInteraction, isToastInteraction } from "./toast-interaction";

// sonner 在 dismiss 后会排队 rAF 与 setTimeout（含 200ms 卸载延迟）；须在 cleanup 前耗尽，避免 jsdom 销毁后仍访问 window。
const SONNER_UNMOUNT_MS = 200;

// jsdom 不加载 Tailwind；只补上本测试依赖的那条 utility，让 userEvent 的 pointer-events 检查生效。
beforeAll(() => {
  const style = document.createElement("style");
  style.textContent = ".pointer-events-auto { pointer-events: auto; }";
  document.head.append(style);
});

async function drainSonnerAfterDismiss() {
  await act(async () => {
    toast.dismiss();
    await new Promise<void>((resolve) => {
      requestAnimationFrame(() => {
        requestAnimationFrame(() => resolve());
      });
    });
    await new Promise<void>((resolve) => {
      setTimeout(resolve, SONNER_UNMOUNT_MS + 50);
    });
  });
}

afterEach(async () => {
  await drainSonnerAfterDismiss();
  cleanup();
});

function showToast(onCopy: () => void) {
  act(() => {
    toast.error("保存失败", {
      duration: Infinity,
      action: { label: "复制错误编号", onClick: onCopy },
    });
  });
}

function DialogFixture({ onClose }: { onClose: () => void }) {
  const [open, setOpen] = useState(true);
  return <>
    <Dialog open={open} title="编辑流程" onClose={() => { onClose(); setOpen(false); }}><input aria-label="名称" /></Dialog>
    <Toaster />
  </>;
}

function DrawerFixture({ onDirtyClose }: { onDirtyClose: () => void }) {
  const [open, setOpen] = useState(true);
  return <>
    <Drawer open={open} onOpenChange={setOpen}>
      <DrawerContent onPointerDownOutside={(event) => { event.preventDefault(); onDirtyClose(); }}>
        <DrawerTitle>详情</DrawerTitle>
      </DrawerContent>
    </Drawer>
    <button type="button">页面按钮</button>
    <Toaster />
  </>;
}

describe("模态浮层与 toast", () => {
  it("Dialog 打开时可以点击 toast 的操作和关闭按钮，Dialog 保持打开", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    const onCopy = vi.fn();
    render(<DialogFixture onClose={onClose} />);
    showToast(onCopy);
    await screen.findByText("保存失败");
    expect(document.body.style.pointerEvents).toBe("none");

    await user.click(screen.getByRole("button", { name: "复制错误编号" }));
    expect(onCopy).toHaveBeenCalledTimes(1);
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog", { name: "编辑流程" })).toBeTruthy();

    showToast(onCopy);
    await user.click((await screen.findAllByRole("button", { name: "关闭提示" }))[0]);
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog", { name: "编辑流程" })).toBeTruthy();
  });

  it("Drawer 打开时点击 toast 不关闭抽屉，也不触发调用方的外部点击处理", async () => {
    const user = userEvent.setup();
    const onDirtyClose = vi.fn();
    const onCopy = vi.fn();
    render(<DrawerFixture onDirtyClose={onDirtyClose} />);
    showToast(onCopy);
    await user.click(await screen.findByRole("button", { name: "复制错误编号" }));
    expect(onCopy).toHaveBeenCalledTimes(1);
    expect(onDirtyClose).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog", { name: "详情" })).toBeTruthy();
  });

  it("Toaster 用 pointer-events-auto 恢复点击，关闭按钮复用 ghost 图标按钮", async () => {
    render(<Toaster />);
    act(() => { toast.success("已保存", { duration: Infinity }); });
    const item = (await screen.findByText("已保存")).closest("[data-sonner-toast]")!;
    expect(item.closest("[data-sonner-toaster]")!.className).toContain("pointer-events-auto");
    const close = screen.getByRole("button", { name: "关闭提示" });
    for (const token of buttonVariants({ variant: "ghost", size: "icon" }).split(" ").filter((token) => !/^(size|min-h)-/.test(token))) {
      expect(close.className.split(" ")).toContain(token);
    }
    expect(close.className).toContain("size-6");
  });
});

describe("ignoreToastInteraction", () => {
  it("只拦截 toast 内的事件，其他事件交给调用方", () => {
    const toastNode = document.createElement("li");
    toastNode.setAttribute("data-sonner-toast", "");
    const inner = document.createElement("button");
    toastNode.append(inner);
    const outside = document.createElement("button");
    const handler = vi.fn();
    const wrapped = ignoreToastInteraction(handler);

    const fromToast = { target: inner, preventDefault: vi.fn() };
    wrapped(fromToast);
    expect(fromToast.preventDefault).toHaveBeenCalled();
    expect(handler).not.toHaveBeenCalled();

    const original = new Event("pointerdown");
    Object.defineProperty(original, "target", { value: inner });
    expect(isToastInteraction({ target: null, detail: { originalEvent: original }, preventDefault: vi.fn() })).toBe(true);

    const fromPage = { target: outside, preventDefault: vi.fn() };
    wrapped(fromPage);
    expect(fromPage.preventDefault).not.toHaveBeenCalled();
    expect(handler).toHaveBeenCalledWith(fromPage);
    expect(() => ignoreToastInteraction()(fromPage)).not.toThrow();
  });
});
