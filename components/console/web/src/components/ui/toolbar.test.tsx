// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Toolbar, ToolbarButton } from "./toolbar";

afterEach(() => {
  cleanup();
  delete (HTMLElement.prototype as HTMLElement & { focusGroup?: unknown }).focusGroup;
});

function Example({ rtl = false }: { rtl?: boolean }) {
  return <Toolbar aria-label="操作" dir={rtl ? "rtl" : "ltr"}>
    <div role="group"><ToolbarButton>一</ToolbarButton><ToolbarButton disabled>二</ToolbarButton></div>
    <div role="group"><button disabled>跳过</button><ToolbarButton>三</ToolbarButton></div>
  </Toolbar>;
}

describe("Toolbar", () => {
  it("provides a single tab stop and navigates across groups, including disabled actions", () => {
    const onClick = vi.fn();
    render(<Toolbar aria-label="操作"><ToolbarButton>一</ToolbarButton><div role="group"><button disabled>跳过</button><ToolbarButton disabled onClick={onClick}>二</ToolbarButton><ToolbarButton>三</ToolbarButton></div></Toolbar>);
    const [first, skipped, second, third] = screen.getAllByRole("button");
    expect(screen.getByRole("toolbar").getAttribute("focusgroup")).toBe("toolbar wrap");
    expect([first.tabIndex, second.tabIndex, third.tabIndex]).toEqual([0, -1, -1]);
    expect(skipped.hasAttribute("disabled")).toBe(true);
    first.focus();
    fireEvent.keyDown(first, { key: "ArrowRight" });
    expect(document.activeElement).toBe(second);
    expect(second.getAttribute("aria-disabled")).toBe("true");
    expect(second.className).toContain("t-is-disabled");
    expect(fireEvent.click(second)).toBe(false);
    expect(onClick).not.toHaveBeenCalled();
    fireEvent.keyDown(second, { key: "End" });
    expect(document.activeElement).toBe(third);
    fireEvent.keyDown(third, { key: "ArrowRight" });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(first, { key: "ArrowLeft" });
    expect(document.activeElement).toBe(third);
    fireEvent.keyDown(third, { key: "Home" });
    expect(document.activeElement).toBe(first);
    for (const key of ["Tab", "ArrowUp", "ArrowDown"]) expect(fireEvent.keyDown(first, { key })).toBe(true);
    third.focus();
    expect([first.tabIndex, second.tabIndex, third.tabIndex]).toEqual([-1, -1, 0]);
  });

  it("reverses horizontal navigation in RTL", () => {
    render(<Example rtl />);
    const first = screen.getByRole("button", { name: "一" });
    const last = screen.getByRole("button", { name: "三" });
    first.focus();
    fireEvent.keyDown(first, { key: "ArrowRight" });
    expect(document.activeElement).toBe(last);
    fireEvent.keyDown(last, { key: "ArrowLeft" });
    expect(document.activeElement).toBe(first);
  });

  it("tracks dynamic replacement and restores original tabindex when items leave or unmount", async () => {
    const view = render(<Toolbar aria-label="操作"><button tabIndex={3}>旧</button><button>保留</button></Toolbar>);
    const old = screen.getByRole("button", { name: "旧" });
    const retained = screen.getByRole("button", { name: "保留" });
    expect(old.tabIndex).toBe(0);
    view.rerender(<Toolbar aria-label="操作"><button key="new">新</button><button key="retained">保留</button></Toolbar>);
    await waitFor(() => expect(screen.getByRole("button", { name: "新" }).tabIndex).toBe(0));
    expect(old.getAttribute("tabindex")).toBe("3");
    expect(retained.hasAttribute("tabindex")).toBe(false);
    const next = screen.getByRole("button", { name: "新" });
    view.unmount();
    expect(next.hasAttribute("tabindex")).toBe(false);
  });

  it("updates when native disabled and hidden attributes change", async () => {
    const view = render(<Toolbar aria-label="操作"><button>一</button><button>二</button><button>三</button></Toolbar>);
    const first = screen.getByRole("button", { name: "一" });
    const second = screen.getByRole("button", { name: "二" });
    const third = screen.getByRole("button", { name: "三" });
    view.rerender(<Toolbar aria-label="操作"><button disabled>一</button><button hidden>二</button><button>三</button></Toolbar>);
    await waitFor(() => expect(third.tabIndex).toBe(0));
    expect(first.hasAttribute("tabindex")).toBe(false);
    expect(second.hasAttribute("tabindex")).toBe(false);
    view.rerender(<Toolbar aria-label="操作"><button>一</button><button>二</button><button>三</button></Toolbar>);
    await waitFor(() => expect([first.tabIndex, second.tabIndex, third.tabIndex]).toEqual([-1, -1, 0]));
    fireEvent.keyDown(third, { key: "ArrowRight" });
    expect(document.activeElement).toBe(first);
  });

  it("keeps nested toolbar focus navigation independent", () => {
    render(<Toolbar aria-label="外层"><ToolbarButton>外一</ToolbarButton><Toolbar aria-label="内层"><ToolbarButton>内一</ToolbarButton><ToolbarButton>内二</ToolbarButton></Toolbar><ToolbarButton>外二</ToolbarButton></Toolbar>);
    const outerFirst = screen.getByRole("button", { name: "外一" });
    const outerLast = screen.getByRole("button", { name: "外二" });
    const innerFirst = screen.getByRole("button", { name: "内一" });
    const innerLast = screen.getByRole("button", { name: "内二" });
    expect([outerFirst.tabIndex, outerLast.tabIndex, innerFirst.tabIndex, innerLast.tabIndex]).toEqual([0, -1, 0, -1]);
    innerFirst.focus();
    fireEvent.keyDown(innerFirst, { key: "ArrowRight" });
    expect(document.activeElement).toBe(innerLast);
    expect([outerFirst.tabIndex, outerLast.tabIndex]).toEqual([0, -1]);
    outerFirst.focus();
    fireEvent.keyDown(outerFirst, { key: "ArrowRight" });
    expect(document.activeElement).toBe(outerLast);
    expect([innerFirst.tabIndex, innerLast.tabIndex]).toEqual([-1, 0]);
  });

  it("leaves tabindex and keyboard handling to native focusgroup support", () => {
    Object.defineProperty(HTMLElement.prototype, "focusGroup", { configurable: true, value: "" });
    render(<Example />);
    const first = screen.getByRole("button", { name: "一" });
    const last = screen.getByRole("button", { name: "三" });
    expect(first.hasAttribute("tabindex")).toBe(false);
    expect(last.hasAttribute("tabindex")).toBe(false);
    first.focus();
    expect(fireEvent.keyDown(first, { key: "ArrowRight" })).toBe(true);
    expect(document.activeElement).toBe(first);
  });

  it("includes link controls inside roving tabindex navigation", () => {
    render(
      <Toolbar aria-label="任务操作">
        <a href="#pr">PR #7</a>
        <ToolbarButton>从快照恢复</ToolbarButton>
        <ToolbarButton>Trace</ToolbarButton>
      </Toolbar>,
    );
    const link = screen.getByRole("link", { name: "PR #7" });
    const restore = screen.getByRole("button", { name: "从快照恢复" });
    const trace = screen.getByRole("button", { name: "Trace" });
    expect([link.tabIndex, restore.tabIndex, trace.tabIndex]).toEqual([0, -1, -1]);
    link.focus();
    fireEvent.keyDown(link, { key: "ArrowRight" });
    expect(document.activeElement).toBe(restore);
    fireEvent.keyDown(restore, { key: "End" });
    expect(document.activeElement).toBe(trace);
    fireEvent.keyDown(trace, { key: "ArrowRight" });
    expect(document.activeElement).toBe(link);
  });
});
