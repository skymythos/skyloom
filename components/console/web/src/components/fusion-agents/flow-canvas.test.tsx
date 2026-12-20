// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { FlowStep } from "../../lib/fusion-agents/contract";
import { FlowCanvas } from "./flow-canvas";

afterEach(cleanup);

const step = (id: string, name: string, dependsOn: string[] = []): FlowStep => ({
  id, name, agentRef: { assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) }, task: "", model: "m", inputs: [], capabilities: ["skill/a@1.0.0"], environment: [],
  dependsOn,
});
const steps = [step("a", "收集"), step("b", "总结", ["a"])];

describe("FlowCanvas", () => {
  it("lets the editor open steps, add steps and clear the selection", () => {
    const handlers = { onOpen: vi.fn(), onAdd: vi.fn(), onChange: vi.fn(), onClear: vi.fn() };
    const { container } = render(<FlowCanvas steps={steps} environmentId="env" environments={[]} catalog={[]} {...handlers} />);
    fireEvent.click(screen.getByText("收集"));
    expect(handlers.onOpen).toHaveBeenCalledWith("a");
    fireEvent.click(screen.getByRole("button", { name: "添加步骤" }));
    expect(handlers.onAdd).toHaveBeenCalledTimes(1);
    fireEvent.click(container.querySelector(".react-flow__pane")!);
    expect(handlers.onClear).toHaveBeenCalled();
  });

  it("shows run status instead of tool counts and ignores every edit when read only", () => {
    const statuses = { a: { status: "succeeded", label: "agents.runs.step.succeeded" as const }, b: { status: "blocked", label: "agents.runs.step.blocked" as const } };
    const { container } = render(<FlowCanvas readOnly steps={steps} environmentId="env" environments={[]} statuses={statuses} />);
    expect(screen.queryByRole("button", { name: "添加步骤" })).toBeNull();
    expect(screen.getByText("已完成")).toBeTruthy();
    expect(screen.getByText("已跳过")).toBeTruthy();
    expect(screen.queryByText(/项能力/)).toBeNull();
    expect(container.querySelector("[data-status=succeeded]")?.className).toMatch(/bg-success-soft/);
    expect(container.querySelector("[data-status=blocked]")?.className).toMatch(/opacity-60/);
    fireEvent.click(screen.getByText("收集"));
    expect(container.querySelector(".react-flow__node.selected")).toBeNull();
  });
});
