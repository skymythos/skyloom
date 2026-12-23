// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { ContextMenu, ContextMenuContent, ContextMenuGroup, ContextMenuItem, ContextMenuLabel, ContextMenuRadioGroup, ContextMenuRadioItem, ContextMenuSeparator, ContextMenuSub, ContextMenuSubContent, ContextMenuSubTrigger, ContextMenuTrigger } from "./context-menu";

afterEach(() => {
  cleanup();
  delete document.documentElement.dataset.theme;
});

it.each(["light", "dark"])("%s 主题下通过 Portal 渲染语义令牌并透传 ARIA、className 和 ref", async (theme) => {
  document.documentElement.dataset.theme = theme;
  const triggerRef = createRef<HTMLButtonElement>();
  const menuRef = createRef<HTMLDivElement>();
  const itemRef = createRef<HTMLDivElement>();
  const { container } = render(<ContextMenu><ContextMenuTrigger asChild ref={triggerRef}><button type="button">文件</button></ContextMenuTrigger><ContextMenuContent ref={menuRef} aria-label="文件操作" className="min-w-48"><ContextMenuItem ref={itemRef} variant="destructive">删除</ContextMenuItem></ContextMenuContent></ContextMenu>);
  const trigger = screen.getByRole("button", { name: "文件" });
  expect(triggerRef.current).toBe(trigger);
  fireEvent.contextMenu(trigger, { clientX: 20, clientY: 30 });
  const menu = await screen.findByRole("menu", { name: "文件操作" });
  expect(menuRef.current).toBe(menu);
  expect(itemRef.current).toBe(screen.getByRole("menuitem", { name: "删除" }));
  expect(container.contains(menu)).toBe(false);
  expect(document.body.contains(menu)).toBe(true);
  expect(menu.closest("html")?.dataset.theme).toBe(theme);
  expect(menu.getAttribute("data-slot")).toBe("context-menu-content");
  for (const token of ["bg-surface-raised", "text-foreground", "border-border", "shadow-popover", "min-w-48"]) expect(menu.classList.contains(token)).toBe(true);
  expect(itemRef.current?.classList.contains("text-destructive")).toBe(true);
});

it("右键打开后支持键盘跳过禁用项、选择回调及关闭回焦", async () => {
  const user = userEvent.setup();
  const onSelect = vi.fn();
  const onDisabledSelect = vi.fn();
  render(<ContextMenu><ContextMenuTrigger asChild><button type="button">文件</button></ContextMenuTrigger><ContextMenuContent aria-label="文件操作"><ContextMenuItem disabled onSelect={onDisabledSelect}>锁定</ContextMenuItem><ContextMenuItem onSelect={onSelect}>重命名</ContextMenuItem><ContextMenuItem>删除</ContextMenuItem></ContextMenuContent></ContextMenu>);
  const trigger = screen.getByRole("button", { name: "文件" });
  trigger.focus();
  fireEvent.contextMenu(trigger);
  await screen.findByRole("menu", { name: "文件操作" });
  expect(screen.getByRole("menuitem", { name: "锁定" }).getAttribute("aria-disabled")).toBe("true");
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "重命名" }));
  await user.keyboard("{ArrowDown}{Escape}");
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  expect(document.activeElement).toBe(trigger);
  fireEvent.contextMenu(trigger);
  await screen.findByRole("menu");
  await user.keyboard("{Home}{Enter}");
  expect(onSelect).toHaveBeenCalledOnce();
  expect(onDisabledSelect).not.toHaveBeenCalled();
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
});

it("保留分组、单选状态和子菜单的键盘合同", async () => {
  const user = userEvent.setup();
  const onValueChange = vi.fn();
  render(<ContextMenu><ContextMenuTrigger asChild><button type="button">视图</button></ContextMenuTrigger><ContextMenuContent aria-label="视图操作"><ContextMenuGroup><ContextMenuLabel>排序</ContextMenuLabel><ContextMenuRadioGroup value="name" onValueChange={onValueChange}><ContextMenuRadioItem value="name">名称</ContextMenuRadioItem><ContextMenuRadioItem value="modified">修改时间</ContextMenuRadioItem></ContextMenuRadioGroup></ContextMenuGroup><ContextMenuSeparator /><ContextMenuSub><ContextMenuSubTrigger>更多</ContextMenuSubTrigger><ContextMenuSubContent aria-label="更多操作"><ContextMenuItem>归档</ContextMenuItem></ContextMenuSubContent></ContextMenuSub></ContextMenuContent></ContextMenu>);
  const trigger = screen.getByRole("button", { name: "视图" });
  trigger.focus();
  fireEvent.contextMenu(trigger);
  await screen.findByRole("menu", { name: "视图操作" });
  expect(screen.getAllByRole("group")).toHaveLength(2);
  expect(screen.getByRole("separator")).toBeTruthy();
  expect(screen.getByRole("menuitemradio", { name: "名称" }).getAttribute("aria-checked")).toBe("true");
  await user.keyboard("{Home}{ArrowDown}{Enter}");
  expect(onValueChange).toHaveBeenCalledExactlyOnceWith("modified");
  fireEvent.contextMenu(trigger);
  await screen.findByRole("menu", { name: "视图操作" });
  await user.keyboard("{End}{ArrowRight}");
  const submenu = await screen.findByRole("menu", { name: "更多" });
  expect(submenu.getAttribute("data-slot")).toBe("context-menu-sub-content");
  expect(submenu.classList.contains("bg-surface-raised")).toBe(true);
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "归档" }));
  await user.keyboard("{ArrowLeft}");
  await waitFor(() => expect(screen.queryByRole("menu", { name: "更多" })).toBeNull());
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "更多" }));
});

