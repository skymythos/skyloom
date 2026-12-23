import "@xyflow/react/dist/style.css";
import { createContext, useCallback, useContext, useEffect, useId, useMemo, useRef, useState } from "react";
import { Background, BackgroundVariant, BaseEdge, Handle, Panel, Position, ReactFlow, ReactFlowProvider, applyNodeChanges, useInternalNode, useReactFlow, useStore, useViewport, type Edge, type EdgeProps, type Node, type NodeChange, type NodeProps } from "@xyflow/react";
import { Focus, Maximize, RotateCcw, ZoomIn, ZoomOut } from "lucide-react";
import type { KnowledgeGraphNode } from "../lib/types";
import { cn } from "../lib/utils";
import { KNOWLEDGE_GRAPH_NODE_HEIGHT, KNOWLEDGE_GRAPH_NODE_WIDTH, type layoutKnowledgeGraph } from "./knowledge-graph-layout";
import { graphNodeTone, graphToneClasses } from "./knowledge-graph-model";
import type { GraphCanvasState } from "./knowledge-graph-state";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

export type GraphSelection = { type: "node" | "edge"; id: string } | null;
type Graph = ReturnType<typeof layoutKnowledgeGraph>;
type NodeSize = "small" | "medium" | "large";
type EntityNode = Node<{ entity: KnowledgeGraphNode; focused: boolean; related: boolean; muted: boolean; size: NodeSize; labelsVisible: boolean }, "entity">;
type RelationEdge = Edge<{ title: string; emphasized: boolean; muted: boolean }, "relation">;
type CanvasProps = { graph: Graph; selection: GraphSelection; onSelect: (value: GraphSelection) => void; visibleNodeIds?: ReadonlySet<string>; visibleEdgeIds?: ReadonlySet<string>; active?: boolean; fitRevision?: number; locateNodeId?: string | null; labelsVisible?: boolean; edgeLabelsVisible?: boolean; savedView?: GraphCanvasState; onViewChange?: (view: Partial<GraphCanvasState>) => void };

const nodeTypes = { entity: Entity };
const edgeTypes = { relation: Relation };
const nodeWidth = KNOWLEDGE_GRAPH_NODE_WIDTH;
const nodeHeight = KNOWLEDGE_GRAPH_NODE_HEIGHT;
type ZoomTier = "far" | "mid" | "near";
const zoomTierSelector = (state: { transform: [number, number, number] }): ZoomTier => {
  const zoom = state.transform[2];
  return zoom < 0.55 ? "far" : zoom < 0.85 ? "mid" : "near";
};
const EdgeMarkerContext = createContext<{ defaultId: string; emphasizedId: string }>({
  defaultId: "knowledge-arrow-default",
  emphasizedId: "knowledge-arrow-emphasized",
});

export function KnowledgeGraphCanvas(props: CanvasProps) {
  return <ReactFlowProvider><Canvas {...props} /></ReactFlowProvider>;
}

