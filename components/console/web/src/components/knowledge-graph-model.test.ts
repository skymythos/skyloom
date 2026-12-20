import { describe, expect, it } from "vitest";
import type { KnowledgeGraph } from "../lib/types";
import { graphNeighborhood, graphNodeTone } from "./knowledge-graph-model";

const graph: KnowledgeGraph = {
  nodes: ["a", "b", "c", "d", "isolated"].map(id => ({ id, label: id, entityType: "service", description: "", sources: [] })),
  edges: [["a", "b"], ["b", "c"], ["c", "d"], ["d", "b"], ["a", "a"], ["a", "missing"]].map(([source, target], index) => ({ id: String(index), source, target, label: "related", description: "", weight: 1, sources: [] })),
  isTruncated: true,
};

describe("已加载知识子图", () => {
  it("逐层展开，双向遍历但不追入缺失节点、自环或孤立实体", () => {
    expect([...graphNeighborhood(graph, "a", 1)]).toEqual(["a", "b"]);
    expect([...graphNeighborhood(graph, "a", 2)].sort()).toEqual(["a", "b", "c", "d"]);
    expect(graphNeighborhood(graph, "a", 200)).toEqual(graphNeighborhood(graph, "a", 2));
    expect([...graphNeighborhood(graph, "c", 1)].sort()).toEqual(["b", "c", "d"]);
    expect([...graphNeighborhood(graph, "isolated", 2)]).toEqual(["isolated"]);
    expect(graphNeighborhood(graph, "missing", 2).size).toBe(0);
    expect(graph.edges).toHaveLength(6);
    expect(graph.isTruncated).toBe(true);
  });

  it("仅明确类型别名决定配色，不从名称或描述推断文档/概念", () => {
    expect(graphNodeTone(" CONCEPT ")).toBe("concept");
    expect(graphNodeTone("文档")).toBe("document");
    expect(graphNodeTone("Service")).toBe("entity");
    expect(graphNodeTone("document service")).toBe("entity");
    expect(graphNodeTone("")).toBe("entity");
  });
});
