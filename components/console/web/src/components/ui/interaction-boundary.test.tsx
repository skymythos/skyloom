// @vitest-environment jsdom
import { useEffect, useState, type ReactNode } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { InteractionBoundary, InteractionScope, useInteractionBlocked } from "./interaction-boundary";
import { Dialog } from "./dialog";
import { AlertDialog } from "./alert-dialog";
import { Drawer, DrawerContent, DrawerTitle } from "./drawer";
import { Popover, PopoverContent, PopoverTrigger } from "./popover";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./dropdown-menu";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./select";
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from "./context-menu";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./tooltip";

afterEach(cleanup);
const noop = () => {};
function boundary(blocked: boolean, children: ReactNode) {
  return <InteractionBoundary blocked={blocked} fallback={<h1>环境尚未就绪</h1>}>{children}</InteractionBoundary>;
}

it("阻塞时保留内容实例和草稿，仅状态页可见并获得焦点", async () => {
  function Draft() {
    const [value, setValue] = useState("");
    return <input aria-label="待发送草稿" value={value} onChange={event => setValue(event.target.value)} />;
  }
  const content = <Draft />;
  const view = render(boundary(false, content));
  const input = screen.getByRole("textbox");
  await userEvent.type(input, "保留附件关联与正文");
  view.rerender(boundary(true, content));
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(input.closest("[inert][hidden]")).toBeTruthy();
  expect(document.activeElement?.textContent).toBe("环境尚未就绪");
  view.rerender(boundary(false, content));
  expect(screen.getByRole("textbox")).toBe(input);
  expect((input as HTMLInputElement).value).toBe("保留附件关联与正文");
});

it.each([
  ["Dialog", <Dialog open title="测试浮层" onClose={noop}>浮层正文</Dialog>],
  ["AlertDialog", <AlertDialog open title="测试浮层" description="说明" cancelLabel="取消" actionLabel="确认" onCancel={noop} onAction={noop} />],
  ["Drawer", <Drawer open><DrawerContent aria-describedby={undefined}><DrawerTitle>测试浮层</DrawerTitle></DrawerContent></Drawer>],
  ["Popover", <Popover open><PopoverTrigger>打开</PopoverTrigger><PopoverContent forceMount>测试浮层</PopoverContent></Popover>],
  ["DropdownMenu", <DropdownMenu open><DropdownMenuTrigger>打开</DropdownMenuTrigger><DropdownMenuContent forceMount><DropdownMenuItem>测试浮层</DropdownMenuItem></DropdownMenuContent></DropdownMenu>],
  ["Select", <Select open><SelectTrigger><SelectValue placeholder="选择" /></SelectTrigger><SelectContent><SelectItem value="test">测试浮层</SelectItem></SelectContent></Select>],
  ["Tooltip", <TooltipProvider><Tooltip open><TooltipTrigger>打开</TooltipTrigger><TooltipContent forceMount>测试浮层</TooltipContent></Tooltip></TooltipProvider>],
] as const)("%s 的 Portal 在门禁期间退出，恢复后仍遵循受控状态", (_name, content) => {
  const view = render(boundary(false, content));
  expect(screen.getAllByText("测试浮层").length).toBeGreaterThan(0);
  view.rerender(boundary(true, content));
  expect(screen.queryByText("测试浮层")).toBeNull();
  expect(document.body.style.pointerEvents).not.toBe("none");
  expect(document.body.hasAttribute("data-scroll-locked")).toBe(false);
  view.rerender(boundary(false, content));
  expect(screen.getAllByText("测试浮层").length).toBeGreaterThan(0);
});

it("文件右键菜单在门禁期间退出，不暴露删除等操作", () => {
  const content = <ContextMenu><ContextMenuTrigger>文件</ContextMenuTrigger><ContextMenuContent><ContextMenuItem>删除文件</ContextMenuItem></ContextMenuContent></ContextMenu>;
  const view = render(boundary(false, content));
  fireEvent.contextMenu(screen.getByText("文件"));
  expect(screen.getByRole("menuitem", { name: "删除文件" })).toBeTruthy();
  view.rerender(boundary(true, content));
  expect(screen.queryByRole("menuitem")).toBeNull();
});

