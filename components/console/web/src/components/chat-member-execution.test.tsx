// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import type { ChatConversationTurn } from "../lib/types";
import { ChatMemberExecution } from "./chat-member-execution";

afterEach(cleanup);

const turn = (status: ChatConversationTurn["status"]) => ({ status } as ChatConversationTurn);

describe("成员过程渐进展示", () => {
  it("默认只展示状态，键盘展开后实时更新不重置展开状态", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<ChatMemberExecution name="审查员" turn={turn("running")} toolCount={1} needsAttention={false}><p>正在检查连接</p></ChatMemberExecution>);
    expect(screen.queryByText("正在检查连接")).toBeNull();
    const trigger = screen.getByRole("button", { name: /审查员.*成员过程/ });
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(screen.getByText("正在检查连接")).toBeTruthy();
    rerender(<ChatMemberExecution name="审查员" turn={turn("succeeded")} toolCount={2} needsAttention={false}><p>检查完成</p></ChatMemberExecution>);
    expect(screen.getByText("检查完成")).toBeTruthy();
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("已完成")).toBeTruthy();
  });

  it("运行中出现待处理请求时自动展开，解决后恢复收起", () => {
    const { rerender } = render(<ChatMemberExecution name="审查员" turn={turn("running")} toolCount={0} needsAttention={false}><button>允许读取</button></ChatMemberExecution>);
    expect(screen.queryByRole("button", { name: "允许读取" })).toBeNull();
    rerender(<ChatMemberExecution name="审查员" turn={turn("running")} toolCount={0} needsAttention><button>允许读取</button></ChatMemberExecution>);
    expect(screen.getByRole("button", { name: "允许读取" })).toBeTruthy();
    const waiting = screen.getByText("等待处理");
    expect(waiting.getAttribute("data-tone")).toBe("warning");
    const root = waiting.closest('[data-slot="member-execution"]');
    expect(root?.className).toContain("border-warning");
    expect(root?.className).toContain("bg-warning-soft");
    rerender(<ChatMemberExecution name="审查员" turn={turn("running")} toolCount={0} needsAttention={false}><p>权限已处理</p></ChatMemberExecution>);
    expect(screen.queryByText("权限已处理")).toBeNull();
  });

  it("使用调用方提供的成员头像", () => {
    render(<ChatMemberExecution name="审查员" turn={turn("running")} toolCount={0} needsAttention={false} avatar={<span data-testid="member-avatar" />}>记录</ChatMemberExecution>);
    expect(screen.getByTestId("member-avatar")).toBeTruthy();
  });

  it.each([["failed", "执行失败"], ["canceled", "已停止"], [undefined, "状态未知"]] as const)("%s 不标记为成功", (status, label) => {
    render(<ChatMemberExecution name="审查员" turn={status ? turn(status) : undefined} toolCount={0} needsAttention={false}>记录</ChatMemberExecution>);
    expect(screen.getByText(label)).toBeTruthy();
    expect(screen.queryByText("已完成")).toBeNull();
  });
});
