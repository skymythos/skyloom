// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AgentWorkModeSelector } from "./agent-work-mode-control";

afterEach(cleanup);

describe("AgentWorkModeSelector", () => {
  it("执行开始后已打开的规划选项也禁用", async () => {
    const onValueChange = vi.fn(), user = userEvent.setup();
    const { rerender } = render(<AgentWorkModeSelector value="default" planningSupported onValueChange={onValueChange} />);
    await user.click(screen.getByRole("button", { name: "原生工作模式：默认模式" }));
    rerender(<AgentWorkModeSelector value="default" planningSupported disabled onValueChange={onValueChange} />);
    expect(screen.getByRole("radio", { name: /规划/ })).toHaveProperty("disabled", true);
    await user.click(screen.getByText("规划"));
    expect(onValueChange).not.toHaveBeenCalled();
  });
  it("仅在运行时广告规划能力时显示，并独立选择规划", async () => {
    const onValueChange = vi.fn();
    const { rerender } = render(<AgentWorkModeSelector value="default" planningSupported={false} onValueChange={onValueChange} />);
    expect(screen.queryByRole("button", { name: /原生工作模式/ })).toBeNull();
    rerender(<AgentWorkModeSelector value="default" planningSupported onValueChange={onValueChange} />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "原生工作模式：默认模式" }));
    expect(screen.getByText(/规划选择与工具审批分别设置。原生/)).toBeTruthy();
    await user.click(screen.getByText("规划"));
    expect(onValueChange).toHaveBeenCalledWith("plan");
  });
});