it("后台复查只保留同一草稿的连续输入，嵌套边界和执行区继续阻塞", async () => {
  const user = userEvent.setup();
  const submit = vi.fn();
  function Draft() {
    const [value, setValue] = useState("");
    return <form onSubmit={event => { event.preventDefault(); submit(); }}><input data-interaction-draft aria-label="连续草稿" value={value} onChange={event => setValue(event.target.value)} /><button type="submit">发送执行</button><textarea aria-label="文件内容" /></form>;
  }
  const content = <InteractionBoundary blocked={false} fallback={null}><Draft /></InteractionBoundary>;
  const view = render(<InteractionBoundary blocked={false} fallback={<span>等待复查</span>}>{content}</InteractionBoundary>);
  const input = screen.getByRole("textbox", { name: "连续草稿" });
  await user.click(input);
  await user.keyboard("abc");
  view.rerender(<InteractionBoundary blocked draftOnly fallback={<span>等待复查</span>}>{content}</InteractionBoundary>);
  expect(screen.getByRole("textbox", { name: "连续草稿" })).toBe(input);
  expect(document.activeElement).toBe(input);
  await user.keyboard("继续输入");
  expect((input as HTMLInputElement).value).toBe("abc继续输入");
  expect(screen.queryByRole("button", {name:"发送执行"})).toBeNull();
  expect(screen.queryByRole("textbox", {name:"文件内容"})).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
  fireEvent.submit(input.closest("form")!);
  expect(submit).not.toHaveBeenCalled();
  view.rerender(<InteractionBoundary blocked={false} fallback={null}>{content}</InteractionBoundary>);
  expect(document.activeElement).toBe(input);
  expect(screen.getByRole("button", { name: "发送执行" }).closest("[inert]")).toBeNull();
});

it("软复查关闭执行Portal，内层硬门禁仍隐藏草稿", () => {
  const view = render(<InteractionBoundary blocked draftOnly fallback={<span>复查</span>}><Dialog open title="执行浮层" onClose={noop}>执行内容</Dialog><InteractionBoundary blocked fallback={<span>资源准备</span>}><input data-interaction-draft aria-label="未准备草稿" /></InteractionBoundary></InteractionBoundary>);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(document.body.style.pointerEvents).not.toBe("none");
  view.unmount();
});

it.each(["主会话草稿", "Thread 草稿"])("多个工作区同时复查不从%s 抢焦点", async label => {
  function Workspaces({ blocked }: { blocked: boolean }) {
    return <>
      <InteractionBoundary blocked={blocked} draftOnly fallback={<span>主会话复查</span>}><input data-interaction-draft aria-label="主会话草稿" /></InteractionBoundary>
      <InteractionBoundary blocked={blocked} draftOnly fallback={<span>Thread 复查</span>}><input data-interaction-draft aria-label="Thread 草稿" /></InteractionBoundary>
    </>;
  }
  const view = render(<Workspaces blocked={false} />);
  const input = screen.getByRole("textbox", { name: label });
  const user = userEvent.setup();
  await user.click(input);
  await user.keyboard("输入前半段");
  view.rerender(<Workspaces blocked />);
  expect(document.activeElement).toBe(input);
  await user.keyboard("继续输入");
  expect((input as HTMLInputElement).value).toBe("输入前半段继续输入");
  view.rerender(<Workspaces blocked={false} />);
  expect(document.activeElement).toBe(input);
});

it("复查中加载的草稿可编辑，恢复时保留原有inert属性", async () => {
  function Content({ loaded }: { loaded: boolean }) {
    return <section>{loaded ? <input data-interaction-draft aria-label="延后草稿" /> : <span>加载</span>}<button inert>原有禁用</button></section>;
  }
  const view = render(<InteractionBoundary blocked draftOnly fallback={null}><Content loaded={false} /></InteractionBoundary>);
  view.rerender(<InteractionBoundary blocked draftOnly fallback={null}><Content loaded /></InteractionBoundary>);
  const input = await screen.findByRole("textbox", { name: "延后草稿" });
  expect(input.closest("[inert]")).toBeNull();
  view.rerender(<InteractionBoundary blocked={false} fallback={null}><Content loaded /></InteractionBoundary>);
  expect(screen.getByRole("button", { name: "原有禁用" }).hasAttribute("inert")).toBe(true);
});

