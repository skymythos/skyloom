// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ConversationComposer } from "./conversation-composer";
import { Button } from "./button";
import { Input } from "./input";

afterEach(cleanup);
function Harness({ send, save, add }: { send: () => void; save: () => void; add: () => void }) {
  const [draft, setDraft] = useState("");
  return <ConversationComposer aria-label="主输入框" data-slot="session-composer" onSubmit={event => { event.preventDefault(); send(); }}
    queue={<form aria-label="编辑队列" onSubmit={event => { event.preventDefault(); save(); }}><Input aria-label="排队消息" defaultValue="待处理" /><Button type="submit">保存修改</Button></form>}
    toolbar={{ leading: <Button type="button" onClick={add}>添加上下文</Button>, trailing: <Button type="submit" disabled={!draft}>发送</Button> }} shortcuts="Enter 发送">
    <Input aria-label="消息" value={draft} onChange={event => setDraft(event.target.value)} />
  </ConversationComposer>;
}

it("队列编辑提交不触发发送，也不覆盖受控主草稿", async () => {
  const user = userEvent.setup(), send = vi.fn(), save = vi.fn();
  render(<Harness send={send} save={save} add={vi.fn()} />);
  await user.type(screen.getByRole("textbox", { name: "消息" }), "保留的草稿");
  await user.click(screen.getByRole("button", { name: "保存修改" }));
  expect(save).toHaveBeenCalledOnce(); expect(send).not.toHaveBeenCalled();
  expect((screen.getByRole("textbox", { name: "消息" }) as HTMLInputElement).value).toBe("保留的草稿");
  expect(screen.getByRole("form", { name: "编辑队列" }).closest('[data-slot="session-composer"]')).toBeNull();
});

it("工具动作与发送保持独立，支持键盘和禁用状态", async () => {
  const user = userEvent.setup(), send = vi.fn(), add = vi.fn();
  render(<Harness send={send} save={vi.fn()} add={add} />);
  expect((screen.getByRole("button", { name: "发送" }) as HTMLButtonElement).disabled).toBe(true);
  await user.type(screen.getByRole("textbox", { name: "消息" }), "发送内容");
  await user.tab(); await user.keyboard("{Enter}");
  expect(add).toHaveBeenCalledOnce(); expect(send).not.toHaveBeenCalled();
  screen.getByRole("button", { name: "发送" }).focus(); await user.keyboard("{Enter}"); expect(send).toHaveBeenCalledOnce();
});

it("窄工具栏将次要操作收纳到设置中，主草稿保持不变", async () => {
  let resize: ResizeObserverCallback | undefined;
  const OriginalObserver = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    constructor(callback: ResizeObserverCallback) { resize ??= callback; }
    observe() {} unobserve() {} disconnect() {}
  } as typeof ResizeObserver;
  try {
    const user = userEvent.setup(), add = vi.fn();
    render(<Harness send={vi.fn()} save={vi.fn()} add={add} />);
    await user.type(screen.getByRole("textbox", { name: "消息" }), "草稿");
    const { act } = await import("@testing-library/react");
    act(() => resize?.([{ contentRect: { width: 400 } } as ResizeObserverEntry], {} as ResizeObserver));
    await user.click(screen.getByRole("button", { name: "设置" }));
    await user.click(screen.getByRole("button", { name: "添加上下文" }));
    expect(add).toHaveBeenCalledOnce();
    expect((screen.getByRole("textbox", { name: "消息" }) as HTMLInputElement).value).toBe("草稿");
  } finally { globalThis.ResizeObserver = OriginalObserver; }
});

it("跨越收纳阈值时保留次要操作的节点与内部状态", async () => {
  let resize: ResizeObserverCallback | undefined;
  const OriginalObserver = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    constructor(callback: ResizeObserverCallback) { resize ??= callback; }
    observe() {} unobserve() {} disconnect() {}
  } as typeof ResizeObserver;
  function Stateful() {
    const [value, setValue] = useState(0);
    return <Button type="button" onClick={() => setValue(value + 1)}>次数 {value}</Button>;
  }
  try {
    const user = userEvent.setup();
    render(<ConversationComposer toolbar={{ leading: <Stateful /> }} />);
    const original = screen.getByRole("button", { name: "次数 0" });
    await user.click(original);
    const { act } = await import("@testing-library/react");
    act(() => resize?.([{ contentRect: { width: 400 } } as ResizeObserverEntry], {} as ResizeObserver));
    await user.click(screen.getByRole("button", { name: "设置" }));
    expect(screen.getByRole("button", { name: "次数 1" })).toBe(original);
    act(() => resize?.([{ contentRect: { width: 700 } } as ResizeObserverEntry], {} as ResizeObserver));
    expect(screen.getByRole("button", { name: "次数 1" })).toBe(original);
  } finally { globalThis.ResizeObserver = OriginalObserver; }
});

it("宽工具栏的 Tab 从次要操作进入发送，不被隐藏浮层循环截获", async () => {
 const user = userEvent.setup();
 render(<ConversationComposer toolbar={{leading:<><Button type="button">First</Button><Button type="button">Last</Button></>,trailing:<Button type="submit">Send</Button>}}/>);
 screen.getByRole("button",{name:"Last"}).focus();await user.tab();expect(document.activeElement).toBe(screen.getByRole("button",{name:"Send"}));
});

