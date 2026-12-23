import { useMemo } from "react";
import "@xyflow/react/dist/style.css";
import dagre from "@dagrejs/dagre";
import { Background, BackgroundVariant, Controls, MarkerType, ReactFlow, type Edge } from "@xyflow/react";
import type { StageSnapshot } from "../lib/types";
import { stageDisplayEdges, stageDisplayOrder } from "../lib/stage-dag";
import { StageNode, type StageFlowNode } from "./stage-node";

interface DAGCanvasProps {
  worknodes: StageSnapshot[];
  selectedWorkNodeId: string | null;
  onSelectStage: (workNodeId: string) => void;
}

const nodeTypes = { stage: StageNode };

export function DAGCanvas({ worknodes, selectedWorkNodeId, onSelectStage }: DAGCanvasProps) {
  const { nodes: layoutNodes, edges } = useMemo(
    () => layoutGraph(worknodes, null),
    [worknodes],
  );
  const nodes = useMemo(
    () =>
      layoutNodes.map((node) => {
        const isSelected = node.id === selectedWorkNodeId;
        return node.data.selected === isSelected
          ? node
          : { ...node, selected: isSelected, data: { ...node.data, selected: isSelected } };
      }),
    [layoutNodes, selectedWorkNodeId],
  );

  return (
    <ReactFlow
      nodes={nodes}
      edges={edges}
      nodeTypes={nodeTypes}
      onlyRenderVisibleElements={!import.meta.env.VITEST}
      fitView
      fitViewOptions={{ padding: 0.18 }}
      minZoom={0.48}
      maxZoom={1.1}
      nodesDraggable={false}
      nodesConnectable={false}
      elementsSelectable
      onNodeClick={(_, node) => onSelectStage(node.id)}
      proOptions={{ hideAttribution: true }}
    >
      <Background variant={BackgroundVariant.Dots} gap={24} size={1} color="var(--border)" />
      <Controls showInteractive={false} position="bottom-right" />
    </ReactFlow>
  );
}

export function layoutGraph(worknodes: StageSnapshot[], selectedWorkNodeId: string | null) {
  const orderedStages = stageDisplayOrder(worknodes);
  const displayEdges = stageDisplayEdges(worknodes);
  const stageByID = new Map(worknodes.map((stage) => [stage.id, stage]));
  const graph = new dagre.graphlib.Graph();
  graph.setDefaultEdgeLabel(() => ({}));
  graph.setGraph({ rankdir: "TB", ranksep: 36, nodesep: 22, marginx: 16, marginy: 16 });

  orderedStages.forEach((stage) => graph.setNode(stage.id, { width: 156, height: 68 }));
  displayEdges.forEach((edge) => graph.setEdge(edge.source, edge.target));
  dagre.layout(graph);

  const nodes: StageFlowNode[] = orderedStages.map((stage, index) => {
    const position = graph.node(stage.id);
    return {
      id: stage.id,
      type: "stage",
      position: { x: position.x - 78, y: position.y - 34 },
      data: { title: stage.title, status: stage.status, selected: stage.id === selectedWorkNodeId, sequence: index + 1 },
    };
  });
  const edges: Edge[] = displayEdges.map(({ source, target }) => {
    const targetStage = stageByID.get(target);
    const stroke = targetStage?.status === "completed" ? "var(--muted)" : "var(--border-strong)";
    return {
      id: `${source}-${target}`,
      source,
      target,
      animated: targetStage?.status === "running",
      markerEnd: { type: MarkerType.ArrowClosed, width: 14, height: 14, color: stroke },
      style: { stroke, strokeWidth: 1.5 },
    };
  });
  return { nodes, edges };
}
