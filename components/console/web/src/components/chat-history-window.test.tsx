// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AssistantMessages, AssistantThread } from "./assistant-ui/assistant-thread";
import { ChatMessageStream } from "./chat-message-stream";

type Item = { id: string; role: "assistant"; text: string };
const items: Item[] = Array.from({ length: 500 }, (_, index) => ({ id: `message-${index}`, role: "assistant", text: `历史正文 ${index}` }));
const getMessage = (item: Item) => ({ id: item.id, role: item.role, content: item.text });
const getAnchor = (item: Item) => item.id;
const observers = new Set<{ elements: Set<Element>; callback: ResizeObserverCallback }>();
function History({ source, data = items }: { source?: string; data?: Item[] }) {
  return <AssistantThread scope="long" items={data} getMessage={getMessage}>
    <ChatMessageStream messages={data} focusMessageId={source}>
      <AssistantMessages<Item> windowed getAnchorId={getAnchor}>{item => <article tabIndex={-1} data-chat-message-id={item.id}>{item.text}</article>}</AssistantMessages>
    </ChatMessageStream>
  </AssistantThread>;
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  observers.clear();
  vi.stubGlobal("ResizeObserver", class {
    elements = new Set<Element>();
    constructor(public callback: ResizeObserverCallback) { observers.add(this); }
    observe(element: Element) { this.elements.add(element); }
    unobserve(element: Element) { this.elements.delete(element); }
    disconnect() { this.elements.clear(); observers.delete(this); }
  });
  const positions = new WeakMap<Element, number>();
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) { return this.dataset.chatWindowIndex === undefined ? 600 : 140; });
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(800);
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(600);
  vi.spyOn(Element.prototype, "scrollHeight", "get").mockReturnValue(70_000);
  vi.spyOn(Element.prototype, "scrollTop", "get").mockImplementation(function (this: Element) { return positions.get(this) ?? 0; });
  vi.spyOn(Element.prototype, "scrollTop", "set").mockImplementation(function (this: Element, value: number) { positions.set(this, Math.max(0, Math.min(69_400, value))); });
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    const row = this instanceof HTMLElement ? this.closest<HTMLElement>("[data-chat-window-index]") : null;
    const scroll = this.closest('[data-slot="chat-message-scroll"]');
    const top = row ? Number(row.dataset.chatWindowIndex) * 140 - (scroll?.scrollTop ?? 0) : 0;
    return { x: 0, y: top, top, left: 0, right: 800, bottom: top + 140, width: 800, height: row ? 140 : 600, toJSON() {} };
  });
  if (!Element.prototype.scrollTo) Object.defineProperty(Element.prototype, "scrollTo", { configurable: true, writable: true, value() {} });
  vi.spyOn(Element.prototype, "scrollTo").mockImplementation(function (this: Element, options?: ScrollToOptions | number) {
    if (typeof options === "object") this.scrollTop = options.top ?? this.scrollTop;
    this.dispatchEvent(new Event("scroll"));
  });
});
afterEach(async () => {
  try {
    cleanup();
    // 虚拟器卸载后仍可能有滚动结束的防抖回调，需要在 jsdom 释放 window 前执行完。
    await vi.runAllTimersAsync();
  } finally {
    document.getSelection()?.removeAllRanges();
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  }
});

function moveHistory(container: HTMLElement, top: number) {
  const scroll = container.querySelector<HTMLElement>('[data-slot="chat-message-scroll"]')!;
  act(() => { scroll.scrollTop = top; fireEvent.scroll(scroll); });
}

it("500条语义消息只挂载可见范围，来源深链先定位再挂载并聚焦", async () => {
  const view = render(<History />);
  expect(view.container.querySelectorAll("article").length).toBeLessThan(40);
  moveHistory(view.container, 69_400);
  await screen.findByText("历史正文 499");
  expect(screen.queryByText("历史正文 200")).toBeNull();
  view.rerender(<History source="message-200" />);
  const located = await screen.findByText("历史正文 200");
  await waitFor(() => expect(document.activeElement).toBe(located));
  expect(view.container.querySelectorAll("article").length).toBeLessThan(40);
});

it("搜索完整语义模型并挂载屏外结果，编辑搜索框不丢焦点", async () => {
  const user = userEvent.setup();
  const view = render(<History />);
  moveHistory(view.container, 69_400);
  await user.click(screen.getByRole("button", { name: "搜索消息" }));
  const input = screen.getByRole("textbox", { name: "搜索消息" });
  await user.type(input, "历史正文 200");
  await user.keyboard("{Enter}");
  const match = await screen.findByText("历史正文 200");
  expect(match.dataset.searchCurrent).toBe("true");
  expect(document.activeElement).toBe(input);
  expect(view.container.querySelectorAll("article").length).toBeLessThan(40);
});

it("滚动时钉住原生选择和焦点的行，复制文本及DOM节点不改变", async () => {
  const view = render(<History />);
  moveHistory(view.container, 69_400);
  const anchor = await screen.findByText("历史正文 498");
  const focus = screen.getByText("历史正文 499");
  act(() => anchor.focus());
  const range = document.createRange();
  range.setStart(anchor.firstChild!, 0); range.setEnd(focus.firstChild!, focus.textContent!.length);
  act(() => { document.getSelection()!.removeAllRanges(); document.getSelection()!.addRange(range); document.dispatchEvent(new Event("selectionchange")); });
  const selected = document.getSelection()!.toString();
  moveHistory(view.container, 10_000);
  expect(anchor.isConnected).toBe(true);
  expect(screen.getByText("历史正文 498")).toBe(anchor);
  expect(document.activeElement).toBe(anchor);
  expect(document.getSelection()!.toString()).toBe(selected);
  expect(view.container.querySelectorAll("article").length).toBeLessThan(50);
});

