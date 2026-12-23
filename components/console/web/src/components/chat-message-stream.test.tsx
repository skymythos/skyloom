// @vitest-environment jsdom
import { useContext, useLayoutEffect, useState } from "react";
import { flushSync } from "react-dom";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChatMessageStream } from "./chat-message-stream";
import { ChatHistoryViewportContext } from "./chat-history-window";
import { InteractionScope } from "./ui/interaction-boundary";

let resize: () => void;
let observations: number;
let disconnections: number;
let frames: Map<number, FrameRequestCallback>;
function flushScrollFrame() {
  act(() => { const pending = [...frames.values()]; frames.clear(); pending.forEach(callback => callback(performance.now())); });
}
beforeEach(() => {
  observations = 0; disconnections = 0;
  frames = new Map(); let frameId = 0;
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => { const id = ++frameId; frames.set(id, callback); return id; });
  vi.stubGlobal("cancelAnimationFrame", (id: number) => frames.delete(id));
  vi.stubGlobal("ResizeObserver", class {
    private connected = true;
    constructor(private callback: () => void) {}
    observe(target: HTMLElement) { observations++; if (target.dataset.slot === "chat-message-scroll") resize = () => { if (this.connected) this.callback(); }; }
    unobserve() {}
    disconnect() { this.connected = false; disconnections++; }
  });
});
afterEach(() => { cleanup(); window.sessionStorage.clear(); vi.restoreAllMocks(); vi.useRealTimers(); vi.unstubAllGlobals(); });
const messages = Array.from({ length: 4 }, (_, index) => ({ id: `message-${index}`, role: index % 2 ? "assistant" as const : "user" as const, text: `真实消息 ${index}` }));
function Preview({ extra = false, scrollKey }: { extra?: boolean; scrollKey?: string }) {
  const items = extra ? [...messages, { id: "latest", role: "assistant" as const, text: "最新回复" }] : messages;
  return <ChatMessageStream messages={items} scrollKey={scrollKey}>{items.map(message => <article data-chat-message-id={message.id} key={message.id}>{message.text}</article>)}</ChatMessageStream>;
}
function geometry(container: HTMLElement) {
  const scroll = container.querySelector('[data-slot="chat-message-scroll"]') as HTMLElement;
  let top = scroll.scrollTop, height = 1800;
  const measured = vi.fn();
  const written = vi.fn((value: number) => { top = Math.max(0, Math.min(value, height - 300)); });
  Object.defineProperties(scroll, {
    scrollHeight: { configurable: true, get: () => height },
    clientHeight: { configurable: true, value: 300 },
    scrollTop: { configurable: true, get: () => top, set: written },
  });
  vi.spyOn(scroll, "getBoundingClientRect").mockImplementation(() => { measured(); return { top: 0 } as DOMRect; });
  [...scroll.querySelectorAll<HTMLElement>("article")].forEach((article, index) => {
    vi.spyOn(article, "getBoundingClientRect").mockImplementation(() => { measured(); return { top: index * 450 - top } as DOMRect; });
  });
  return { scroll, measured, written, resizeTo: (value: number) => { height = value; act(() => resize()); } };
}
describe("Chat 消息轴与滚动", () => {
  it("跟随底部时导航直接指向最后一条，不逐条读取消息布局", () => {
    const { container } = render(<Preview />);
    const { scroll, resizeTo } = geometry(container);
    const anchors = [...scroll.querySelectorAll<HTMLElement>("article")];
    resizeTo(1800);
    expect(scroll.scrollTop).toBe(1500);
    expect(screen.getByRole("slider").getAttribute("aria-valuenow")).toBe("3");
    expect(screen.getByRole("slider").getAttribute("aria-valuetext")).toContain("真实消息 3");
    for (const anchor of anchors) expect(anchor.getBoundingClientRect).not.toHaveBeenCalled();
  });
  it("跳到历史消息后新增回复不抢滚动；回到最新后恢复跟随", async () => {
    const user = userEvent.setup();
    const { container, rerender } = render(<Preview />);
    const { scroll, resizeTo } = geometry(container);
    resizeTo(1800);
    expect(scroll.scrollTop).toBe(1500);
    const slider = screen.getByRole("slider", { name: "会话消息导航" });
    slider.focus(); await user.keyboard("{Home}");
    expect(scroll.scrollTop).toBe(0);
    fireEvent.scroll(scroll); flushScrollFrame();
    expect(slider.getAttribute("aria-valuenow")).toBe("0");
    await user.keyboard("{ArrowDown}");
    expect(scroll.scrollTop).toBe(434);
    fireEvent.scroll(scroll); flushScrollFrame();
    expect(slider.getAttribute("aria-valuetext")).toContain("真实消息 1");
    rerender(<Preview extra />);
    resizeTo(2300);
    expect(scroll.scrollTop).toBe(434);
    await user.click(screen.getByRole("button", { name: "回到最新消息" }));
    expect(scroll.scrollTop).toBe(2000);
    resizeTo(2600);
    expect(scroll.scrollTop).toBe(2300);
  });
  it("手动滚动同步当前位置，代码折叠后的 ResizeObserver 重新测量", () => {
    const { container } = render(<Preview />);
    const { scroll, resizeTo } = geometry(container);
    resizeTo(1800);
    scroll.scrollTop = 900; fireEvent.scroll(scroll); flushScrollFrame();
    expect(screen.getByRole("slider").getAttribute("aria-valuenow")).toBe("2");
    resizeTo(1500);
    expect(scroll.scrollTop).toBe(900);
    expect(screen.getByRole("slider").getAttribute("aria-valuenow")).toBe("2");
  });
  it("会话 key 变化清除旧阅读位置并跟随新会话", () => {
    const { container, rerender } = render(<ChatMessageStream key="old" messages={messages}>{messages.map(m => <article data-chat-message-id={m.id} key={m.id}>{m.text}</article>)}</ChatMessageStream>);
    const before = geometry(container); before.resizeTo(1800);
    before.scroll.scrollTop = 0; fireEvent.scroll(before.scroll);
    rerender(<ChatMessageStream key="new" messages={messages}>{messages.map(m => <article data-chat-message-id={m.id} key={m.id}>{m.text}</article>)}</ChatMessageStream>);
    const after = geometry(container); after.resizeTo(1800);
    expect(after.scroll.scrollTop).toBe(1500);
  });
  it("保存阅读位置时仍跟随底部新消息，阅读历史时不抢滚动，返回 Chat 恢复原位置", () => {
    const first = render(<Preview scrollKey="chat-read-position" />);
    const initial = geometry(first.container);
    initial.resizeTo(1800);
    expect(initial.scroll.scrollTop).toBe(1500);
    first.rerender(<Preview extra scrollKey="chat-read-position" />);
    initial.resizeTo(2300);
    expect(initial.scroll.scrollTop).toBe(2000);
    initial.scroll.scrollTop = 440;
    fireEvent.scroll(initial.scroll); flushScrollFrame();
    first.rerender(<Preview scrollKey="chat-read-position" />);
    initial.resizeTo(2600);
    expect(initial.scroll.scrollTop).toBe(440);
    first.unmount();
    expect(window.sessionStorage.getItem("chat-read-position")).toBe("440");
    const returned = render(<Preview scrollKey="chat-read-position" />);
    const restored = geometry(returned.container);
    expect(restored.scroll.scrollTop).toBe(440);
  });
  it("恢复底部位置后继续跟随新回复，历史阅读位置仍保留", () => {
    const view = render(<Preview scrollKey="earlier" />);
    const { scroll, resizeTo } = geometry(view.container);
    resizeTo(1800);
    scroll.scrollTop = 100; fireEvent.scroll(scroll); flushScrollFrame();
    window.sessionStorage.setItem("returned-at-bottom", "1500");
    view.rerender(<Preview scrollKey="returned-at-bottom" />);
    expect(scroll.scrollTop).toBe(1500);
    view.rerender(<Preview extra scrollKey="returned-at-bottom" />);
    resizeTo(2300);
    expect(scroll.scrollTop).toBe(2000);
  });
});

