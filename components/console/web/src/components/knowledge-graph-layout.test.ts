import { describe, expect, it } from "vitest";
import type { KnowledgeGraph, KnowledgeGraphEdge, KnowledgeGraphNode } from "../lib/types";
import { KNOWLEDGE_GRAPH_NODE_HEIGHT, KNOWLEDGE_GRAPH_NODE_WIDTH, layoutKnowledgeGraph } from "./knowledge-graph-layout";

const node = (id: string): KnowledgeGraphNode => ({ id, label: id, entityType: "concept", description: "", sources: [] });
const edge = (id: string, source: string, target: string, weight = 1): KnowledgeGraphEdge => ({ id, source, target, label: id, description: "", weight, sources: [] });
const graph = (nodes: KnowledgeGraphNode[], edges: KnowledgeGraphEdge[]): KnowledgeGraph => ({ nodes, edges, isTruncated: false });

function expectNoOverlaps(nodes: ReturnType<typeof layoutKnowledgeGraph>["nodes"]) {
  for (let left = 0; left < nodes.length; left += 1) {
    for (let right = left + 1; right < nodes.length; right += 1) {
      expect(
        Math.abs(nodes[left].x - nodes[right].x) >= KNOWLEDGE_GRAPH_NODE_WIDTH
        || Math.abs(nodes[left].y - nodes[right].y) >= KNOWLEDGE_GRAPH_NODE_HEIGHT,
      ).toBe(true);
    }
  }
}

describe("layoutKnowledgeGraph", () => {
  it("lays a cyclic relationship network out compactly and deterministically", () => {
    const input = graph(
      [node("atlas"), node("bridge"), node("catalog"), node("domain"), node("engine"), node("fusion")],
      [edge("ab", "atlas", "bridge"), edge("bc", "bridge", "catalog"), edge("cd", "catalog", "domain"), edge("de", "domain", "engine"), edge("ef", "engine", "fusion"), edge("fa", "fusion", "atlas"), edge("ac", "atlas", "catalog")],
    );
    const first = layoutKnowledgeGraph(input);
    const reordered = layoutKnowledgeGraph(graph([...input.nodes].reverse(), [...input.edges].reverse()));

    expect(first.nodes.map(({ id, x, y }) => ({ id, x, y }))).toEqual(reordered.nodes.map(({ id, x, y }) => ({ id, x, y })));
    expect(first.width / first.height).toBeLessThan(2.8);
    expectNoOverlaps(first.nodes);
  });

  it("keeps a high-degree hub near its neighbors without producing a tall tree", () => {
    const leaves = Array.from({ length: 24 }, (_, index) => node(`leaf-${String(index).padStart(2, "0")}`));
    const result = layoutKnowledgeGraph(graph([node("hub"), ...leaves], leaves.map((leaf) => edge(`hub-${leaf.id}`, "hub", leaf.id))));
    const hub = result.nodes.find((candidate) => candidate.id === "hub")!;
    const averageDistance = result.nodes.filter((candidate) => candidate.id !== "hub").reduce((sum, candidate) => sum + Math.hypot(candidate.x - hub.x, candidate.y - hub.y), 0) / leaves.length;

    expect(averageDistance).toBeLessThan(420);
    expect(result.height / result.width).toBeLessThan(2.6);
    expectNoOverlaps(result.nodes);
  });

  it("filters dangling edges and packs disconnected components without changing the input", () => {
    const input = graph([node("a"), node("b"), node("isolated"), node("x"), node("y")], [edge("ab", "a", "b"), edge("xy", "x", "y"), edge("missing", "a", "gone")]);
    const before = structuredClone(input);
    const result = layoutKnowledgeGraph(input);

    expect(result.edges.map((value) => value.id)).toEqual(["ab", "xy"]);
    expect(result.nodes.map((value) => value.id)).toEqual(["a", "b", "isolated", "x", "y"]);
    expect(input).toEqual(before);
    expectNoOverlaps(result.nodes);
  });

  it("keeps isolated nodes readable in a compact deterministic arrangement", () => {
    const input = graph(Array.from({ length: 12 }, (_, index) => node(`isolated-${String(index).padStart(2, "0")}`)), []);
    const first = layoutKnowledgeGraph(input);
    const second = layoutKnowledgeGraph(graph([...input.nodes].reverse(), []));

    expect(first.nodes.map(({ id, x, y }) => ({ id, x, y }))).toEqual(second.nodes.map(({ id, x, y }) => ({ id, x, y })));
    expect(first.width / first.height).toBeLessThan(3);
    expect(first.height / first.width).toBeLessThan(3);
    expectNoOverlaps(first.nodes);
  });

  it("remains finite, deterministic, and bounded for a 200-node network", () => {
    const nodes = Array.from({ length: 200 }, (_, index) => node(`node-${String(index).padStart(3, "0")}`));
    const edges = nodes.map((candidate, index) => edge(`ring-${candidate.id}`, candidate.id, nodes[(index + 1) % nodes.length].id))
      .concat(nodes.filter((_, index) => index % 4 === 0).map((candidate, index) => edge(`chord-${candidate.id}`, candidate.id, nodes[(index * 7 + 31) % nodes.length].id)));
    const input = graph(nodes, edges);
    const first = layoutKnowledgeGraph(input);
    const second = layoutKnowledgeGraph(input);

    expect(first).toEqual(second);
    expect(first.nodes).toHaveLength(200);
    expect(first.nodes.every((candidate) => Number.isFinite(candidate.x) && Number.isFinite(candidate.y))).toBe(true);
    expect(first.width).toBeLessThan(10000);
    expect(first.height).toBeLessThan(10000);
    expectNoOverlaps(first.nodes);
  });
});
