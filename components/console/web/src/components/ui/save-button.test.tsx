// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SaveButton } from "./save-button";

afterEach(cleanup);

describe("SaveButton", () => {
  it("保存中显示加载图标和文案，并阻止重复提交", async () => {
    const submit = vi.fn(event => event.preventDefault());
    const user = userEvent.setup();
    const { rerender } = render(<form onSubmit={submit}><SaveButton pending={false}>保存配置</SaveButton></form>);
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect(submit).toHaveBeenCalledTimes(1);
    rerender(<form onSubmit={submit}><SaveButton pending>保存配置</SaveButton></form>);
    const button = screen.getByRole("button", { name: "正在保存…" }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    expect(button.getAttribute("aria-busy")).toBe("true");
    expect(button.querySelector('svg[aria-hidden="true"]')?.getAttribute("class")).toContain("motion-safe:animate-spin");
    await user.click(button);
    expect(submit).toHaveBeenCalledTimes(1);
    rerender(<form onSubmit={submit}><SaveButton pending={false}>保存配置</SaveButton></form>);
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("保留调用方禁用条件、可访问名称与 DOM ref", () => {
    const ref = createRef<HTMLButtonElement>();
    const { rerender } = render(<SaveButton ref={ref} pending disabled aria-label="保存模型" />);
    expect(ref.current).toBe(screen.getByRole("button", { name: "保存模型" }));
    rerender(<SaveButton ref={ref} pending={false} disabled aria-label="保存模型" />);
    expect(ref.current?.disabled).toBe(true);
    expect(ref.current?.getAttribute("aria-busy")).toBe("false");
    expect(ref.current?.querySelector("svg")).toBeNull();
  });

  it("支持键盘保存和独立操作的 button 类型", async () => {
    const click = vi.fn();
    const submit = vi.fn(event => event.preventDefault());
    const user = userEvent.setup();
    render(<form onSubmit={submit}><SaveButton pending={false} type="button" onClick={click} /></form>);
    await user.tab();
    await user.keyboard("{Enter}");
    expect(click).toHaveBeenCalledTimes(1);
    expect(submit).not.toHaveBeenCalled();
  });
});
