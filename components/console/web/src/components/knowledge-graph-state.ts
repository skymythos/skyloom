import type { Viewport } from "@xyflow/react";
import type { KnowledgeGraph } from "../lib/types";
import type { GraphSelection } from "./knowledge-graph-canvas";

export type GraphCanvasState = {
  positions: Record<string, { x: number; y: number }>;
  viewport?: Viewport;
};

export type GraphWorkspaceState = {
  topology: string;
  selection: GraphSelection;
  nodeQuery: string;
  tone: string;
  sourceId: string;
  display: "graph" | "list";
  localSeed: string | null;
  localDepth: number;
  extraHops: number;
  labelsVisible: boolean;
  edgeLabelsVisible: boolean;
  history: GraphSelection[];
  canvas?: GraphCanvasState;
};

export function graphTopology(graph: KnowledgeGraph): string {
  return JSON.stringify([
    graph.nodes.map(node => node.id).sort(),
    graph.edges.map(edge => [edge.id, edge.source, edge.target]).sort((left, right) => left.join("\u0000").localeCompare(right.join("\u0000"))),
  ]);
}