it.each([false, true])("后台标签收到消息变化不测量或滚动，激活后保留正文并恢复阅读状态（跟随最新=%s）", async following => {
  function Frame({ inactive, updated = false }: { inactive: boolean; updated?: boolean }) {
    const items = updated ? [...messages, { id: "latest", role: "assistant" as const, text: "后台收到的新回复" }] : messages;
    return <><button>当前会话标签</button><InteractionScope blocked={inactive}><section hidden={inactive}>
      <ChatMessageStream messages={items} scrollKey="kept-thread">{items.map(message => <article data-chat-message-id={message.id} key={message.id}>{message.text}</article>)}</ChatMessageStream>
      <textarea aria-label="保留的标签草稿" />
    </section></InteractionScope></>;
  }
  const view = render(<Frame inactive={false} />); const user = userEvent.setup();
  const { scroll, measured, written, resizeTo } = geometry(view.container); resizeTo(1800);
  if (!following) { scroll.scrollTop = 440; fireEvent.scroll(scroll); flushScrollFrame(); }
  const article = view.container.querySelector('[data-chat-message-id="message-0"]');
  const draft = screen.getByRole("textbox", { name: "保留的标签草稿" });
  await user.type(draft, "保留输入");
  const tab = screen.getByRole("button", { name: "当前会话标签" }); await user.click(tab);
  const beforePause = disconnections;
  view.rerender(<Frame inactive />);
  expect(disconnections).toBeGreaterThan(beforePause);
  const pausedObservations = observations;
  measured.mockClear(); written.mockClear();
  view.rerender(<Frame inactive updated />);
  resizeTo(2300);
  expect(observations).toBe(pausedObservations);
  expect(measured).not.toHaveBeenCalled();
  expect(written).not.toHaveBeenCalled();
  expect(scroll.scrollTop).toBe(following ? 1500 : 440);
  expect(document.activeElement).toBe(tab);
  view.rerender(<Frame inactive={false} updated />);
  expect(observations).toBeGreaterThan(pausedObservations);
  if (following) expect(measured).not.toHaveBeenCalled();
  else expect(measured).toHaveBeenCalled();
  expect(view.container.querySelector('[data-slot="chat-message-scroll"]')).toBe(scroll);
  expect(view.container.querySelector('[data-chat-message-id="message-0"]')).toBe(article);
  expect(screen.getByRole("textbox", { name: "保留的标签草稿" })).toBe(draft);
  expect((draft as HTMLTextAreaElement).value).toBe("保留输入");
  expect(scroll.scrollTop).toBe(following ? 2000 : 440);
  expect(document.activeElement).toBe(tab);
});

