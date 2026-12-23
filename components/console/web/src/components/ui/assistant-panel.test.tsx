/** @vitest-environment jsdom */
import { useRef } from "react";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AssistantPanel } from "./assistant-panel";

let availableWidth = 1200;
let resize: () => void;
function Harness({ portalContainer }: { portalContainer?: HTMLElement }) {
  const triggerRef = useRef<HTMLButtonElement>(null);
  return <div data-slot="product-shell"><aside data-slot="role-shell-context-sidebar" />
    <AssistantPanel open onOpenChange={() => undefined} triggerRef={triggerRef} portalContainer={portalContainer}
      trigger={<button ref={triggerRef}>打开助手</button>}><textarea aria-label="助手草稿" defaultValue="保留草稿" /></AssistantPanel>
  </div>;
}
beforeEach(() => {
  localStorage.clear(); availableWidth = 1200;
  vi.stubGlobal("ResizeObserver", class {
    constructor(callback: () => void) { resize = callback; }
    observe() {} disconnect() {}
  });
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const width = this.dataset.slot === "product-shell" ? availableWidth + 240 : this.dataset.slot === "role-shell-context-sidebar" ? 240 : this.dataset.slot === "global-assistant" ? Math.min(Number(localStorage.getItem("fusion-assistant-panel-width")) || 448, availableWidth * 0.4) : 0;
    return { x: 0, y: 0, width, height: 900, top: 0, left: 0, right: width, bottom: 900, toJSON() {} };
  });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });
