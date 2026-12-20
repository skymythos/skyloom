// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { ChatContextIndicator } from "./chat-context-indicator";

afterEach(cleanup);
describe("上下文用量入口", () => {
  it("键盘与点击都能打开详情，Escape 关闭并归还焦点", async () => {
    const user = userEvent.setup();
    render(<ChatContextIndicator usage={{ usedTokens: 60000, capacityTokens: 258000, estimated: false }} />);
    const trigger = screen.getByRole("button", { name: "上下文使用详情" });
    expect(trigger.textContent).toContain("上下文");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(trigger.textContent).toContain("23%");
    await user.tab();
    await user.keyboard("{Enter}");
    const dialog = await screen.findByRole("dialog", { name: "上下文窗口" });
    expect(within(dialog).getByText("已用 23%（剩余 77%）")).toBeTruthy();
    expect(within(dialog).getByText("60,000 / 258,000 Token")).toBeTruthy();
    expect(within(dialog).queryByRole("list", { name: "上下文占用明细" })).toBeNull();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(trigger);
    await user.click(trigger);
    expect(await screen.findByRole("dialog", { name: "上下文窗口" })).toBeTruthy();
  });
  it("未知容量不显示虚假百分比，超限保持真实 token 数", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<ChatContextIndicator usage={{ usedTokens: 120, capacityTokens: 0, estimated: true }} />);
    await user.click(screen.getByRole("button", { name: "上下文使用详情" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("使用比例未知")).toBeTruthy();
    expect(within(dialog).getByText("120 / 容量未知 Token（估算）")).toBeTruthy();
    rerender(<ChatContextIndicator usage={{ usedTokens: 120, capacityTokens: 100, estimated: false }} />);
    expect(within(dialog).getByText("120 / 100 Token")).toBeTruthy();
    expect(within(dialog).getByText("已用 100%（剩余 0%）")).toBeTruthy();
  });
  it("按固定顺序展示已知分类明细并忽略未知分类", async () => {
    const user = userEvent.setup();
    render(<ChatContextIndicator usage={{
      usedTokens: 1000, capacityTokens: 10000, estimated: false,
      breakdown: [{ category: "tool_results", tokens: 600 }, { category: "system_prompt", tokens: 300 }, { category: "mystery", tokens: 100 }],
    }} />);
    await user.click(screen.getByRole("button", { name: "上下文使用详情" }));
    const list = await screen.findByRole("list", { name: "上下文占用明细" });
    const rows = within(list).getAllByRole("listitem").map((row) => row.textContent);
    expect(rows).toEqual(["系统 Prompt~30030.0%", "工具结果~60060.0%"]);
  });
  it("新总量使用旧分类自己的分母，并显示估算、统计时点和刷新状态", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<ChatContextIndicator usage={{ usedTokens: 120, capacityTokens: 1000, estimated: false, observedAt: "2026-10-10T16:01:00Z", breakdownStatus: "stale", breakdownReason: "timeout", breakdownUsedTokens: 100, breakdownObservedAt: "2026-10-10T16:00:00Z", breakdownEstimated: true, breakdown: [{ category: "skills", tokens: 30 }, { category: "mcp_tools", tokens: 70 }] }} />);
    await user.click(screen.getByRole("button", { name: "上下文使用详情" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Token（估算）")).toBeTruthy();
    expect(within(dialog).getAllByRole("listitem").map((row) => row.textContent)).toEqual(["Skills~3030.0%", "MCP 工具~7070.0%"]);
    expect(within(dialog).getByText(/^总量更新于 /)).toBeTruthy();
    expect(within(dialog).getByText(/^明细统计于 /)).toBeTruthy();
    expect(within(dialog).getByText("显示上次统计（100 Token），本轮明细尚未刷新。")).toBeTruthy();
    expect(within(dialog).getByText("分类明细获取超时。")).toBeTruthy();
    rerender(<ChatContextIndicator usage={{ usedTokens: 120, capacityTokens: 1000, estimated: false, breakdownStatus: "available", breakdownEstimated: false, breakdownUsedTokens: 120, breakdown: [{ category: "skills", tokens: 60 }, { category: "mcp_tools", tokens: 60 }] }} />);
    expect(within(dialog).queryByText(/^显示上次统计/)).toBeNull();
    expect(within(dialog).getAllByRole("listitem").map((row) => row.textContent)).toEqual(["Skills6050.0%", "MCP 工具6050.0%"]);
  });
  it.each([
    ["pending", "正在采集分类明细。"], ["timeout", "分类明细获取超时。"], ["error", "分类明细获取失败。"], ["unsupported", "当前运行时不支持分类统计。"], ["invalid", "运行时未提供有效分类明细。"],
  ])("%s 明确说明明细暂不可用", async (reason, message) => {
    const user = userEvent.setup();
    render(<ChatContextIndicator usage={{ usedTokens: 120, capacityTokens: 1000, estimated: false, breakdownStatus: "unavailable", breakdownReason: reason }} />);
    await user.click(screen.getByRole("button", { name: "上下文使用详情" }));
    expect(await screen.findByRole("status")).toHaveProperty("textContent", `明细暂不可用。 ${message}`);
  });
});