it("后台标签的来源定位和搜索请求不测量、滚动或抢走当前标签焦点", async () => {
  function Frame({ inactive, requested = false }: { inactive: boolean; requested?: boolean }) {
    return <><button>正在查看的主会话</button><InteractionScope blocked={inactive}><section hidden={inactive}>
      <ChatMessageStream messages={messages} scrollKey="deferred-source" focusMessageId={requested ? "message-1" : undefined} searchRequest={requested ? 1 : 0}>
        {messages.map(message => <article tabIndex={-1} data-chat-message-id={message.id} key={message.id}>{message.text}</article>)}
      </ChatMessageStream>
    </section></InteractionScope></>;
  }
  const view = render(<Frame inactive={false} />); const user = userEvent.setup();
  const { scroll, measured, written, resizeTo } = geometry(view.container); resizeTo(1800);
  const tab = screen.getByRole("button", { name: "正在查看的主会话" }); await user.click(tab);
  view.rerender(<Frame inactive />); measured.mockClear(); written.mockClear();
  view.rerender(<Frame inactive requested />);
  expect(measured).not.toHaveBeenCalled(); expect(written).not.toHaveBeenCalled();
  expect(scroll.scrollTop).toBe(1500);
  expect(document.activeElement).toBe(tab);
  expect(view.container.querySelector('input[aria-label="搜索消息"]')).toBeNull();
  view.rerender(<Frame inactive={false} requested />);
  expect(measured).toHaveBeenCalled(); expect(written).toHaveBeenCalled();
  expect(scroll.scrollTop).toBeLessThan(1500);
});