it("footerLeading 渲染在主表单外左下角并与快捷键同行，不触发提交", async () => {
 const user = userEvent.setup(), send = vi.fn(), pick = vi.fn();
 render(
   <ConversationComposer
     aria-label="主输入框"
     data-slot="session-composer"
     onSubmit={event => { event.preventDefault(); send(); }}
     footerLeading={<Button type="button" onClick={pick}>轻量云电脑</Button>}
     shortcuts="Enter 发送"
   >
     <Input aria-label="消息" defaultValue="测试内容" />
   </ConversationComposer>,
 );
 const button = screen.getByRole("button", { name: "轻量云电脑" });
 expect(button.closest('[data-slot="composer-footer-leading"]')).toBeTruthy();
 expect(button.closest('[data-slot="composer-shortcuts"]')).toBeTruthy();
 expect(button.closest('[data-slot="session-composer"]')).toBeNull();
 await user.click(button);
 expect(pick).toHaveBeenCalledOnce();
 expect(send).not.toHaveBeenCalled();
});

it("窄工具栏内打开嵌套选择器弹出层时，外层设置弹出层保持打开且锚点不卸载", async () => {
  let resize: ResizeObserverCallback | undefined;
  const OriginalObserver = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    constructor(callback: ResizeObserverCallback) { resize ??= callback; }
    observe() {} unobserve() {} disconnect() {}
  } as typeof ResizeObserver;
  try {
    const { SelectionPopover, SelectionPopoverContent, PopoverTrigger } = await import("./popover");
    const user = userEvent.setup();
    render(
      <ConversationComposer
        toolbar={{
          leading: (
            <SelectionPopover>
              <PopoverTrigger asChild>
                <Button type="button">智能审批</Button>
              </PopoverTrigger>
              <SelectionPopoverContent>
                <Button type="button">确认智能审批</Button>
              </SelectionPopoverContent>
            </SelectionPopover>
          ),
        }}
      />,
    );
    const { act } = await import("@testing-library/react");
    act(() => resize?.([{ contentRect: { width: 400 } } as ResizeObserverEntry], {} as ResizeObserver));
    await user.click(screen.getByRole("button", { name: "设置" }));
    const innerTrigger = screen.getByRole("button", { name: "智能审批" });
    await user.click(innerTrigger);
    expect(await screen.findByRole("button", { name: "确认智能审批" })).toBeTruthy();
    expect(innerTrigger.isConnected).toBe(true);
    expect(innerTrigger.closest('[data-slot="composer-left-settings"].hidden')).toBeNull();
  } finally {
    globalThis.ResizeObserver = OriginalObserver;
  }
});

it("跨越 560px 或外层设置关闭时自动关闭内层 AgentActionModeSelector 弹出层", async () => {
  let resize: ResizeObserverCallback | undefined;
  const OriginalObserver = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    constructor(callback: ResizeObserverCallback) { resize ??= callback; }
    observe() {} unobserve() {} disconnect() {}
  } as typeof ResizeObserver;
  try {
    const { QueryClient, QueryClientProvider } = await import("@tanstack/react-query");
    const { AgentActionModeSelector } = await import("../agent-action-mode-control");
    const { act, waitFor } = await import("@testing-library/react");
    const user = userEvent.setup();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    queryClient.setQueryData(["chat-action-mode", "ws-1", "new"], {
      requestedMode: "smart_approval",
      effectiveMode: "smart_approval",
      limitedByWorkspace: false,
      userDefault: { mode: "smart_approval", revision: 1 },
      workspaceMaximum: { mode: "automatic", revision: 1 },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <ConversationComposer
          toolbar={{
            leading: (
              <AgentActionModeSelector
                workspaceId="ws-1"
                value="smart_approval"
                onValueChange={vi.fn()}
                initializeValue={false}
              />
            ),
          }}
        />
      </QueryClientProvider>,
    );

    // 1) 窄屏打开外层设置与内层智能审批，然后跨越 560px 回到宽屏 -> 内层自动关闭
    act(() => resize?.([{ contentRect: { width: 400 } } as ResizeObserverEntry], {} as ResizeObserver));
    await user.click(screen.getByRole("button", { name: "设置" }));
    await user.click(screen.getByRole("button", { name: /操作授权/ }));
    expect(await screen.findByText(/随下一条消息提交，用于当前会话/)).toBeTruthy();

    act(() => resize?.([{ contentRect: { width: 700 } } as ResizeObserverEntry], {} as ResizeObserver));
    await waitFor(() => expect(screen.queryByText(/随下一条消息提交，用于当前会话/)).toBeNull());

    // 2) 再次切回窄屏，打开外层设置与内层智能审批，再关闭外层设置 -> 内层自动关闭
    act(() => resize?.([{ contentRect: { width: 400 } } as ResizeObserverEntry], {} as ResizeObserver));
    const settingsButton = screen.getByRole("button", { name: "设置" });
    await user.click(settingsButton);
    await user.click(screen.getByRole("button", { name: /操作授权/ }));
    expect(await screen.findByText(/随下一条消息提交，用于当前会话/)).toBeTruthy();

    await user.click(settingsButton);
    await waitFor(() => expect(screen.queryByText(/随下一条消息提交，用于当前会话/)).toBeNull());
    queryClient.clear();
  } finally {
    globalThis.ResizeObserver = OriginalObserver;
  }
});
