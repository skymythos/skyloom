// @vitest-environment jsdom
import userEvent from "@testing-library/user-event";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Dialog } from "./dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger } from "./dropdown-menu";
import { OverlayLayerProvider } from "./overlay-layer-context";

afterEach(cleanup);

it("提供 Radix 菜单键盘导航和关闭回焦", async () => {
  const user = userEvent.setup();
  render(<DropdownMenu><DropdownMenuTrigger asChild><button type="button">操作</button></DropdownMenuTrigger><DropdownMenuContent aria-label="操作菜单" aria-labelledby={undefined}><DropdownMenuItem>新建</DropdownMenuItem><DropdownMenuItem>归档</DropdownMenuItem></DropdownMenuContent></DropdownMenu>);
  const trigger = screen.getByRole("button", { name: "操作" });
  await user.click(trigger);
  const menu = await screen.findByRole("menu", { name: "操作菜单" });
  expect(menu.getAttribute("data-slot")).toBe("dropdown-menu-content");
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "新建" }));
  await user.keyboard("{Escape}");
  expect(document.activeElement).toBe(trigger);
});

it("全屏宿主内的菜单使用指定 Portal 容器并保留关闭回焦", async () => {
  const host = document.createElement("section");
  document.body.append(host);
  const user = userEvent.setup();
  const view = render(<DropdownMenu><DropdownMenuTrigger asChild><button>文件操作</button></DropdownMenuTrigger><DropdownMenuContent container={host}><DropdownMenuItem>退出全屏</DropdownMenuItem></DropdownMenuContent></DropdownMenu>, { container: host });
  await user.click(screen.getByRole("button", { name: "文件操作" }));
  expect(host.contains(screen.getByRole("menu"))).toBe(true);
  expect(screen.getByRole("menu").hasAttribute("container")).toBe(false);
  await user.keyboard("{Escape}");
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "文件操作" }));
  view.unmount();
  host.remove();
});

it("按 overlay layer 提升菜单和子菜单层级", async () => {
  const user = userEvent.setup();
  render(<DropdownMenu><DropdownMenuTrigger>默认打开</DropdownMenuTrigger><DropdownMenuContent><DropdownMenuSub><DropdownMenuSubTrigger>默认更多</DropdownMenuSubTrigger><DropdownMenuSubContent><DropdownMenuItem>默认子项</DropdownMenuItem></DropdownMenuSubContent></DropdownMenuSub></DropdownMenuContent></DropdownMenu>);
  await user.click(screen.getByRole("button", { name: "默认打开" }));
  expect((await screen.findByRole("menu")).className).toContain("z-[120]");
  await user.keyboard("{ArrowDown}{ArrowRight}");
  expect((await screen.findByRole("menu", { name: "默认更多" })).className).toContain("z-[121]");
  cleanup();

  render(<OverlayLayerProvider layer="nested"><DropdownMenu><DropdownMenuTrigger>打开</DropdownMenuTrigger><DropdownMenuContent><DropdownMenuSub><DropdownMenuSubTrigger>更多</DropdownMenuSubTrigger><DropdownMenuSubContent><DropdownMenuItem>子项</DropdownMenuItem></DropdownMenuSubContent></DropdownMenuSub></DropdownMenuContent></DropdownMenu></OverlayLayerProvider>);
  await user.click(screen.getByRole("button", { name: "打开" }));
  const menu = await screen.findByRole("menu");
  expect(menu.className).toContain("z-[140]");
  await user.keyboard("{ArrowDown}{ArrowRight}");
  const submenu = await screen.findByRole("menu", { name: "更多" });
  expect(submenu.className).toContain("z-[141]");
});

it("子菜单继承父菜单 Portal 容器，且允许显式覆盖", async () => {
  const outerHost = document.createElement("section");
  const innerHost = document.createElement("section");
  outerHost.append(innerHost);
  document.body.append(outerHost);
  const user = userEvent.setup();
  const view = render(<DropdownMenu><DropdownMenuTrigger>打开</DropdownMenuTrigger><DropdownMenuContent container={outerHost}><DropdownMenuSub><DropdownMenuSubTrigger>更多</DropdownMenuSubTrigger><DropdownMenuSubContent><DropdownMenuItem>继承项</DropdownMenuItem></DropdownMenuSubContent></DropdownMenuSub></DropdownMenuContent></DropdownMenu>);
  await user.click(screen.getByRole("button", { name: "打开" }));
  await user.keyboard("{ArrowDown}{ArrowRight}");
  const inherited = await screen.findByRole("menu", { name: "更多" });
  expect(outerHost.contains(inherited)).toBe(true);

  view.unmount();
  render(<DropdownMenu><DropdownMenuTrigger>打开覆盖</DropdownMenuTrigger><DropdownMenuContent container={outerHost}><DropdownMenuSub><DropdownMenuSubTrigger>更多覆盖</DropdownMenuSubTrigger><DropdownMenuSubContent container={innerHost}><DropdownMenuItem>覆盖项</DropdownMenuItem></DropdownMenuSubContent></DropdownMenuSub></DropdownMenuContent></DropdownMenu>);
  await user.click(screen.getByRole("button", { name: "打开覆盖" }));
  await user.keyboard("{ArrowDown}{ArrowRight}");
  await waitFor(() => expect(innerHost.querySelector('[data-slot="dropdown-menu-sub-content"]')).toBeTruthy());
  expect(innerHost.querySelector('[data-slot="dropdown-menu-sub-content"]')?.hasAttribute("container")).toBe(false);
  cleanup();
  outerHost.remove();
  innerHost.remove();
});

it("子菜单用 ArrowLeft 返回上级，Escape 关闭菜单树并回焦，保留父 Dialog", async () => {
  const user = userEvent.setup();
  const onClose = vi.fn();
  render(<Dialog open title="父弹窗" onClose={onClose}><DropdownMenu><DropdownMenuTrigger>菜单入口</DropdownMenuTrigger><DropdownMenuContent><DropdownMenuSub><DropdownMenuSubTrigger>更多选项</DropdownMenuSubTrigger><DropdownMenuSubContent><DropdownMenuItem>子菜单项</DropdownMenuItem></DropdownMenuSubContent></DropdownMenuSub></DropdownMenuContent></DropdownMenu></Dialog>);
  const trigger = screen.getByRole("button", { name: "菜单入口" });
  await user.click(trigger);
  await user.keyboard("{ArrowDown}{ArrowRight}");
  await screen.findByRole("menuitem", { name: "子菜单项" });
  await user.keyboard("{ArrowLeft}");
  expect(screen.queryByRole("menuitem", { name: "子菜单项" })).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "更多选项" }));
  await user.keyboard("{ArrowRight}");
  await screen.findByRole("menuitem", { name: "子菜单项" });
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(screen.getByRole("dialog", { name: "父弹窗" })).toBeTruthy();
  expect(onClose).not.toHaveBeenCalled();
});