function Canvas({ graph, selection, onSelect, visibleNodeIds, visibleEdgeIds, active = true, fitRevision = 0, locateNodeId, labelsVisible = true, edgeLabelsVisible = true, savedView, onViewChange }: CanvasProps) {
  const { t } = useI18n();
  const helpId = useId();
  const markerPrefix = helpId.replace(/:/g, "");
  const markerIds = useMemo(
    () => ({
      defaultId: `knowledge-arrow-${markerPrefix}-default`,
      emphasizedId: `knowledge-arrow-${markerPrefix}-emphasized`,
    }),
    [markerPrefix],
  );
  const zoomTier = useStore(zoomTierSelector);
  const [nodes, setNodes] = useState<EntityNode[]>(() => restorePositions(toFlowNodes(graph, t), savedView?.positions));
  const [hoveredNode, setHoveredNode] = useState<string | null>(null);
  const [hoveredEdge, setHoveredEdge] = useState<string | null>(null);
  const { fitView } = useReactFlow<EntityNode, RelationEdge>();
  const topology = useMemo(() => JSON.stringify([
    graph.nodes.map((node) => node.id).sort(),
    graph.edges.map((edge) => [edge.id, edge.source, edge.target]).sort(compareTopologyEdge),
  ]), [graph.edges, graph.nodes]);
  const initialNodes = useMemo(() => toFlowNodes(graph, t), [graph, t]);
  const appliedTopology = useRef<string | null>(null);
  const initialFitFrame = useRef<number | null>(null);
  const fittedTopology = useRef<string | null>(savedView?.viewport ? topology : null);
  const fittedRevision = useRef(0);

  useEffect(() => {
    if (!active) return;
    const topologyChanged = appliedTopology.current !== topology;
    appliedTopology.current = topology;
    setNodes((current) => topologyChanged && !savedView?.positions ? initialNodes : mergeNodeData(current, initialNodes));
    // StrictMode 会清理并重跑 effect；只在适配真正执行后记为完成。
    if (fittedTopology.current !== topology) {
      if (initialFitFrame.current !== null) cancelAnimationFrame(initialFitFrame.current);
      initialFitFrame.current = requestAnimationFrame(() => {
        initialFitFrame.current = null;
        fittedTopology.current = topology;
        void fitView({ padding: 0.18, maxZoom: 1 });
      });
    }
    return () => {
      if (initialFitFrame.current !== null) {
        cancelAnimationFrame(initialFitFrame.current);
        initialFitFrame.current = null;
      }
    };
  }, [active, fitView, initialNodes, savedView?.positions, topology]);

  useEffect(() => {
    if (!active || fitRevision === fittedRevision.current) return;
    const frame = requestAnimationFrame(() => {
      fittedRevision.current = fitRevision;
      void fitView({ nodes: visibleNodeIds ? [...visibleNodeIds].map(id => ({ id })) : undefined, padding: 0.2, maxZoom: 1 });
    });
    return () => cancelAnimationFrame(frame);
  }, [active, fitRevision, fitView, visibleNodeIds]);

  useEffect(() => {
    if (!active || !locateNodeId) return;
    const frame = requestAnimationFrame(() => void fitView({ nodes: [{ id: locateNodeId }], padding: 0.5, maxZoom: 1 }));
    return () => cancelAnimationFrame(frame);
  }, [active, fitView, locateNodeId]);

  const focused = useMemo(() => {
    const focus = focusGraph(graph, selection, selection ? null : hoveredNode);
    if (visibleNodeIds) {
      for (const id of focus.relatedNodes) if (!visibleNodeIds.has(id)) focus.relatedNodes.delete(id);
    }
    return { ...focus, hasFocus: focus.relatedNodes.size > 0 };
  }, [graph, hoveredNode, selection, visibleNodeIds]);
  const visibleNodes = useMemo(() => nodes.map((node) => ({
    ...node,
    hidden: visibleNodeIds !== undefined && !visibleNodeIds.has(node.id),
    focusable: active && (visibleNodeIds === undefined || visibleNodeIds.has(node.id)),
    selected: selection?.type === "node" && selection.id === node.id,
    data: {
      ...node.data,
      focused: focused.focusedNodes.has(node.id),
      related: focused.relatedNodes.has(node.id),
      muted: focused.hasFocus && !focused.relatedNodes.has(node.id),
      labelsVisible,
    },
  })), [active, focused, labelsVisible, nodes, selection, visibleNodeIds]);
  const edges = useMemo<RelationEdge[]>(() => graph.edges.map((edge) => {
    const endpointHidden = (visibleNodeIds !== undefined && (!visibleNodeIds.has(edge.source) || !visibleNodeIds.has(edge.target))) || (visibleEdgeIds !== undefined && !visibleEdgeIds.has(edge.id));
    const emphasized = focused.emphasizedEdges.has(edge.id);
    return {
      id: edge.id,
      source: edge.source,
      target: edge.target,
      type: "relation",
      hidden: endpointHidden,
      selected: selection?.type === "edge" && selection.id === edge.id,
      ariaLabel: t("knowledge.graphEdge", { label: edge.label || t("knowledge.graphUnnamedEdge") }),
      data: {
        title: edgeLabelsVisible && (hoveredEdge === edge.id || (selection?.type === "edge" && selection.id === edge.id)) ? edge.label || t("knowledge.graphUnnamedEdge") : "",
        emphasized,
        muted: focused.hasFocus && !emphasized,
      },
    };
  }), [edgeLabelsVisible, focused, graph.edges, hoveredEdge, selection, t, visibleEdgeIds, visibleNodeIds]);
  const onNodesChange = useCallback((changes: NodeChange<EntityNode>[]) => {
    if (!active) return;
    const hasSettledPosition = changes.some((change) => change.type === "position" && !change.dragging);
    setNodes((current) => {
      const next = applyNodeChanges(changes.filter((change) => change.type !== "remove"), current);
      if (hasSettledPosition) {
        const positions = Object.fromEntries(next.map((node) => [node.id, node.position]));
        queueMicrotask(() => onViewChange?.({ positions }));
      }
      return next;
    });
    const selected = changes.find((change) => change.type === "select" && change.selected);
    if (selected?.type === "select") onSelect({ type: "node", id: selected.id });
  }, [active, onSelect, onViewChange]);
  const resetLayout = useCallback(() => {
    setNodes(initialNodes);
    onViewChange?.({ positions: Object.fromEntries(initialNodes.map(node => [node.id, node.position])) });
    requestAnimationFrame(() => void fitView({ padding: 0.18, maxZoom: 1, duration: 0 }));
  }, [fitView, initialNodes, onViewChange]);

  return <section data-zoom-tier={zoomTier} className="group/canvas @container relative h-full min-h-120 min-w-0 overflow-hidden bg-surface-subtle/45 xl:min-h-0" aria-label={t("knowledge.graphCanvas")} aria-describedby={helpId} onKeyDownCapture={(event) => {
    if (active && event.key === "Escape") { event.preventDefault(); event.stopPropagation(); onSelect(null); }
  }}>
    <p id={helpId} className="sr-only">{t("knowledge.graphDragHelp")}</p>
    <EdgeMarkerContext.Provider value={markerIds}>
    <ReactFlow<EntityNode, RelationEdge>
      nodes={visibleNodes} edges={edges} nodeTypes={nodeTypes} edgeTypes={edgeTypes}
      onlyRenderVisibleElements={!import.meta.env.VITEST}
      defaultViewport={savedView?.viewport}
      onMoveEnd={(_, viewport) => onViewChange?.({ viewport })}
      onNodesChange={onNodesChange}
      onNodeDragStop={(_, draggedNode) => {
        onViewChange?.({
          positions: Object.fromEntries(
            nodes.map((node) => [node.id, node.id === draggedNode.id ? draggedNode.position : node.position]),
          ),
        });
      }}
      onNodeClick={(_, node) => { if (active) onSelect({ type: "node", id: node.id }); }}
      onNodeMouseEnter={(_, node) => { if (active) setHoveredNode(node.id); }}
      onNodeMouseLeave={() => setHoveredNode(null)}
      onEdgesChange={(changes) => {
        if (!active) return;
        const selected = changes.find((change) => change.type === "select" && change.selected);
        if (selected?.type === "select") onSelect({ type: "edge", id: selected.id });
      }}
      onEdgeClick={(_, edge) => { if (active) onSelect({ type: "edge", id: edge.id }); }}
      onPaneClick={() => { if (active) onSelect(null); }}
      onEdgeMouseEnter={(_, edge) => { if (active) setHoveredEdge(edge.id); }} onEdgeMouseLeave={() => setHoveredEdge(null)}
      fitView={false} minZoom={0.05} maxZoom={2}
      selectNodesOnDrag={false} nodesDraggable={active} nodesConnectable={false} edgesReconnectable={false} deleteKeyCode={null}
      panOnDrag={active} zoomOnScroll={active} zoomOnPinch={active} zoomOnDoubleClick={false} nodeDragThreshold={4}
      elevateEdgesOnSelect elementsSelectable={active} proOptions={{ hideAttribution: true }} aria-label={t("knowledge.graphNetwork")}
    >
      <svg aria-hidden="true" className="pointer-events-none absolute size-0 overflow-hidden">
        <defs>
          <marker id={markerIds.defaultId} markerWidth="7" markerHeight="7" markerUnits="userSpaceOnUse" refX="6" refY="3.5" orient="auto">
            <path d="M0,0 L7,3.5 L0,7" className="fill-muted-foreground/60" />
          </marker>
          <marker id={markerIds.emphasizedId} markerWidth="7" markerHeight="7" markerUnits="userSpaceOnUse" refX="6" refY="3.5" orient="auto">
            <path d="M0,0 L7,3.5 L0,7" className="fill-foreground" />
          </marker>
        </defs>
      </svg>
      <Background variant={BackgroundVariant.Dots} gap={26} size={1} color="var(--border)" />
      {selection && <Panel position="top-left" className="mt-24! max-w-[calc(100%-2rem)]"><div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-background/95 px-3 py-2 text-xs shadow-sm"><Focus size={14} className="text-muted-foreground" /><span>{t("knowledge.graphFocused", { count: focused.relatedNodes.size })}</span><Button variant="ghost" size="sm" onClick={() => void fitView({ nodes: [...focused.relatedNodes].map((id) => ({ id })), padding: 0.2, maxZoom: 1 })}>{t("knowledge.graphFocusZoom")}</Button><Button variant="ghost" size="sm" onClick={() => onSelect(null)}>{t("knowledge.graphClearSelection")}</Button></div></Panel>}
      <Panel position="top-right" className="mr-3! mt-3! @2xl:mr-4! @2xl:mt-4!"><ViewportControls active={active} onReset={resetLayout} /></Panel>
    </ReactFlow>
    </EdgeMarkerContext.Provider>
  </section>;
}

function toFlowNodes(graph: Graph, t: ReturnType<typeof useI18n>["t"]): EntityNode[] {
  const degree = new Map(graph.nodes.map((node) => [node.id, 0]));
  for (const edge of graph.edges) {
    if (edge.source !== edge.target) {
      degree.set(edge.source, (degree.get(edge.source) ?? 0) + 1);
      degree.set(edge.target, (degree.get(edge.target) ?? 0) + 1);
    }
  }
  return graph.nodes.map((entity) => ({
    id: entity.id,
    type: "entity",
    position: { x: entity.x - nodeWidth / 2, y: entity.y - nodeHeight / 2 },
    initialWidth: nodeWidth,
    initialHeight: nodeHeight,
    data: { entity, focused: false, related: false, muted: false, size: degreeSize(degree.get(entity.id) ?? 0), labelsVisible: true },
    ariaLabel: t("knowledge.graphNode", { label: entity.label }),
  }));
}

function mergeNodeData(current: EntityNode[], next: EntityNode[]) {
  const currentById = new Map(current.map((node) => [node.id, node]));
  return next.map((node) => {
    const prior = currentById.get(node.id);
    return prior ? { ...node, position: prior.position } : node;
  });
}

function restorePositions(nodes: EntityNode[], positions?: GraphCanvasState["positions"]) {
  if (!positions) return nodes;
  return nodes.map(node => positions[node.id] ? { ...node, position: positions[node.id] } : node);
}

function compareTopologyEdge(left: string[], right: string[]) { return left.join("\u0000").localeCompare(right.join("\u0000")); }
function degreeSize(degree: number): NodeSize { return degree >= 6 ? "large" : degree >= 2 ? "medium" : "small"; }
function nodeDiameter(size: NodeSize) { return size === "large" ? 36 : size === "medium" ? 28 : 20; }

function focusGraph(graph: Graph, selection: GraphSelection, hoveredNode: string | null) {
  const selectedEdge = selection?.type === "edge" ? graph.edges.find((edge) => edge.id === selection.id) : undefined;
  const nodeId = selection?.type === "node" ? selection.id : hoveredNode;
  const relatedNodes = new Set<string>();
  const emphasizedEdges = new Set<string>();
  const focusedNodes = new Set<string>();
  if (nodeId) {
    focusedNodes.add(nodeId);
    relatedNodes.add(nodeId);
    for (const edge of graph.edges) {
      if (edge.source !== nodeId && edge.target !== nodeId) continue;
      relatedNodes.add(edge.source);
      relatedNodes.add(edge.target);
      emphasizedEdges.add(edge.id);
    }
  } else if (selectedEdge) {
    relatedNodes.add(selectedEdge.source);
    relatedNodes.add(selectedEdge.target);
    emphasizedEdges.add(selectedEdge.id);
  }
  return { focusedNodes, relatedNodes, emphasizedEdges, hasFocus: relatedNodes.size > 0 };
}

function ViewportControls({ active, onReset }: { active: boolean; onReset: () => void }) {
  const { t } = useI18n();
  const { zoom } = useViewport();
  const { zoomIn, zoomOut, fitView } = useReactFlow();
  return <div className="flex items-center gap-0.5 rounded-lg border border-border bg-background/95 p-1 shadow-sm" aria-label={t("knowledge.graphViewControls")}>
    <Button variant="ghost" size="icon" aria-label={t("knowledge.graphZoomOut")} title={t("knowledge.graphZoomOut")} disabled={!active || zoom <= 0.05} onClick={() => void zoomOut()}><ZoomOut size={16} /></Button>
    <span className="w-10 text-center text-xs tabular-nums text-muted-foreground" aria-live="polite">{Math.round(zoom * 100)}%</span>
    <Button variant="ghost" size="icon" aria-label={t("knowledge.graphZoomIn")} title={t("knowledge.graphZoomIn")} disabled={!active || zoom >= 2} onClick={() => void zoomIn()}><ZoomIn size={16} /></Button>
    <span className="mx-1 h-4 border-l border-border" />
    <Button variant="ghost" size="icon" aria-label={t("knowledge.graphFit")} title={t("knowledge.graphFit")} disabled={!active} onClick={() => void fitView({ padding: 0.18, maxZoom: 1 })}><Maximize size={16} /></Button>
    <Button variant="ghost" size="icon" aria-label={t("knowledge.graphRelayout")} title={t("knowledge.graphRelayout")} disabled={!active} onClick={onReset}><RotateCcw size={16} /></Button>
  </div>;
}

function Entity({ data }: NodeProps<EntityNode>) {
  const { t } = useI18n();
  const tone = graphToneClasses[graphNodeTone(data.entity.entityType, t)];
  return <div title={data.entity.label} className={cn("group relative h-28 w-39 cursor-grab text-center transition-opacity duration-150 active:cursor-grabbing motion-reduce:transition-none", data.muted && "opacity-20")}>
    <Handle type="target" position={Position.Left} className="pointer-events-none! invisible! border-0! bg-transparent!" />
    <div className={cn("absolute top-1/2 left-1/2 grid -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border-2 border-background shadow-xs transition-[box-shadow,opacity,transform] duration-150 group-hover:scale-110 motion-reduce:transition-none", tone.dot, data.size === "small" ? "size-5" : data.size === "medium" ? "size-7" : "size-9", data.focused ? cn("ring-4", tone.ring) : data.related && cn("ring-2", tone.ring))}>
      <span className={cn("rounded-full", tone.soft, data.size !== "small" && "size-1.5")} />
    </div>
    {(data.labelsVisible || data.focused || data.related) && <span className={cn("absolute top-[calc(50%+24px)] inset-x-0 line-clamp-2 break-words text-sm leading-5 font-medium transition-colors duration-150 motion-reduce:transition-none group-data-[zoom-tier=far]/canvas:text-3xl group-data-[zoom-tier=far]/canvas:leading-8 group-data-[zoom-tier=mid]/canvas:text-xl group-data-[zoom-tier=mid]/canvas:leading-6", data.focused ? "text-foreground" : tone.text)}>{data.entity.label}</span>}
    <Handle type="source" position={Position.Right} className="pointer-events-none! invisible! border-0! bg-transparent!" />
  </div>;
}

function Relation({ id, source, target, data }: EdgeProps<RelationEdge>) {
  const markerIds = useContext(EdgeMarkerContext);
  const from = useInternalNode(source);
  const to = useInternalNode(target);
  if (!from || !to) return null;
  const fromSize = (from.data as EntityNode["data"]).size;
  const toSize = (to.data as EntityNode["data"]).size;
  const a = { x: from.internals.positionAbsolute.x + nodeWidth / 2, y: from.internals.positionAbsolute.y + nodeHeight / 2 };
  const b = { x: to.internals.positionAbsolute.x + nodeWidth / 2, y: to.internals.positionAbsolute.y + nodeHeight / 2 };
  const dx = b.x - a.x; const dy = b.y - a.y;
  const distance = Math.max(1, Math.hypot(dx, dy));
  const self = source === target;
  const start = { x: a.x + dx / distance * (nodeDiameter(fromSize) / 2 + 6), y: a.y + dy / distance * (nodeDiameter(fromSize) / 2 + 6) };
  const end = { x: b.x - dx / distance * (nodeDiameter(toSize) / 2 + 8), y: b.y - dy / distance * (nodeDiameter(toSize) / 2 + 8) };
  const selfRadius = nodeDiameter(fromSize) / 2 + 6;
  const path = self ? `M ${a.x + selfRadius * 0.7} ${a.y - selfRadius * 0.7} C ${a.x + 68} ${a.y - 76},${a.x - 68} ${a.y - 76},${a.x - selfRadius * 0.7} ${a.y - selfRadius * 0.7}` : `M ${start.x} ${start.y} L ${end.x} ${end.y}`;
  const marker = data?.emphasized ? markerIds.emphasizedId : markerIds.defaultId;
  return <g className={data?.muted ? "opacity-15" : "opacity-100"}>
    <BaseEdge id={id} path={path} markerEnd={`url(#${marker})`} interactionWidth={20} className={cn("[vector-effect:non-scaling-stroke]", data?.emphasized ? "stroke-foreground! stroke-[1.5]!" : "stroke-muted-foreground/60! stroke-[1.25]!")} />
    {data?.title && <text x={self ? a.x : (a.x + b.x) / 2} y={self ? a.y - 56 : (a.y + b.y) / 2 - 7} textAnchor="middle" className="pointer-events-none fill-foreground stroke-background stroke-[6] text-xs font-medium [paint-order:stroke] [stroke-linejoin:round]">{data.title.length > 36 ? `${data.title.slice(0, 35)}…` : data.title}</text>}
  </g>;
}