it("显式原生全选才展开全部正文，短会话保持自然DOM", async () => {
  const view = render(<History source="message-200" />);
  const anchor = await screen.findByText("历史正文 200");
  act(() => { anchor.focus(); fireEvent.keyDown(anchor, { key: "a", ctrlKey: true }); });
  await waitFor(() => expect(view.container.querySelectorAll("article")).toHaveLength(500));
  await waitFor(() => expect(document.getSelection()!.toString()).toContain("历史正文 499"));
  expect(document.getSelection()!.toString()).toContain("历史正文 0");
  view.unmount();
  const short = render(<History data={items.slice(0, 5)} />);
  expect(short.container.querySelectorAll("article")).toHaveLength(5);
  expect(short.container.querySelectorAll('[data-slot="chat-history-gap"]')).toHaveLength(0);
});


it("前插历史仍按稳定消息ID钉住选区与焦点，不将新索引当作原消息", async () => {
  const view = render(<History source="message-200" />);
  const anchor = await screen.findByText("历史正文 200");
  const range = document.createRange(); range.selectNodeContents(anchor);
  act(() => { anchor.focus(); document.getSelection()!.removeAllRanges(); document.getSelection()!.addRange(range); document.dispatchEvent(new Event("selectionchange")); });
  const older: Item[] = Array.from({ length: 50 }, (_, index) => ({ id: `older-${index}`, role: "assistant", text: `较早正文 ${index}` }));
  view.rerender(<History source="message-200" data={[...older, ...items]} />);
  moveHistory(view.container, 60_000);
  expect(screen.getByText("历史正文 200")).toBe(anchor);
  expect(document.activeElement).toBe(anchor);
  expect(document.getSelection()!.toString()).toBe("历史正文 200");
  expect(view.container.querySelectorAll("article").length).toBeLessThan(50);
});

it("尚无布局测量时保留有界尾部，显式来源仍可挂载", async () => {
  vi.restoreAllMocks();
  const view = render(<History />);
  expect(view.container.querySelectorAll("article").length).toBeLessThanOrEqual(30);
  expect(screen.getByText("历史正文 499")).toBeTruthy();
  view.rerender(<History source="message-200" />);
  await screen.findByText("历史正文 200");
  expect(view.container.querySelectorAll("article").length).toBeLessThanOrEqual(30);
});


it("已保留消息的异步高度变化补偿上方高度，阅读锚点与焦点保持", async () => {
  const view = render(<History source="message-200" />);
  const anchor = await screen.findByText("历史正文 200");
  await waitFor(() => expect(document.activeElement).toBe(anchor));
  moveHistory(view.container, 60_000);
  const row = anchor.closest<HTMLElement>("[data-chat-window-index]")!;
  const scroll = view.container.querySelector<HTMLElement>('[data-slot="chat-message-scroll"]')!;
  const before = scroll.scrollTop;
  act(() => {
    for (const observer of observers) if (observer.elements.has(row)) observer.callback([{ target: row, borderBoxSize: [{ inlineSize: 800, blockSize: 280 }], contentRect: { height: 280, width: 800 } } as unknown as ResizeObserverEntry], {} as ResizeObserver);
  });
  await waitFor(() => expect(scroll.scrollTop).toBe(before + 140));
  expect(document.activeElement).toBe(anchor);
  expect(screen.getByText("历史正文 200")).toBe(anchor);
});


it("50条自然页前插到100条跨窗口阈值，未聚焦的阅读行保持同一节点和像素锚点", async () => {
  const view = render(<History data={items.slice(450)} />);
  moveHistory(view.container, 200);
  await act(async () => { await new Promise(resolve => requestAnimationFrame(resolve)); });
  const anchor = screen.getByText("历史正文 451");
  const top = anchor.getBoundingClientRect().top;
  expect(document.activeElement).not.toBe(anchor);
  view.rerender(<History data={items.slice(400)} />);
  await waitFor(() => {
    expect(screen.getByText("历史正文 451")).toBe(anchor);
    expect(anchor.getBoundingClientRect().top).toBe(top);
  });
  expect(view.container.querySelectorAll("article").length).toBeLessThan(40);
});

it("仅对未启用虚拟化的早期历史行应用 content-visibility 延后类，末尾可见行与虚拟化列表均不添加", () => {
  const medium = render(<History data={items.slice(0, 30)} />);
  const deferredRows = medium.container.querySelectorAll("[data-chat-window-index]");
  expect(deferredRows).toHaveLength(30);
  for (let index = 0; index < 20; index++) {
    expect(deferredRows[index]!.className).toContain("chat-history-deferred-row");
  }
  for (let index = 20; index < 30; index++) {
    expect(deferredRows[index]!.className).not.toContain("chat-history-deferred-row");
  }
  medium.unmount();

  const virtualized = render(<History data={items} />);
  for (const row of virtualized.container.querySelectorAll("[data-chat-window-index]")) {
    expect(row.className).not.toContain("chat-history-deferred-row");
  }
});