it("禁用触发器保留原生子元素且不打开菜单", () => {
  const onOpenChange = vi.fn();
  const { container } = render(<ContextMenu onOpenChange={onOpenChange}><ContextMenuTrigger asChild disabled><button type="button">只读文件</button></ContextMenuTrigger><ContextMenuContent aria-label="文件操作"><ContextMenuItem>重命名</ContextMenuItem></ContextMenuContent></ContextMenu>);
  const trigger = screen.getByRole("button", { name: "只读文件" });
  expect(container.firstElementChild).toBe(trigger);
  fireEvent.contextMenu(trigger);
  expect(screen.queryByRole("menu")).toBeNull();
  expect(onOpenChange).not.toHaveBeenCalled();
});

it("Shift+F10 从当前焦点直接打开菜单并定位行下方，Escape 回焦", async () => {
  const user = userEvent.setup();
  const onContextMenu = vi.fn();
  const onKeyDown = vi.fn();
  const triggerRef = createRef<HTMLButtonElement>();
  render(<ContextMenu><ContextMenuTrigger asChild ref={triggerRef} onContextMenu={onContextMenu} onKeyDown={onKeyDown}><button type="button">文件</button></ContextMenuTrigger><ContextMenuContent aria-label="文件操作"><ContextMenuItem>重命名</ContextMenuItem></ContextMenuContent></ContextMenu>);
  const trigger = screen.getByRole("button", { name: "文件" });
  vi.spyOn(trigger, "getBoundingClientRect").mockReturnValue(new DOMRect(32, 48, 120, 24));
  trigger.focus();
  await user.keyboard("{Shift>}{F10}{/Shift}");
  await screen.findByRole("menu", { name: "文件操作" });
  expect(triggerRef.current).toBe(trigger);
  expect(onKeyDown).toHaveBeenCalled();
  expect(onContextMenu).toHaveBeenCalledOnce();
  expect(onContextMenu.mock.calls[0]?.[0]).toMatchObject({ clientX: 32, clientY: 72, bubbles: true, cancelable: true });
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "重命名" }));
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  expect(document.activeElement).toBe(trigger);
});

it("ContextMenu 键通过标准 contextmenu 事件打开菜单", async () => {
  render(<ContextMenu><ContextMenuTrigger asChild><button type="button">文件</button></ContextMenuTrigger><ContextMenuContent aria-label="文件操作"><ContextMenuItem>重命名</ContextMenuItem></ContextMenuContent></ContextMenu>);
  const trigger = screen.getByRole("button", { name: "文件" });
  trigger.focus();
  expect(fireEvent.keyDown(trigger, { key: "ContextMenu" })).toBe(false);
  expect(await screen.findByRole("menu", { name: "文件操作" })).toBeTruthy();
});

it.each(["disabled", "prevented"])("%s 触发器不响应键盘唤起并保留外部处理器", async (mode) => {
  const user = userEvent.setup();
  const onOpenChange = vi.fn();
  const onContextMenu = vi.fn();
  const onKeyDown = vi.fn((event: { preventDefault: () => void }) => { if (mode === "prevented") event.preventDefault(); });
  render(<ContextMenu onOpenChange={onOpenChange}><ContextMenuTrigger asChild disabled={mode === "disabled"} onKeyDown={onKeyDown} onContextMenu={onContextMenu}><button type="button">文件</button></ContextMenuTrigger><ContextMenuContent aria-label="文件操作"><ContextMenuItem>重命名</ContextMenuItem></ContextMenuContent></ContextMenu>);
  const trigger = screen.getByRole("button", { name: "文件" });
  trigger.focus();
  await user.keyboard("{Shift>}{F10}{/Shift}");
  fireEvent.keyDown(trigger, { key: "ContextMenu" });
  expect(onKeyDown).toHaveBeenCalled();
  expect(screen.queryByRole("menu")).toBeNull();
  expect(onContextMenu).not.toHaveBeenCalled();
  expect(onOpenChange).not.toHaveBeenCalled();
});
