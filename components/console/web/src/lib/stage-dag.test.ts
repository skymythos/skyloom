import { describe, expect, it } from "vitest";
import type { StageSnapshot } from "./types";
import { stageDisplayEdges, stageDisplayOrder } from "./stage-dag";

const stage = (id: string, dependsOn: string[] = []): StageSnapshot => ({
  id,
  title: id,
  status: "pending",
  dependsOn,
});

describe("WorkNode DAG display projection", () => {
  it("topologically numbers a canonical ID-sorted serial Flow and hides transitive edges", () => {
    const worknodes = [
      stage("backend-e2e", ["implement", "review", "scope"]),
      stage("delivery", ["backend-e2e", "implement", "review", "scope"]),
      stage("implement", ["scope"]),
      stage("review", ["implement", "scope"]),
      stage("scope"),
    ];

    expect(stageDisplayOrder(worknodes).map((item) => item.id)).toEqual([
      "scope",
      "implement",
      "review",
      "backend-e2e",
      "delivery",
    ]);
    expect(stageDisplayEdges(worknodes)).toEqual([
      { source: "scope", target: "implement" },
      { source: "implement", target: "review" },
      { source: "review", target: "backend-e2e" },
      { source: "backend-e2e", target: "delivery" },
    ]);
  });

  it("keeps independent branches visible instead of inventing a serial order", () => {
    const worknodes = [
      stage("delivery", ["code", "review"]),
      stage("review", ["scope"]),
      stage("code", ["scope"]),
      stage("scope"),
    ];

    expect(stageDisplayEdges(worknodes)).toEqual([
      { source: "scope", target: "code" },
      { source: "scope", target: "review" },
      { source: "code", target: "delivery" },
      { source: "review", target: "delivery" },
    ]);
  });
});
