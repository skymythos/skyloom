import { describe, expect, it, vi } from "vitest";
import { createElement, type ComponentType } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { RecallGraph } from "./recall-graph";
import { buildRecallGraph, orderRecallSelections, recallGraphPage, type GraphSelection, type RecallGraphEvent } from "./recall-graph-model";

// 画布测量属于浏览器；此边界替身只负责挂载真实节点内容，验证节点文案与共享 Badge。
vi.mock("@xyflow/react", async importOriginal => {
  const actual = await importOriginal<typeof import("@xyflow/react")>();
  return {
    ...actual,
    Handle: () => null,
    ReactFlow: ({ nodes, nodeTypes }: {
      nodes: Array<{ id: string; data: Record<string, unknown> }>;
      nodeTypes: Record<string, ComponentType<{ data: Record<string, unknown> }>>;
    }) => createElement("div", null, nodes.map(node => createElement(nodeTypes.recall, { key: node.id, data: node.data }))),
  };
});

const selection = (key: string, kind: GraphSelection["kind"] = "memory"): GraphSelection => ({ key, kind, title: key });
const event = (selected: GraphSelection[]): RecallGraphEvent => ({ id: "event", query: "question", selected });

describe("historical recall graph", () => {
  it("puts the first memory and experience together and preserves the remaining source order", () => {
    const selected = [selection("e1", "experience"), selection("e2", "experience"), selection("m1"), selection("m2"), selection("e3", "experience")];
    expect(orderRecallSelections(selected).map(item => item.key)).toEqual(["m1", "e1", "e2", "m2", "e3"]);
    expect(selected.map(item => item.key)).toEqual(["e1", "e2", "m1", "m2", "e3"]);
  });

  it.each(["memory", "experience"] as const)("keeps source order for only %s selections", kind => {
    const selected = [selection("a", kind), selection("b", kind), selection("c", kind)];
    expect(orderRecallSelections(selected)).toEqual(selected);
    expect(recallGraphPage(event(selected), 1).selected).toEqual([selected[2]]);
  });

  it("represents a successful empty selection without inventing resource nodes", () => {
    const graph = buildRecallGraph(event([]), "horizontal");
    expect(graph.nodes.map(node => node.kind)).toEqual(["query", "snapshot"]);
    expect(graph.edges).toEqual([{ id: "query->snapshot", source: "query", target: "snapshot", stage: 2 }]);
    expect(graph).toMatchObject({ total: 0, start: 0, end: 0, page: 0, pageCount: 1, counts: { memory: 0, experience: 0 } });
  });

  it("reaches every item through pages of two while every page retains full counts", () => {
    const source = event([selection("e1", "experience"), selection("m1"), selection("m2"), selection("e2", "experience"), selection("m3")]);
    const keys: string[] = [];
    for (let page = 0; page < 3; page++) {
      const graph = buildRecallGraph(source, "horizontal", page);
      expect(graph).toMatchObject({ total: 5, pageCount: 3, start: page * 2 + 1, end: Math.min(page * 2 + 2, 5), counts: { memory: 3, experience: 2 } });
      expect(graph.selected.length).toBeLessThanOrEqual(2);
      expect(graph.edges).toHaveLength(graph.selected.length * 2);
      keys.push(...graph.selected.map(item => item.key));
    }
    expect(keys).toEqual(["m1", "e1", "m2", "e2", "m3"]);
    expect(new Set(keys).size).toBe(source.selected.length);
  });

  it("uses caller keys so same resource and revision can have distinct graph identities", () => {
    const source = event([selection("same-id:r1:first"), selection("same-id:r1:second")]);
    const graph = buildRecallGraph(source, "horizontal");
    const nodes = graph.nodes.filter(node => node.selection);
    expect(new Set(graph.nodes.map(node => node.id)).size).toBe(4);
    expect(new Set(graph.edges.map(edge => edge.id)).size).toBe(4);
    expect(nodes.map(node => node.selection?.key)).toEqual(source.selected.map(item => item.key));
    for (const edge of graph.edges) {
      expect(graph.nodes.some(node => node.id === edge.source)).toBe(true);
      expect(graph.nodes.some(node => node.id === edge.target)).toBe(true);
    }
  });

  it("clamps stale pages after selections shrink and rejects negative page indices", () => {
    expect(recallGraphPage(event([selection("a")]), 8).page).toBe(0);
    expect(recallGraphPage(event([selection("a"), selection("b"), selection("c")]), -1).page).toBe(0);
    expect(recallGraphPage(event([]), 2).selected).toEqual([]);
  });

  it("repositions the same relationships for narrow containers", () => {
    const source = event([selection("m"), selection("e", "experience")]);
    const horizontal = buildRecallGraph(source, "horizontal");
    const vertical = buildRecallGraph(source, "vertical");
    expect(horizontal.nodes[1].position).toEqual({ x: 316, y: 0 });
    expect(vertical.nodes[1].position).toEqual({ x: 0, y: 190 });
    expect(vertical.nodes[2].position).toEqual({ x: 236, y: 190 });
    expect(vertical.edges).toEqual(horizontal.edges);
  });

  it("preserves missing verification without inventing historical facts", () => {
    const unknown = selection("unknown", "experience");
    const source = event([unknown]);
    const graph = buildRecallGraph(source, "horizontal");
    expect(graph.nodes[1].selection?.verification).toBeUndefined();
  });

  it("keeps a recorded counterexample on the selected version", () => {
    const counterexample: GraphSelection = { ...selection("exp-r2", "experience"), verification: "counterexample" };
    const graph = buildRecallGraph(event([counterexample]), "horizontal");
    expect(graph.nodes[1].selection).toEqual(counterexample);
  });

  it("renders the counterexample as a warning instead of a validation success", () => {
    const markup = renderToStaticMarkup(createElement(RecallGraph, {
      event: event([{ ...selection("counterexample", "experience"), verification: "counterexample" }]),
      stage: 2, replaying: false, onInspect: () => {},
    }));
    expect(markup).toContain("存在反例");
    expect(markup).toContain('data-tone="warning"');
    expect(markup).not.toContain("有验证记录");
  });

  it("does not modify frozen input or its selection objects", () => {
    const source = event([selection("e", "experience"), selection("m")]);
    const original = structuredClone(source);
    source.selected.forEach(Object.freeze);
    Object.freeze(source.selected);
    Object.freeze(source);
    expect(() => buildRecallGraph(source, "vertical", 0)).not.toThrow();
    expect(source).toEqual(original);
  });
});
