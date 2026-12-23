// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ResizableSplitPane, splitBounds } from "./resizable-split-pane";

afterEach(() => { cleanup(); vi.restoreAllMocks(); window.localStorage.clear(); vi.unstubAllGlobals(); });

describe("ResizableSplitPane", () => {
  it("存储被禁止时仍可渲染、键盘调整与结束拖动，并释放监听器", () => {
    vi.spyOn(window, "localStorage", "get").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    const view = render(<ResizableSplitPane storageKey="denied" defaultLeftPercent={50} left={<input aria-label="草稿" defaultValue="保留草稿" />} right={<div>详情</div>} />);
    const separator = screen.getByRole("separator");
    fireEvent.keyDown(separator, { key: "ArrowRight" });
    expect(separator.getAttribute("aria-valuenow")).toBe("52");
    const root = view.container.querySelector('[data-slot="resizable-split-pane"]') as HTMLDivElement;
    root.getBoundingClientRect = () => ({ left: 0, width: 1000 } as DOMRect);
    fireEvent.pointerDown(separator, { button: 0, clientX: 500, pointerId: 1 });
    fireEvent.pointerMove(window, { clientX: 550, pointerId: 1 });
    fireEvent.pointerUp(window, { pointerId: 1 });
    expect(document.body.classList.contains("select-none")).toBe(false);
    expect(separator.getAttribute("aria-valuenow")).toBe("55");
    fireEvent.pointerMove(window, { clientX: 900, pointerId: 1 });
    expect(separator.getAttribute("aria-valuenow")).toBe("55");
    expect((screen.getByRole("textbox", { name: "草稿" }) as HTMLInputElement).value).toBe("保留草稿");
    view.unmount();
  });

  it("配额不足时调整与重置只更新当前面板", () => {
    vi.spyOn(Object.getPrototypeOf(window.localStorage), "setItem").mockImplementation(() => { throw new DOMException("Full", "QuotaExceededError"); });
    render(<ResizableSplitPane storageKey="full" defaultLeftPercent={50} left={<div>会话</div>} right={<div>详情</div>} />);
    const separator = screen.getByRole("separator");
    fireEvent.keyDown(separator, { key: "ArrowRight" });
    expect(separator.getAttribute("aria-valuenow")).toBe("52");
    fireEvent.doubleClick(separator);
    expect(separator.getAttribute("aria-valuenow")).toBe("50");
  });
  it("primary and secondary presentation hide inactive controls without replacing their DOM", () => {
    const content = { left: <input aria-label="Conversation draft" defaultValue="keep this draft" />, right: <input aria-label="Detail query" defaultValue="cargo" /> };
    const view = render(<ResizableSplitPane {...content} layout="stacked" storageKey="detail-presentation" defaultLeftPercent={58} presentation="split" />);
    const draft = screen.getByRole("textbox", { name: "Conversation draft" });
    const query = screen.getByRole("textbox", { name: "Detail query" });
    view.rerender(<ResizableSplitPane {...content} layout="stacked" storageKey="detail-presentation" defaultLeftPercent={58} presentation="primary" />);
    expect(screen.queryByRole("textbox", { name: "Detail query" })).toBeNull();
    expect(screen.queryByRole("separator")).toBeNull();
    expect(screen.getByRole("textbox", { name: "Conversation draft" })).toBe(draft);
    view.rerender(<ResizableSplitPane {...content} layout="stacked" storageKey="detail-presentation" defaultLeftPercent={58} presentation="secondary" />);
    expect(screen.queryByRole("textbox", { name: "Conversation draft" })).toBeNull();
    expect(screen.getByRole("textbox", { name: "Detail query" })).toBe(query);
    view.rerender(<ResizableSplitPane {...content} layout="stacked" storageKey="detail-presentation" defaultLeftPercent={58} presentation="split" />);
    expect(screen.getByRole("textbox", { name: "Conversation draft" })).toBe(draft);
    expect((draft as HTMLInputElement).value).toBe("keep this draft");
    expect(screen.getByRole("separator")).toBeTruthy();
  });

  it("renders a real three-column desktop grid for the two panes and divider", () => {
    const view = render(<ResizableSplitPane storageKey="layout-test" defaultLeftPercent={70} left={<div>Session</div>} right={<div>Progress</div>} />);
    const root = view.container.querySelector('[data-slot="resizable-split-pane"]');

    expect(root?.getAttribute("data-slot")).toBe("resizable-split-pane");
    expect(root?.children).toHaveLength(3);
    expect(root?.children[0]?.getAttribute("data-slot")).toBe("split-pane-left");
    expect(root?.children[1]?.getAttribute("data-slot")).toBe("split-pane-divider");
    expect(root?.children[2]?.getAttribute("data-slot")).toBe("split-pane-right");
  });

  it("supports keyboard resizing, reset and persisted width", () => {
    const view = render(<ResizableSplitPane storageKey="split-test" defaultLeftPercent={52} left={<div>Session</div>} right={<div>WorkNode</div>} />);
    const separator = screen.getByRole("separator", { name: /Agent Session/ });

    fireEvent.keyDown(separator, { key: "ArrowRight" });
    expect(separator.getAttribute("aria-valuenow")).toBe("54");
    expect(window.localStorage.getItem("split-test")).toBe("54.00");

    fireEvent.doubleClick(separator);
    expect(separator.getAttribute("aria-valuenow")).toBe("52");
    expect(window.localStorage.getItem("split-test")).toBe("52.00");

    view.unmount();
    window.localStorage.setItem("split-test", "61.25");
    render(<ResizableSplitPane storageKey="split-test" defaultLeftPercent={52} left={<div>Session</div>} right={<div>WorkNode</div>} />);
    expect(screen.getByRole("separator").getAttribute("aria-valuenow")).toBe("61");
  });

  it("目录拖动和键盘始终受 40% 上限约束，结束拖动保存比例", () => {
    const view = render(<ResizableSplitPane layout="stacked" storageKey="tree" defaultLeftPercent={20} minLeftPixels={180} minRightPixels={240} maxLeftPercent={40} left={<div>目录</div>} right={<div>正文</div>} />);
    const root = view.container.querySelector('[data-slot="resizable-split-pane"]') as HTMLDivElement;
    root.getBoundingClientRect = () => ({ left: 100, width: 1000 } as DOMRect);
    const separator = screen.getByRole("separator");
    fireEvent.pointerDown(separator, { button: 0, clientX: 300, pointerId: 1 });
    fireEvent.pointerMove(window, { clientX: 2000, pointerId: 1 });
    expect(separator.getAttribute("aria-valuenow")).toBe("40");
    fireEvent.pointerUp(window, { pointerId: 1 });
    expect(window.localStorage.getItem("tree")).toBe("40.00");
    expect(document.body.classList.contains("select-none")).toBe(false);
    fireEvent.keyDown(separator, { key: "ArrowRight" });
    expect(separator.getAttribute("aria-valuenow")).toBe("40");
    fireEvent.keyDown(separator, { key: "Home" });
    expect(separator.getAttribute("aria-valuenow")).toBe("18");
    fireEvent.keyDown(separator, { key: "End" });
    expect(separator.getAttribute("aria-valuenow")).toBe("40");
    fireEvent.doubleClick(separator);
    expect(separator.getAttribute("aria-valuenow")).toBe("20");
    expect(splitBounds(300, 180, 240, 0, 40).max).toBeLessThanOrEqual(40);
  });

  it("keeps both panes usable at normal desktop widths", () => {
    const bounds = splitBounds(1440, 460, 420);
    expect(bounds.min).toBeGreaterThan(31);
    expect(bounds.max).toBeLessThan(72);
    expect(bounds.min).toBeLessThan(bounds.max);
  });

  it("combines percentage limits with pixel safety as the viewport changes", () => {
    expect(splitBounds(2000, 460, 180, 70, 90)).toEqual({ min: 70, max: 90 });
    const narrower = splitBounds(1200, 460, 180, 70, 90);
    expect(narrower.min).toBe(70);
    expect(narrower.max).toBeCloseTo(84.25);
  });

  it("restores the preferred ratio after a temporarily narrow viewport", () => {
    let notifyResize = () => {};
    vi.stubGlobal("ResizeObserver", class {
      constructor(callback: ResizeObserverCallback) { notifyResize = () => callback([], this as unknown as ResizeObserver); }
      observe() {}
      disconnect() {}
      unobserve() {}
    });
    const view = render(<ResizableSplitPane storageKey="responsive-split" defaultLeftPercent={70} minLeftPixels={460} minRightPixels={420} left={<div>Session</div>} right={<div>WorkNode</div>} />);
    const root = view.container.querySelector('[data-slot="resizable-split-pane"]') as HTMLDivElement;
    let width = 700;
    root.getBoundingClientRect = () => ({ x: 0, y: 0, left: 0, right: width, top: 0, bottom: 700, width, height: 700, toJSON: () => ({}) });

    act(() => notifyResize());
    expect(screen.getByRole("separator").getAttribute("aria-valuenow")).toBe("52");
    width = 1600;
    act(() => notifyResize());
    expect(screen.getByRole("separator").getAttribute("aria-valuenow")).toBe("70");
  });

  it("clamps a persisted legacy ratio into the configured percentage range", () => {
    window.localStorage.setItem("bounded-split", "52");
    render(<ResizableSplitPane storageKey="bounded-split" defaultLeftPercent={70} minLeftPercent={70} maxLeftPercent={90} left={<div>Session</div>} right={<div>WorkNode</div>} />);
    const separator = screen.getByRole("separator");
    expect(separator.getAttribute("aria-valuenow")).toBe("70");
    expect(separator.getAttribute("aria-valuemin")).toBe("70");
    expect(separator.getAttribute("aria-valuemax")).toBe("90");
  });

  it("tracks pointer movement beyond the divider hit area", () => {
    const view = render(<ResizableSplitPane storageKey="pointer-test" defaultLeftPercent={50} left={<div>Session</div>} right={<div>WorkNode</div>} />);
    const root = view.container.querySelector('[data-slot="resizable-split-pane"]') as HTMLDivElement;
    root.getBoundingClientRect = () => ({ x: 100, y: 0, left: 100, right: 1100, top: 0, bottom: 700, width: 1000, height: 700, toJSON: () => ({}) });
    const separator = screen.getByRole("separator");

    fireEvent.pointerDown(separator, { button: 0, clientX: 595, pointerId: 1 });
    fireEvent.pointerMove(window, { clientX: 700, pointerId: 1 });
    fireEvent.pointerUp(window, { pointerId: 1 });

    expect(separator.getAttribute("aria-valuenow")).toBe("57");
    expect(Number(window.localStorage.getItem("pointer-test"))).toBeGreaterThan(56);
  });
});
