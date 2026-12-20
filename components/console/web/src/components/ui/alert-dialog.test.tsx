// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AlertDialog } from "./alert-dialog";
import { Button } from "./button";
import { Dialog } from "./dialog";

afterEach(cleanup);
function Harness({ busy = false, body }: { busy?: boolean; body?: string }) {
  const [open, setOpen] = useState(false);
  const [actions, setActions] = useState(0);
  return <><Button onClick={() => setOpen(true)}>打开确认</Button><p>执行次数 {actions}</p><AlertDialog open={open} title="删除记录？" description="删除后无法恢复" cancelLabel="取消" actionLabel="确认删除" busy={busy} onCancel={() => setOpen(false)} onAction={() => setActions(count => count + 1)}>{body ? <p>{body}</p> : null}</AlertDialog></>;
}
describe("AlertDialog 合同", () => {
  it("归档等可恢复操作可使用普通确认，默认删除仍为危险操作", () => {
    const props = { open: true, title: "归档项目", description: "可恢复", cancelLabel: "取消", actionLabel: "确认", onAction: vi.fn(), onCancel: vi.fn() };
    const view = render(<AlertDialog {...props} />);
    // 危险操作由 TDesign 主题承担：actionVariant="destructive" 使用 theme-danger 配方。
    expect(screen.getByRole("button", { name: "确认" }).className).toContain("t-button--theme-danger");
    view.rerender(<AlertDialog {...props} actionVariant="default" />);
    expect(screen.getByRole("button", { name: "确认" }).className).not.toContain("t-button--theme-danger");
  });
  it("提供 alertdialog 名称和描述、正文字号刻度与优先聚焦取消，Escape 恢复触发焦点", async () => {
    const user = userEvent.setup();
    render(<Harness body="受影响条目" />);
    const trigger = screen.getByRole("button", { name: "打开确认" });
    await user.click(trigger);
    const dialog = screen.getByRole("alertdialog", { name: "删除记录？" });
    expect(dialog.querySelector("header")?.className).not.toContain("border-b");
    expect(dialog.querySelector("footer")?.className).not.toContain("border-t");
    expect(screen.getByText("受影响条目").parentElement?.className).toContain("text-sm");
    expect(document.getElementById(dialog.getAttribute("aria-describedby") ?? "")?.textContent).toBe("删除后无法恢复");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "取消" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(trigger));
  });
  it("取消不执行，action 等待受控 open 更新，不自动关闭", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "打开确认" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    expect(screen.getByText("执行次数 1")).toBeTruthy();
    expect(screen.getByRole("alertdialog")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(screen.getByText("执行次数 1")).toBeTruthy();
  });
  it("busy 禁用动作和取消，Escape 不关闭；更新后正常恢复", async () => {
    const user = userEvent.setup();
    const view = render(<Harness busy />);
    await user.click(screen.getByRole("button", { name: "打开确认" }));
    expect(screen.getByRole("button", { name: "确认删除" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "取消" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog")).toBeTruthy();
    view.rerender(<Harness />);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });
  it("嵌套确认只关闭自己，连续关闭后外部控件仍可交互", async () => {
    const user = userEvent.setup();
    function Nested() {
      const [outer, setOuter] = useState(false);
      return <><Button onClick={() => setOuter(true)}>外层入口</Button><Dialog open={outer} title="记录列表" onClose={() => setOuter(false)}><Harness /></Dialog></>;
    }
    render(<Nested />);
    await user.click(screen.getByRole("button", { name: "外层入口" }));
    await user.click(screen.getByRole("button", { name: "打开确认" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(screen.getByRole("dialog", { name: "记录列表" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(screen.getByRole("button", { name: "外层入口" }));
    expect(screen.getByRole("dialog", { name: "记录列表" })).toBeTruthy();
  });
  it("外部 controlled open 和 actionDisabled 决定显示及可用性", async () => {
    const action = vi.fn();
    const cancel = vi.fn();
    const user = userEvent.setup();
    const props = { title: "确认操作", description: "操作范围", cancelLabel: "取消", actionLabel: "继续", onAction: action, onCancel: cancel };
    const view = render(<AlertDialog {...props} open actionDisabled />);
    await user.click(screen.getByRole("button", { name: "继续" }));
    expect(action).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(cancel).toHaveBeenCalledOnce();
    expect(screen.getByRole("alertdialog")).toBeTruthy();
    view.rerender(<AlertDialog {...props} open={false} />);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });
});
