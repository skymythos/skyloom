/** @vitest-environment jsdom */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ShellSidebarResizer, useShellSidebarWidth } from "./shell-sidebar-resizer";

function Harness() {
  const sidebar = useShellSidebarWidth();
  return <div data-testid="shell" data-width={sidebar.style["--shell-sidebar-width"]}><aside><ShellSidebarResizer width={sidebar.width} onWidthChange={sidebar.setWidth} en={false} /></aside></div>;
}

describe("ShellSidebarResizer", () => {
  beforeEach(() => window.localStorage.clear());
  afterEach(cleanup);

  it("键盘调整宽度并限制在边界内，双击恢复默认", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator", { name: "调整侧边栏宽度" });
    expect(separator.getAttribute("aria-valuenow")).toBe("240");
    fireEvent.keyDown(separator, { key: "ArrowRight" });
    expect(separator.getAttribute("aria-valuenow")).toBe("256");
    expect(window.localStorage.getItem("fusion-shell-sidebar-width")).toBe("256");
    fireEvent.keyDown(separator, { key: "End" });
    expect(separator.getAttribute("aria-valuenow")).toBe("440");
    fireEvent.keyDown(separator, { key: "ArrowRight", shiftKey: true });
    expect(separator.getAttribute("aria-valuenow")).toBe("440");
    fireEvent.keyDown(separator, { key: "Home" });
    expect(separator.getAttribute("aria-valuenow")).toBe("240");
    fireEvent.doubleClick(separator);
    expect(screen.getByTestId("shell").dataset.width).toBe("240px");
  });

  it("拖拽按指针位移改变宽度，松开后持久化并在刷新后恢复", () => {
    render(<Harness />);
    const separator = screen.getByRole("separator", { name: "调整侧边栏宽度" });
    fireEvent.pointerDown(separator, { button: 0, clientX: 240 });
    fireEvent.pointerMove(separator, { clientX: 320 });
    expect(separator.getAttribute("data-state")).toBe("dragging");
    expect(window.localStorage.getItem("fusion-shell-sidebar-width")).toBeNull();
    fireEvent.pointerUp(separator);
    expect(window.localStorage.getItem("fusion-shell-sidebar-width")).toBe("320");
    expect(document.body.classList.contains("select-none")).toBe(false);
    cleanup();
    render(<Harness />);
    expect(screen.getByRole("separator").getAttribute("aria-valuenow")).toBe("320");
  });
  it.each([160, 208, 239])("旧偏好 %ipx 不能低于 SkyBot 默认宽度", width => {
    window.localStorage.setItem("fusion-shell-sidebar-width", String(width));
    render(<Harness />);
    const separator = screen.getByRole("separator");
    expect(separator.getAttribute("aria-valuemin")).toBe("240");
    expect(separator.getAttribute("aria-valuenow")).toBe("240");
    fireEvent.keyDown(separator, { key: "ArrowLeft" });
    expect(separator.getAttribute("aria-valuenow")).toBe("240");
    expect(window.localStorage.getItem("fusion-shell-sidebar-width")).toBe("240");
  });

});
