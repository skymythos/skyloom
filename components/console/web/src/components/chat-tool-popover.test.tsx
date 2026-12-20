// @vitest-environment jsdom
import { useEffect, useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, Link, Outlet, RouterProvider } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { ChatToolPopovers } from "./chat-tool-popover";
import { SettingsDraftNavigationProvider, useSettingsDraftNavigation } from "./settings-draft-navigation";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { ComboboxControl } from "./ui/combobox";
import { SelectControl } from "./ui/select";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";

const mounted = vi.fn();
const disconnected = vi.fn();
afterEach(() => { cleanup(); vi.clearAllMocks(); });
function Editor() {
  const [text, setText] = useState("");
  const [information, setInformation] = useState(false);
  useEffect(() => { mounted(); return disconnected; }, []);
  useSettingsDraftNavigation(Boolean(text), false);
  return <>
    <input aria-label="编辑草稿" value={text} onChange={event => setText(event.target.value)} />
    <Button onClick={() => setInformation(true)}>工作区信息</Button>
    <Dialog layer="nested" open={information} title="工作区信息" onClose={() => setInformation(false)}><p>当前工作区</p></Dialog>
  </>;
}
function Workspace({ docked = false }: { docked?: boolean }) {
  const [state, setState] = useState({ open: false, value: "files" });
  const [dock, setDock] = useState<HTMLDivElement | null>(null);
  return <>
    <Link to="/other">离开工作区</Link>
    <Button>正文操作</Button>
    {docked && <div ref={setDock} role="region" aria-label="文件分栏" />}
    <ChatToolPopovers open={state.open} value={state.value}
      dockedTool={docked ? "files" : undefined} dockContainer={dock}
      onOpenChange={(open, value) => setState(current => open ? { open, value } : current.value === value ? { ...current, open } : current)}
      tools={[{ value: "files", label: "文件", editor: true, trigger: <Button key="files" {...(docked ? { onClick: () => setState(current => ({ open: current.value !== "files" || !current.open, value: "files" })) } : {})}>文件</Button> }, { value: "collaboration", label: "协作", trigger: <Button>协作</Button> }]}>
      <Editor />
    </ChatToolPopovers>
  </>;
}
function show(docked = false) {
  const router = createMemoryRouter([{ element: <SettingsDraftNavigationProvider><Outlet /></SettingsDraftNavigationProvider>, children: [{ path: "/chat", element: <Workspace docked={docked} /> }, { path: "/other", element: <p>其他页面</p> }] }], { initialEntries: ["/chat"] });
  render(<RouterProvider router={router} />);
  return router;
}
it("关闭和切换浮卡保持工作面身份，关闭期间仍阻止丢弃脏草稿", async () => {
  const user = userEvent.setup();
  const router = show();
  expect(mounted).toHaveBeenCalledOnce();
  await user.click(screen.getByRole("button", { name: "文件" }));
  const editor = screen.getByRole("textbox", { name: "编辑草稿" });
  await user.type(editor, "保留草稿");
  await user.click(screen.getByRole("button", { name: "协作" }));
  expect(screen.getByRole("textbox", { name: "编辑草稿" })).toBe(editor);
  await user.click(screen.getByRole("button", { name: "正文操作" }));
  expect(screen.queryByRole("textbox", { name: "编辑草稿" })).toBeNull();
  expect(disconnected).not.toHaveBeenCalled();
  await user.click(screen.getByRole("link", { name: "离开工作区" }));
  expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
  expect(router.state.location.pathname).toBe("/chat");
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("button", { name: "文件" }));
  expect(screen.getByRole("textbox", { name: "编辑草稿" })).toBe(editor);
  expect(editor).toHaveProperty("value", "保留草稿");
  expect(mounted).toHaveBeenCalledOnce();
});
it("文件分栏与协作浮卡间移动同一工作面，关闭后保留草稿和离开保护", async () => {
  const user = userEvent.setup();
  const router = show(true);
  const trigger = screen.getByRole("button", { name: "文件" });
  await user.click(trigger);
  const editor = screen.getByRole("textbox", { name: "编辑草稿" });
  expect(screen.getByRole("region", { name: "文件分栏" }).contains(editor)).toBe(true);
  expect(screen.queryByRole("dialog", { name: "文件" })).toBeNull();
  await user.type(editor, "分栏草稿");
  await user.click(screen.getByRole("button", { name: "正文操作" }));
  expect(screen.getByRole("textbox", { name: "编辑草稿" })).toBe(editor);
  await user.click(screen.getByRole("button", { name: "协作" }));
  expect(screen.getByRole("dialog", { name: "协作" }).contains(editor)).toBe(true);
  await user.click(trigger);
  expect(screen.getByRole("region", { name: "文件分栏" }).contains(editor)).toBe(true);
  await user.click(trigger);
  expect(screen.queryByRole("textbox", { name: "编辑草稿" })).toBeNull();
  await user.click(screen.getByRole("link", { name: "离开工作区" }));
  expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
  expect(router.state.location.pathname).toBe("/chat");
  await user.keyboard("{Escape}");
  await user.click(trigger);
  expect(screen.getByRole("textbox", { name: "编辑草稿" })).toBe(editor);
  expect(editor).toHaveProperty("value", "分栏草稿");
  expect(mounted).toHaveBeenCalledOnce();
  expect(disconnected).not.toHaveBeenCalled();
});
it("常驻工作面的子弹窗先关闭，随后 Escape 关闭浮卡并回到入口", async () => {
  const user = userEvent.setup();
  show();
  const trigger = screen.getByRole("button", { name: "文件" });
  trigger.focus(); await user.keyboard("{Enter}");
  const information = screen.getByRole("button", { name: "工作区信息" });
  await user.click(information);
  expect(screen.getByRole("dialog", { name: "工作区信息" })).toBeTruthy();
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("dialog", { name: "工作区信息" })).toBeNull();
  expect(screen.getByRole("dialog", { name: "文件" })).toBeTruthy();
  await waitFor(() => expect(document.activeElement).toBe(information));
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("dialog", { name: "文件" })).toBeNull();
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(disconnected).not.toHaveBeenCalled();
});