it("搜索已加载正文并循环定位，连续输入保留焦点，关闭回焦", async () => {
  const user = userEvent.setup();
  const { container } = render(<Preview scrollKey="search" />);
  const { scroll, resizeTo } = geometry(container); resizeTo(1800);
  await user.click(screen.getByRole("button", { name: "搜索消息" }));
  const input = screen.getByRole("textbox", { name: "搜索消息" });
  await user.keyboard("真实消息");
  expect(document.activeElement).toBe(input);
  await user.keyboard("{Enter}");
  expect(container.querySelector('[data-chat-message-id="message-0"]')?.getAttribute("data-search-current")).toBe("true");
  expect(scroll.scrollTop).toBe(0);
  await user.keyboard("{Shift>}{Enter}{/Shift}");
  expect(container.querySelector('[data-chat-message-id="message-3"]')?.getAttribute("data-search-current")).toBe("true");
  await user.click(screen.getByRole("button", { name: "下一条结果" }));
  expect(container.querySelector('[data-chat-message-id="message-0"]')?.getAttribute("data-search-current")).toBe("true");
  await user.click(screen.getByRole("button", { name: "上一条结果" }));
  expect(container.querySelector('[data-chat-message-id="message-3"]')?.getAttribute("data-search-current")).toBe("true");
  expect(container.querySelectorAll("article")).toHaveLength(4);
  await user.keyboard("{Escape}");
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "搜索消息" }));
});

it("空搜索结果禁用跳转，并说明仅搜索已加载消息", async () => {
  const user = userEvent.setup(); render(<Preview />);
  await user.click(screen.getByRole("button", { name: "搜索消息" }));
  const input = screen.getByPlaceholderText("搜索已加载的消息");
  await user.type(input, "不存在的内容");
  expect(screen.getByRole("button", { name: "上一条结果" })).toHaveProperty("disabled", true);
  expect(screen.getByRole("button", { name: "下一条结果" })).toHaveProperty("disabled", true);
  await user.keyboard("{Escape}");
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "搜索消息" }));
});

it("按消息 ID 定位并保留深链标记，切换作用域清理搜索", async () => {
  const user = userEvent.setup();
  const renderStream = (key: string, request = 0) => <ChatMessageStream messages={messages} scrollKey={key} searchRequest={request}><article data-chat-message-id="extra">extra</article>{messages.map(m => <article data-chat-message-id={m.id} aria-current={m.id === "message-1" ? "location" : undefined} key={m.id}>{m.text}</article>)}</ChatMessageStream>;
  const { container, rerender } = render(renderStream("a"));
  geometry(container).resizeTo(1800);
  rerender(renderStream("a", 1));
  const input = screen.getByRole("textbox", { name: "搜索消息" });
  await user.type(input, " 真实消息 1 ");
  fireEvent.keyDown(input, { key: "Enter", isComposing: true });
  expect(container.querySelector('[data-chat-message-id="message-1"]')?.getAttribute("data-search-current")).toBeNull();
  await user.keyboard("{Enter}");
  expect(container.querySelector('[data-chat-message-id="message-1"]')?.getAttribute("data-search-current")).toBe("true");
  await user.keyboard("{Escape}");
  expect(container.querySelector('[data-chat-message-id="message-1"]')?.getAttribute("aria-current")).toBe("location");
  rerender(renderStream("b", 1));
  expect(screen.queryByRole("textbox", { name: "搜索消息" })).toBeNull();
});


