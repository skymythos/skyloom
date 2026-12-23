import { fallbackTranslator, type Translator } from "../lib/i18n";
import type { KnowledgeGraph } from "../lib/types";

export type GraphTone = "entity" | "concept" | "document";

// 颜色只归并明确的类型别名，未知类型仍按实体展示，原始类型始终可见。
export function graphNodeTone(entityType: string, t: Translator = fallbackTranslator): GraphTone {
  const type = entityType.trim().toLowerCase();
  if (["concept", t("knowledge.knowledgeGraphModel.concept")].includes(type)) return "concept";
  if (["document", "file", t("knowledge.knowledgeGraphModel.document"), t("knowledge.knowledgeGraphModel.file")].includes(type)) return "document";
  return "entity";
}

export const graphToneClasses = {
  entity: { dot: "bg-graph-entity", text: "text-graph-entity", soft: "bg-graph-entity/10", ring: "ring-graph-entity" },
  concept: { dot: "bg-graph-concept", text: "text-graph-concept", soft: "bg-graph-concept/10", ring: "ring-graph-concept" },
  document: { dot: "bg-graph-document", text: "text-graph-document", soft: "bg-graph-document/10", ring: "ring-graph-document" },
} as const;

// 局部探索只遍历已加载、已授权的子图；不会把截断结果误认为全库邻居。
export function graphNeighborhood(graph: KnowledgeGraph, seed: string, depth: number): Set<string> {
  const valid = new Set(graph.nodes.map(node => node.id));
  const found = new Set<string>(valid.has(seed) ? [seed] : []);
  for (let hop = 0; hop < depth; hop++) {
    const frontier = new Set(found);
    for (const edge of graph.edges) {
      if (!valid.has(edge.source) || !valid.has(edge.target)) continue;
      if (frontier.has(edge.source)) found.add(edge.target);
      if (frontier.has(edge.target)) found.add(edge.source);
    }
    if (found.size === frontier.size) break;
  }
  return found;
}
