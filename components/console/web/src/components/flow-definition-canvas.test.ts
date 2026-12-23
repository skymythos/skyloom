import { describe, expect, it } from "vitest";
import { validFlowConnection } from "./flow-definition-canvas";
import type { FlowWorkNodeDefinition } from "../lib/http-api";

const nodes: FlowWorkNodeDefinition[] = [
  { id: "requirements", title: "需求", outputs: ["requirements"] },
  { id: "implementation", title: "实现", dependsOn: ["requirements"], outputs: ["code"] },
  { id: "tests", title: "测试", dependsOn: ["requirements"], outputs: ["tests"] },
  { id: "review", title: "评审", dependsOn: ["implementation", "tests"], outputs: ["review"] },
];

describe("Flow 画布依赖", () => {
  it("允许不成环的新依赖", () => {
    expect(validFlowConnection(nodes, "implementation", "tests")).toBe(true);
    expect(validFlowConnection(nodes, "requirements", "review")).toBe(true);
  });
  it("阻止自循环、重复依赖和未知节点", () => {
    expect(validFlowConnection(nodes, "requirements", "requirements")).toBe(false);
    expect(validFlowConnection(nodes, "requirements", "implementation")).toBe(false);
    expect(validFlowConnection(nodes, "missing", "review")).toBe(false);
    expect(validFlowConnection(nodes, "review", "missing")).toBe(false);
  });
  it("阻止直接和跨分支的间接循环", () => {
    expect(validFlowConnection(nodes, "review", "requirements")).toBe(false);
    expect(validFlowConnection(nodes, "implementation", "requirements")).toBe(false);
    expect(validFlowConnection(nodes, "review", "tests")).toBe(false);
  });
  it("遇到已损坏的循环数据仍然终止", () => {
    expect(validFlowConnection([...nodes, { id: "cycle", title: "循环", dependsOn: ["cycle"] }], "cycle", "requirements")).toBe(true);
  });
});