it("共享选择器和菜单的 Portal 交互保留父浮卡，正文点击仍收起", async () => {
  const user = userEvent.setup();
  const selected = vi.fn();
  render(<><Button>正文操作</Button><ChatToolPopovers open value="files" onOpenChange={selected}
    tools={[{ value: "files", label: "文件", trigger: <Button>文件</Button> }]}>
    <SelectControl ariaLabel="分支" value="" placeholder="选择分支" options={[{ value: "main", label: "主分支" }]} onChange={selected} />
    <ComboboxControl ariaLabel="仓库" value="" placeholder="选择仓库" searchPlaceholder="搜索仓库" emptyText="无结果" options={[{ value: "repo", label: "目标仓库" }]} onChange={selected} />
    <DropdownMenu><DropdownMenuTrigger asChild><Button>更多操作</Button></DropdownMenuTrigger><DropdownMenuContent><DropdownMenuItem onSelect={() => selected("menu")}>菜单操作</DropdownMenuItem></DropdownMenuContent></DropdownMenu>
  </ChatToolPopovers></>);
  for (const [trigger, role, name, value] of [["分支", "option", "主分支", "main"], ["仓库", "option", "目标仓库", "repo"], ["更多操作", "menuitem", "菜单操作", "menu"]] as const) {
    await user.click(screen.getByRole(trigger === "更多操作" ? "button" : "combobox", { name: trigger }));
    await user.click(await screen.findByRole(role, { name }));
    expect(selected).toHaveBeenCalledWith(value);
    expect(selected).not.toHaveBeenCalledWith(false, "files");
    expect(screen.getByRole("dialog", { name: "文件" })).toBeTruthy();
  }
  await user.click(screen.getByRole("button", { name: "正文操作" }));
  expect(selected).toHaveBeenCalledWith(false, "files");
});