it("500条历史的同帧scroll只二分测量一次，存储节流且pagehide保存最后位置", () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const items = Array.from({ length: 500 }, (_, index) => ({ id: `budget-${index}`, role: "assistant" as const, text: `正文 ${index}` }));
  const view = render(<ChatMessageStream messages={items} scrollKey="budget">{items.map(item => <article key={item.id} data-chat-message-id={item.id}>{item.text}</article>)}</ChatMessageStream>);
  const scroll = view.container.querySelector<HTMLElement>('[data-slot="chat-message-scroll"]')!;
  let top = 0;
  Object.defineProperties(scroll, { scrollHeight: { configurable: true, value: 50_000 }, clientHeight: { configurable: true, value: 600 }, scrollTop: { configurable: true, get: () => top, set: value => { top = value; } } });
  const measured = vi.fn();
  vi.spyOn(scroll, "getBoundingClientRect").mockReturnValue({ top: 0 } as DOMRect);
  [...scroll.querySelectorAll<HTMLElement>("article")].forEach((node, index) => vi.spyOn(node, "getBoundingClientRect").mockImplementation(() => { measured(); return { top: index * 100 - top } as DOMRect; }));
  const stored = vi.spyOn(Object.getPrototypeOf(window.sessionStorage), "setItem");
  for (let index = 0; index < 100; index++) { scroll.scrollTop = 20_000 + index; fireEvent.scroll(scroll); }
  expect(measured).not.toHaveBeenCalled();
  expect(stored).not.toHaveBeenCalled();
  expect(frames.size).toBe(1);
  flushScrollFrame();
  expect(measured.mock.calls.length).toBeLessThanOrEqual(10);
  expect(screen.getByRole("slider").getAttribute("aria-valuenow")).toBe("201");
  act(() => vi.advanceTimersByTime(200));
  expect(stored).toHaveBeenCalledTimes(1);
  expect(window.sessionStorage.getItem("budget")).toBe("20099");
  scroll.scrollTop = 30_123; fireEvent.scroll(scroll);
  act(() => window.dispatchEvent(new Event("pagehide")));
  expect(window.sessionStorage.getItem("budget")).toBe("30123");
  view.unmount();
  expect(frames.size).toBe(0);
});


it("来源正文晚于窗口外壳挂载时，聚焦真实消息后立即停止观察DOM", async () => {
  let show!: () => void;
  const disconnect = vi.spyOn(MutationObserver.prototype, "disconnect");
  const observe = vi.spyOn(MutationObserver.prototype, "observe");
  function DelayedMessage() {
    const [ready, setReady] = useState(false);
    show = () => setReady(true);
    const viewport = useContext(ChatHistoryViewportContext);
    useLayoutEffect(() => viewport?.register({ reveal: () => true, current: () => "target" }), [viewport]);
    return <div data-chat-window-id="target">{ready && <article data-chat-message-id="target" tabIndex={-1}>稍后提交的真实正文</article>}</div>;
  }
  const view = render(<ChatMessageStream scrollKey="delayed" focusMessageId="target" messages={[{ id: "target", role: "assistant", text: "正文" }]}><DelayedMessage /></ChatMessageStream>);
  expect(document.activeElement).not.toBe(view.container.querySelector('[data-chat-window-id="target"]'));
  expect(observe).toHaveBeenCalledWith(view.container.querySelector('[data-slot="chat-message-content"]'), { childList: true, subtree: true });
  await act(async () => show());
  expect(document.activeElement).toBe(screen.getByText("稍后提交的真实正文"));
  expect(disconnect).toHaveBeenCalledTimes(1);
  view.rerender(<ChatMessageStream scrollKey="next" focusMessageId="missing" messages={[{ id: "missing", role: "assistant", text: "未完成的定位" }]}><DelayedMessage /></ChatMessageStream>);
  expect(observe).toHaveBeenCalledTimes(2);
  view.unmount();
  expect(disconnect).toHaveBeenCalledTimes(2);
});


it("命令式定位同步提交正文时也不会错过挂载，完成后断开观察器", async () => {
  const disconnect = vi.spyOn(MutationObserver.prototype, "disconnect");
  function SynchronousMessage() {
    const [ready, setReady] = useState(false);
    const viewport = useContext(ChatHistoryViewportContext);
    useLayoutEffect(() => viewport?.register({ reveal: () => { flushSync(() => setReady(true)); return true; }, current: () => "target" }), [viewport]);
    return <div data-chat-window-id="target">{ready && <article data-chat-message-id="target" tabIndex={-1}>同步提交的真实正文</article>}</div>;
  }
  const view = render(<ChatMessageStream messages={[{ id: "target", role: "assistant", text: "正文" }]}><SynchronousMessage /></ChatMessageStream>);
  await act(async () => view.container.querySelector('[data-slot="chat-message-scroll"]')!.dispatchEvent(new CustomEvent("chat-locate-message", { detail: "target" })));
  expect(document.activeElement).toBe(screen.getByText("同步提交的真实正文"));
  expect(disconnect).toHaveBeenCalledTimes(1);
});

