// @vitest-environment jsdom

import { describe, expect, it } from "vitest";
import type { StageSnapshot } from "../lib/types";
import { layoutGraph } from "./dag-canvas";

const stage = (id: string, title: string, dependsOn: string[] = []): StageSnapshot => ({
  id,
  title,
  status: id === "scope" ? "running" : "pending",
  dependsOn,
});

describe("DAGCanvas layout", () => {
  it("renders a canonical serial snapshot from WorkNode 01 at the top to WorkNode 05 at the bottom", () => {
    const { nodes, edges } = layoutGraph([
      stage("backend-e2e", "后台 E2E 验收", ["implement", "review", "scope"]),
      stage("delivery", "整理交付", ["backend-e2e", "implement", "review", "scope"]),
      stage("implement", "TDD 实现", ["scope"]),
      stage("review", "独立审查", ["implement", "scope"]),
      stage("scope", "理解后台需求"),
    ], null);

    expect(nodes.map((node) => [node.data.sequence, node.data.title])).toEqual([
      [1, "理解后台需求"],
      [2, "TDD 实现"],
      [3, "独立审查"],
      [4, "后台 E2E 验收"],
      [5, "整理交付"],
    ]);
    expect(nodes.map((node) => node.position.y)).toEqual([...nodes.map((node) => node.position.y)].sort((left, right) => left - right));
    expect(edges.map((edge) => [edge.source, edge.target])).toEqual([
      ["scope", "implement"],
      ["implement", "review"],
      ["review", "backend-e2e"],
      ["backend-e2e", "delivery"],
    ]);
    expect(edges.every((edge) => edge.markerEnd)).toBe(true);
  });
});
