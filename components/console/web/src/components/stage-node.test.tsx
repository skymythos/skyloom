// @vitest-environment jsdom
import { ReactFlowProvider, type NodeProps } from "@xyflow/react";
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import { StageNode, type StageFlowNode } from "./stage-node";
import type { StageStatus } from "../lib/types";
let changeLanguage = () => {};
function Language() {
  const { setLanguage } = useConsolePreferences();
  changeLanguage = () => setLanguage("en");
  return null;
}
const nodeProps: NodeProps<StageFlowNode> = { id: "worknode-1", type: "stage", data: { title: "用户标题 Original title", status: "failed", selected: true, sequence: 12000 }, dragging: false, selected: true, zIndex: 1, isConnectable: true, positionAbsoluteX: 0, positionAbsoluteY: 0, draggable: true, deletable: true, selectable: true };
function tree(status: StageStatus) {
  return <ConsolePreferencesProvider><ReactFlowProvider><Language /><StageNode {...nodeProps} data={{ ...nodeProps.data, status }} /></ReactFlowProvider></ConsolePreferencesProvider>;
}
beforeEach(() => localStorage.removeItem("fusion-language"));
afterEach(() => { cleanup(); localStorage.removeItem("fusion-language"); });

describe("WorkNode DAG 状态反馈", () => {
  it.each([
    ["pending", "等待执行", "Waiting to run"],
    ["running", "执行中", "Running"],
    ["completed", "已完成", "Completed"],
    ["failed", "执行失败", "Execution failed"],
    ["superseded", "已被新执行替代", "Superseded by a new execution"],
  ] as const)("%s 换语保留节点和用户标题、选择及序号", (status, chinese, english) => {
    render(tree(status));
    const title = screen.getByText("用户标题 Original title");
    const node = title.closest('[data-slot="stage-node"]');
    expect(screen.getByText(chinese)).toBeTruthy();
    act(changeLanguage);
    expect(screen.getByText(english)).toBeTruthy();
    expect(screen.getByText("用户标题 Original title")).toBe(title);
    expect(node?.getAttribute("data-state")).toBe("selected");
    expect(screen.getByText("WorkNode 12000")).toBeTruthy();
  });
  it("执行恢复更新同一节点，保留已选状态", () => {
    const { rerender } = render(tree("failed"));
    const title = screen.getByText("用户标题 Original title");
    rerender(tree("running"));
    expect(screen.getByText("执行中")).toBeTruthy();
    rerender(tree("completed"));
    expect(screen.getByText("已完成")).toBeTruthy();
    expect(screen.getByText("用户标题 Original title")).toBe(title);
    expect(title.closest('[data-slot="stage-node"]')?.getAttribute("data-state")).toBe("selected");
  });
});