it("messages 引用不变仅 children 变化重渲染时，不重建 ResizeObserver", () => {
  const view = render(
    <ChatMessageStream messages={messages} scrollKey="stable-observer">
      {messages.map(m => <article data-chat-message-id={m.id} key={m.id}>{m.text}</article>)}
    </ChatMessageStream>,
  );
  const initialObservations = observations;
  const initialDisconnections = disconnections;
  expect(initialObservations).toBeGreaterThan(0);

  view.rerender(
    <ChatMessageStream messages={messages} scrollKey="stable-observer">
      {messages.map(m => <article data-chat-message-id={m.id} key={m.id}>{`${m.text}-rerendered`}</article>)}
    </ChatMessageStream>,
  );

  expect(disconnections).toBe(initialDisconnections);
  expect(observations).toBe(initialObservations);
});

it("流式增量更新同一消息 ID 时跳过重复 querySelectorAll 与写后 clientHeight 回读，新增 ID 时重新扫描", () => {
  function Stream({ list, scrollKey = "stream-opt" }: { list: Array<{ id: string; role: "user" | "assistant"; text: string }>; scrollKey?: string }) {
    return <ChatMessageStream messages={list} scrollKey={scrollKey}>
      {list.map(m => <article data-chat-message-id={m.id} key={m.id}>{m.text}</article>)}
    </ChatMessageStream>;
  }
  const initial = [
    { id: "m1", role: "user" as const, text: "问" },
    { id: "m2", role: "assistant" as const, text: "第一段" },
  ];
  const view = render(<Stream list={initial} />);
  const scroll = view.container.querySelector<HTMLElement>('[data-slot="chat-message-scroll"]')!;
  let top = 0;
  const readClientHeight = vi.fn(() => 300);
  Object.defineProperties(scroll, {
    scrollHeight: { configurable: true, get: () => 1800 },
    clientHeight: { configurable: true, get: readClientHeight },
    scrollTop: { configurable: true, get: () => top, set: value => { top = Math.max(0, Math.min(value, 1500)); } },
  });
  const querySpy = vi.spyOn(scroll, "querySelectorAll");
  readClientHeight.mockClear();

  view.rerender(<Stream list={[initial[0]!, { id: "m2", role: "assistant", text: "第一段\n追加流式内容" }]} />);
  expect(querySpy).not.toHaveBeenCalled();
  expect(readClientHeight).not.toHaveBeenCalled();
  expect(top).toBe(1500);

  view.rerender(<Stream list={[...initial, { id: "m3", role: "user", text: "追问" }]} />);
  expect(querySpy).toHaveBeenCalledTimes(1);
});

it("指定 assistantLabel 时消息大纲导航按该名称标注助手条目并随属性更新", () => {
  const list = [
    { id: "u1", role: "user" as const, text: "提问" },
    { id: "a1", role: "assistant" as const, text: "SkyBot 回答" },
  ];
  const view = render(
    <ChatMessageStream messages={list} assistantLabel="SkyBot">
      {list.map(m => <article data-chat-message-id={m.id} key={m.id}>{m.text}</article>)}
    </ChatMessageStream>,
  );
  const slider = screen.getByRole("slider", { name: "会话消息导航" });
  expect(slider.getAttribute("aria-valuetext")).toContain("SkyBot");
  view.rerender(
    <ChatMessageStream messages={list}>
      {list.map(m => <article data-chat-message-id={m.id} key={m.id}>{m.text}</article>)}
    </ChatMessageStream>,
  );
  expect(screen.getByRole("slider", { name: "会话消息导航" }).getAttribute("aria-valuetext")).toContain("助手");
});