it("未激活标签的 InteractionScope 保留正文实例与草稿，不抢标签栏焦点", async () => {
  const released = vi.fn();
  function Draft() {
    const [value, setValue] = useState("");
    useEffect(() => () => released(), []);
    return <input aria-label="标签正文草稿" value={value} onChange={event => setValue(event.target.value)} />;
  }
  function Frame({ inactive }: { inactive: boolean }) {
    return <><button>主会话标签</button><InteractionScope blocked={inactive}><Draft /></InteractionScope></>;
  }
  const view = render(<Frame inactive={false} />); const user = userEvent.setup();
  const input = screen.getByRole("textbox", { name: "标签正文草稿" });
  await user.click(input); await user.keyboard("保留正文");
  const tab = screen.getByRole("button", { name: "主会话标签" });
  await user.click(tab);
  view.rerender(<Frame inactive />);
  expect(screen.getByRole("textbox", { name: "标签正文草稿" })).toBe(input);
  expect((input as HTMLInputElement).value).toBe("保留正文");
  expect(document.activeElement).toBe(tab);
  expect(released).not.toHaveBeenCalled();
  view.rerender(<Frame inactive={false} />);
  expect(document.activeElement).toBe(tab);
  expect(screen.getByRole("textbox", { name: "标签正文草稿" })).toBe(input);
});

it("后台标签即使进入硬准备状态也不接管焦点，激活后硬门禁仍然有效", () => {
  function Frame({ inactive, preparing }: { inactive: boolean; preparing: boolean }) {
    return <InteractionScope blocked={inactive}><InteractionBoundary blocked={preparing} fallback={<span>标签准备状态</span>}><input aria-label="待准备输入" /></InteractionBoundary></InteractionScope>;
  }
  const view = render(<Frame inactive preparing={false} />);
  expect(document.activeElement).toBe(document.body);
  view.rerender(<Frame inactive preparing />);
  expect(document.activeElement).toBe(document.body);
  expect(screen.queryByRole("textbox", { name: "待准备输入" })).toBeNull();
  view.rerender(<Frame inactive={false} preparing />);
  expect(document.activeElement?.textContent).toBe("标签准备状态");
  expect(screen.queryByRole("textbox", { name: "待准备输入" })).toBeNull();
});

it.each([
  ["Dialog", <Dialog open title="标签浮层" onClose={noop}>标签 Portal 正文</Dialog>],
  ["Popover", <Popover open><PopoverTrigger>标签浮层入口</PopoverTrigger><PopoverContent forceMount>标签 Portal 正文</PopoverContent></Popover>],
] as const)("嵌套未激活作用域保持 useInteractionBlocked 并释放 %s Portal", (_name, overlay) => {
  function Probe() { return <output aria-label="浮层门禁">{useInteractionBlocked() ? "已阻塞" : "可交互"}</output>; }
  const content = <><Probe />{overlay}</>;
  const frame = (outer: boolean, inner: boolean) => <InteractionScope blocked={outer}><InteractionScope blocked={inner}>{content}</InteractionScope></InteractionScope>;
  const view = render(frame(false, false));
  expect(screen.getByLabelText("浮层门禁").textContent).toBe("可交互");
  expect(screen.getByText("标签 Portal 正文")).toBeTruthy();
  view.rerender(frame(true, false));
  expect(screen.getByLabelText("浮层门禁").textContent).toBe("已阻塞");
  expect(screen.queryByText("标签 Portal 正文")).toBeNull();
  expect(document.body.style.pointerEvents).not.toBe("none");
  expect(document.body.hasAttribute("data-scroll-locked")).toBe(false);
  view.rerender(frame(false, true));
  expect(screen.getByLabelText("浮层门禁").textContent).toBe("已阻塞");
  expect(screen.queryByText("标签 Portal 正文")).toBeNull();
  view.rerender(frame(false, false));
  expect(screen.getByText("标签 Portal 正文")).toBeTruthy();
});