describe("AssistantPanel 宽度", () => {
  it("提供可调分隔线，键盘扩大到工作区40%后不能越界", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator", { name: "调整助手宽度" });
    expect(separator.getAttribute("aria-valuenow")).toBe("448");
    expect(separator.getAttribute("aria-valuemax")).toBe("480");
    fireEvent.keyDown(separator, { key: "ArrowLeft" });
    expect(separator.getAttribute("aria-valuenow")).toBe("464");
    fireEvent.keyDown(separator, { key: "End" });
    fireEvent.keyDown(separator, { key: "ArrowLeft" });
    expect(separator.getAttribute("aria-valuenow")).toBe("480");
    expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("480");
    fireEvent.keyDown(separator, { key: "Home" });
    expect(separator.getAttribute("aria-valuenow")).toBe("280");
    fireEvent.doubleClick(separator);
    expect(separator.getAttribute("aria-valuenow")).toBe("448");
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("保留草稿");
  });
  it("拖拽从当前实际宽度开始，取消和卸载都清理拖动态", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator");
    fireEvent.pointerDown(separator, { button: 0, clientX: 800 });
    fireEvent.pointerMove(separator, { clientX: 900, buttons: 1 });
    expect(separator.getAttribute("aria-valuenow")).toBe("348");
    fireEvent.pointerCancel(separator);
    expect(document.body.classList.contains("select-none")).toBe(false);
    expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("348");
    fireEvent.pointerDown(separator, { button: 0, clientX: 900 });
    cleanup();
    expect(document.body.classList.contains("cursor-col-resize")).toBe(false);
  });
  it("捕获失败时在手柄外释放并结算终点", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator");
    fireEvent.pointerDown(separator, { button: 0, pointerId: 7, clientX: 800 });
    fireEvent.pointerUp(document.body, { pointerId: 7, clientX: 900 });
    expect(separator.getAttribute("aria-valuenow")).toBe("348");
    expect(separator.getAttribute("data-state")).toBe("idle");
    expect(document.body.classList.contains("select-none")).toBe(false);
    expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("348");
    fireEvent.pointerMove(document.body, { pointerId: 7, clientX: 950, buttons: 0 });
    expect(separator.getAttribute("aria-valuenow")).toBe("348");
  });
  it("失去捕获后仍接住被目标阻止冒泡的释放", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator");
    const target = document.createElement("div");
    target.addEventListener("pointerup", event => event.stopPropagation());
    document.body.append(target);
    try {
      fireEvent.pointerDown(separator, { button: 0, pointerId: 7, clientX: 800 });
      fireEvent.lostPointerCapture(separator, { pointerId: 7 });
      fireEvent.pointerUp(target, { pointerId: 7, clientX: 900 });
      expect(separator.getAttribute("aria-valuenow")).toBe("348");
      expect(separator.getAttribute("data-state")).toBe("idle");
      expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("348");
    } finally { target.remove(); }
  });
  it.each([[0, "480"], [1200, "280"]])("无移动事件时终点 %i 受宽度边界约束", (clientX, expected) => {
    render(<Harness />);
    const separator = screen.getByRole("separator");
    fireEvent.pointerDown(separator, { button: 0, pointerId: 7, clientX: 800 });
    fireEvent.pointerUp(document.body, { pointerId: 7, clientX });
    expect(separator.getAttribute("aria-valuenow")).toBe(expected);
    expect(localStorage.getItem("fusion-assistant-panel-width")).toBe(expected);
  });
  it("忽略其他指针，并在按钮释放时停止而不跳转", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator");
    fireEvent.pointerDown(separator, { button: 0, pointerId: 7, clientX: 800 });
    fireEvent.pointerMove(document.body, { pointerId: 8, clientX: 1000, buttons: 1 });
    fireEvent.pointerUp(document.body, { pointerId: 8, clientX: 1000 });
    expect(separator.getAttribute("aria-valuenow")).toBe("448");
    expect(separator.getAttribute("data-state")).toBe("dragging");
    fireEvent.pointerMove(document.body, { pointerId: 7, clientX: 900, buttons: 1 });
    fireEvent.pointerMove(document.body, { pointerId: 7, clientX: 1100, buttons: 0 });
    expect(separator.getAttribute("aria-valuenow")).toBe("348");
    expect(separator.getAttribute("data-state")).toBe("idle");
    expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("348");
  });
  it.each(["blur", "cancel"])("%s 停止并保存已有变更，不使用取消坐标", stop => {
    render(<Harness />);
    const separator = screen.getByRole("separator");
    fireEvent.pointerDown(separator, { button: 0, pointerId: 7, clientX: 800 });
    fireEvent.pointerMove(document.body, { pointerId: 7, clientX: 900, buttons: 1 });
    if (stop === "blur") fireEvent.blur(window);
    else fireEvent.pointerCancel(document.body, { pointerId: 7, clientX: 1100 });
    expect(separator.getAttribute("aria-valuenow")).toBe("348");
    expect(separator.getAttribute("data-state")).toBe("idle");
    expect(document.body.classList.contains("select-none")).toBe(false);
    expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("348");
  });
  it("卸载后窗口事件不再持久化", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator");
    fireEvent.pointerDown(separator, { button: 0, pointerId: 7, clientX: 800 });
    cleanup();
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    fireEvent.pointerMove(document.body, { pointerId: 7, clientX: 900, buttons: 1 });
    fireEvent.pointerUp(document.body, { pointerId: 7, clientX: 900 });
    expect(setItem).not.toHaveBeenCalled();
    expect(document.body.classList.contains("select-none")).toBe(false);
  });
  it("旧宽偏好随窗口收敛但不被覆盖，窗口放大后恢复", () => {
    localStorage.setItem("fusion-assistant-panel-width", "800");
    render(<Harness />);
    const separator = screen.getByRole("separator");
    expect(separator.getAttribute("aria-valuenow")).toBe("480");
    availableWidth = 600;
    fireEvent(window, new Event("resize"));
    expect(separator.getAttribute("aria-valuenow")).toBe("240");
    expect(separator.getAttribute("aria-valuemin")).toBe("240");
    expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("800");
    availableWidth = 2400;
    fireEvent(window, new Event("resize"));
    expect(separator.getAttribute("aria-valuenow")).toBe("800");
  });
  it("缩窗后点击手柄而未调整宽度，不覆盖较宽偏好", () => {
    localStorage.setItem("fusion-assistant-panel-width", "800");
    render(<Harness />);
    const separator = screen.getByRole("separator");
    for (const stop of ["pointerUp", "pointerCancel"] as const) {
      fireEvent.pointerDown(separator, { button: 0, clientX: 800 });
      fireEvent.pointerMove(separator, { clientX: 800, buttons: 1 });
      fireEvent[stop](separator, { clientX: 800 });
      expect(localStorage.getItem("fusion-assistant-panel-width")).toBe("800");
    }
    availableWidth = 2400;
    fireEvent(window, new Event("resize"));
    expect(separator.getAttribute("aria-valuenow")).toBe("800");
  });
  it("左栏改变宽度和 Portal 助写使用同一上限", () => {
    const host = document.createElement("div"); document.body.append(host);
    render(<Harness portalContainer={host} />);
    expect(screen.getByRole("separator").getAttribute("aria-valuemax")).toBe("480");
    availableWidth = 1000;
    act(() => resize());
    expect(screen.getByRole("separator").getAttribute("aria-valuemax")).toBe("400");
    cleanup(); host.remove();
  });
  it.each(["NaN", "Infinity", "-1"])("非法偏好 %s 使用默认宽度", value => {
    localStorage.setItem("fusion-assistant-panel-width", value);
    render(<Harness />);
    expect(screen.getByRole("separator").getAttribute("aria-valuenow")).toBe("448");
  });
  it("双栏导航展开或收起时同时扣除主功能栏与上下文侧栏宽度", () => {
    let railWidth = 56;
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const width = this.dataset.slot === "primary-rail"
        ? railWidth
        : this.dataset.slot === "role-shell-context-sidebar"
          ? 240
          : this.dataset.slot === "product-shell"
            ? 1000 + 240 + railWidth
            : 0;
      return { x: 0, y: 0, width, height: 900, top: 0, left: 0, right: width, bottom: 900, toJSON() {} } as DOMRect;
    });
    function DualRailHarness() {
      const triggerRef = useRef<HTMLButtonElement>(null);
      return (
        <div data-slot="product-shell">
          <aside data-slot="primary-rail" />
          <aside data-slot="role-shell-context-sidebar" />
          <AssistantPanel open onOpenChange={() => undefined} triggerRef={triggerRef} trigger={<button ref={triggerRef}>打开助手</button>}>
            <textarea aria-label="助手草稿" />
          </AssistantPanel>
        </div>
      );
    }
    render(<DualRailHarness />);
    expect(screen.getByRole("separator").getAttribute("aria-valuemax")).toBe("400");
    railWidth = 192;
    act(() => resize());
    expect(screen.getByRole("separator").getAttribute("aria-valuemax")).toBe("400");
  });
});
