import { createContext, useContext, useMemo, useRef, useState } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import "@xyflow/react/dist/style.css";
import dagre from "@dagrejs/dagre";
import { Background, Handle, MarkerType, Position, ReactFlow, type Connection, type Edge, type Node, type NodeProps, type ReactFlowInstance } from "@xyflow/react";
import { Bot, GitBranch, Layers, Maximize, Terminal, ZoomIn, ZoomOut } from "lucide-react";
import { currentWorkNodeDefinition } from "../lib/flow-registry-definition";
import { getEmployeeWorkNodeDefinition, listWorkNodeDefinitions, type FlowWorkNodeDefinition } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { WorkNodeDefinition } from "../lib/types";
import { cn } from "../lib/utils";
import { useConsolePreferences } from "./console-preferences";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";

type FlowNode = Node<{ node: FlowWorkNodeDefinition; workspaceId?: string; selected: boolean; onSelect: (id: string) => void }, "flow">;
type EmployeeSummaryState = { displayName?: string; model?: string; agentRuntime?: string; isError: boolean };
type FlowCanvasSharedData = {
  worknodeDefs: WorkNodeDefinition[];
  employeeById: ReadonlyMap<string, EmployeeSummaryState>;
};
const FlowCanvasSharedDataContext = createContext<FlowCanvasSharedData>({
  worknodeDefs: [],
  employeeById: new Map(),
});

function resolveReferencedSpec(node: FlowWorkNodeDefinition, worknodeDefs: WorkNodeDefinition[], workspaceId?: string) {
  if (!node.template) return undefined;
  const referencedDef = currentWorkNodeDefinition(node.template.name, worknodeDefs, workspaceId, node.template.workspaceId);
  return referencedDef?.draft?.spec
    ?? referencedDef?.releases.find((item) => item.version === referencedDef.tags.latest)?.spec
    ?? referencedDef?.releases[0]?.spec;
}

function DefinitionNode({ data }: NodeProps<FlowNode>) {
  const { t } = useI18n();
  const { worknodeDefs } = useContext(FlowCanvasSharedDataContext);
  const node = data.node;
  const referenced = Boolean(node.template);
  const referencedSpec = resolveReferencedSpec(node, worknodeDefs, data.workspaceId);
  const employeeId = node.employee?.id ?? referencedSpec?.employee?.id;

  return (
    <div className={cn(
      "w-60 rounded-xl border bg-surface-raised text-left shadow-console-card",
      data.selected ? "border-info ring-3 ring-info/10" : referenced ? "border-info/40" : "border-border",
    )}>
      <Handle type="target" position={Position.Top} className="size-2! border-2! border-surface! bg-console-tertiary!" />
      <Button
        variant="ghost"
        className={cn(
          "h-auto w-full justify-between gap-2 rounded-t-xl rounded-b-none border-b border-border px-3.5 py-2.5",
          referenced ? "bg-info-soft/40" : "bg-surface-subtle/60",
        )}
        onClick={() => data.onSelect(node.id)}
      >
        <span className="flex min-w-0 items-center gap-1.5">
          {referenced ? <Layers className="size-3.5 shrink-0 text-info" /> : <GitBranch className="size-3.5 shrink-0 text-muted-foreground" />}
          <strong className="min-w-0 truncate text-xs font-semibold text-foreground">{node.title || node.id}</strong>
        </span>
        <Badge tone={referenced ? "info" : "default"} className="shrink-0">
          {t(referenced ? "resourceLifecycle.referenceNodeBadge" : "resourceLifecycle.inlineNodeBadge")}
        </Badge>
      </Button>
      <div className="grid gap-2 px-3.5 py-2.5">
        {referenced && node.template && (
          <code className="block truncate font-mono text-3xs text-info">{node.template.name}</code>
        )}
        {employeeId && data.workspaceId ? (
          <EmployeeSummary employeeId={employeeId} />
        ) : (
          <>
            <span className="flex items-center gap-2 text-xs">
              <Bot className="size-4 shrink-0 text-muted-foreground" />
              <span className="truncate">{referencedSpec?.title || node.template?.name || t("workflow.agent.embedded")}</span>
            </span>
            <span className="flex flex-wrap gap-x-3 gap-y-1 text-3xs text-muted-foreground">
              <span className="max-w-full truncate">{referencedSpec?.model || node.model || t("workflow.agent.inherit")}</span>
              <span className="flex items-center gap-1">
                <Terminal className="size-3" />
                {referencedSpec?.agentRuntime || node.agentRuntime || t("workflow.agent.runtimeDefault")}
              </span>
            </span>
          </>
        )}
      </div>
      <div className={cn(
        "flex items-center justify-between gap-1.5 rounded-b-xl border-t border-border px-3.5 py-2 text-3xs text-muted-foreground",
        referenced ? "bg-info-soft/20" : "bg-muted/30",
      )}>
        <span className="flex min-w-0 items-center gap-1 truncate">
          <Layers className="size-3 shrink-0" />
          <span className="truncate">{t(referenced ? "resourceLifecycle.referencedFromLibrary" : "resourceLifecycle.inlineFlowNode")}</span>
        </span>
        <code className="shrink-0 font-mono">#{node.id}</code>
      </div>
      <Handle type="source" position={Position.Bottom} className="size-2! border-2! border-surface! bg-console-tertiary!" />
    </div>
  );
}

function EmployeeSummary({ employeeId }: { employeeId: string }) {
  const { t } = useI18n();
  const { employeeById } = useContext(FlowCanvasSharedDataContext);
  const employee = employeeById.get(employeeId);
  return <><span className="flex items-center gap-2 text-xs"><Bot className="size-4 shrink-0 text-muted-foreground" /><span className="truncate">{employee?.displayName || t(employee?.isError ? "workflow.agent.blocked" : "workflow.agent.loading")}</span></span><span className="flex flex-wrap gap-x-3 gap-y-1 text-3xs text-muted-foreground"><span className="max-w-full truncate">{employee?.model || "—"}</span><span className="flex items-center gap-1"><Terminal className="size-3" />{employee?.agentRuntime || "—"}</span></span></>;
}

const nodeTypes = { flow: DefinitionNode };

export function validFlowConnection(worknodes: FlowWorkNodeDefinition[], source: string, target: string): boolean {
  if (source === target || !worknodes.some((node) => node.id === source) || !worknodes.some((node) => node.id === target)) return false;
  if (worknodes.find((node) => node.id === target)?.dependsOn?.includes(source)) return false;
  const pending = [source];
  const visited = new Set<string>();
  while (pending.length) {
    const current = pending.pop()!;
    if (current === target) return false;
    if (visited.has(current)) continue;
    visited.add(current);
    pending.push(...(worknodes.find((node) => node.id === current)?.dependsOn ?? []));
  }
  return true;
}

const noopSelect = () => {};

export function FlowDefinitionCanvas({ worknodes, selectedId, onSelect, workspaceId, onConnect }: { worknodes: FlowWorkNodeDefinition[]; selectedId?: string; onSelect: (id: string) => void; workspaceId?: string; onConnect?: (source: string, target: string) => void }) {
  const { t } = useI18n();
  const { resolvedTheme } = useConsolePreferences();
  const flow = useRef<ReactFlowInstance<FlowNode> | null>(null);
  const [positions, setPositions] = useState<Record<string, { x: number; y: number }>>({});
  const hasReferencedNode = useMemo(() => worknodes.some((node) => Boolean(node.template)), [worknodes]);
  const worknodeDefsQuery = useQuery({
    queryKey: ["worknode-definitions", workspaceId],
    queryFn: () => listWorkNodeDefinitions(workspaceId!),
    enabled: Boolean(hasReferencedNode && workspaceId),
    retry: false,
  });
  const worknodeDefs = worknodeDefsQuery.data ?? [];
  const employeeIds = useMemo(() => {
    if (!workspaceId) return [];
    const ids = new Set<string>();
    for (const node of worknodes) {
      const referencedSpec = resolveReferencedSpec(node, worknodeDefs, workspaceId);
      const id = node.employee?.id ?? referencedSpec?.employee?.id;
      if (id) ids.add(id);
    }
    return [...ids];
  }, [worknodes, worknodeDefs, workspaceId]);
  const identityQuery = useCurrentIdentity({
    enabled: Boolean(employeeIds.length && workspaceId),
  });
  const employeeQueries = useQueries({
    queries: employeeIds.map((employeeId) => ({
      queryKey: ["worknode-employee-definition", identityQuery.data?.userId, workspaceId, employeeId],
      queryFn: () => getEmployeeWorkNodeDefinition(workspaceId!, employeeId),
      enabled: Boolean(identityQuery.data && workspaceId),
      retry: false,
    })),
  });
  const sharedData = useMemo<FlowCanvasSharedData>(() => {
    const employeeById = new Map<string, EmployeeSummaryState>();
    employeeIds.forEach((employeeId, index) => {
      const result = employeeQueries[index];
      employeeById.set(employeeId, {
        displayName: result?.data?.displayName,
        model: result?.data?.spec.model,
        agentRuntime: result?.data?.spec.agentRuntime,
        isError: Boolean(result?.isError),
      });
    });
    return { worknodeDefs, employeeById };
  }, [worknodeDefs, employeeIds, employeeQueries]);
  const { nodes, edges } = useMemo(() => layoutFlow(worknodes), [worknodes]);
  const positioned = useMemo(
    () =>
      nodes.map((node) => {
        const selected = node.id === selectedId;
        return {
          ...node,
          position: positions[node.id] ?? node.position,
          selected,
          data: { ...node.data, workspaceId, selected, onSelect },
        };
      }),
    [nodes, positions, selectedId, workspaceId, onSelect],
  );
  const connect = ({ source, target }: Connection) => { if (validFlowConnection(worknodes, source, target)) onConnect?.(source, target); };
  return <div className="relative h-full min-h-72 min-w-0 bg-canvas" aria-label={t("workflow.flowDefinitionCanvas.flowDagCanvas")}>
    <FlowCanvasSharedDataContext.Provider value={sharedData}>
    <ReactFlow<FlowNode> colorMode={resolvedTheme} nodes={positioned} edges={edges} nodeTypes={nodeTypes} onlyRenderVisibleElements={!import.meta.env.VITEST} fitView fitViewOptions={{ padding: 0.18, maxZoom: 1 }} minZoom={0.25} maxZoom={1.5} nodesDraggable nodesConnectable={!!onConnect} onNodeClick={(_, node) => onSelect(node.id)} onInit={(instance) => { flow.current = instance; }} onNodesChange={(changes) => { if (changes.some((change) => change.type === "position" && change.position)) setPositions((current) => { const next = { ...current }; for (const change of changes) if (change.type === "position" && change.position) next[change.id] = change.position; return next; }); }} onConnect={connect} isValidConnection={({ source, target }) => !!source && !!target && validFlowConnection(worknodes, source, target)} deleteKeyCode={null} proOptions={{ hideAttribution: true }}><Background gap={22} size={1} /></ReactFlow>
    </FlowCanvasSharedDataContext.Provider>
    {!worknodes.length && <div className="pointer-events-none absolute inset-0 grid place-items-center text-xs text-muted-foreground">{t("workflow.flowDefinitionCanvas.noWorknodesYet")}</div>}
    <div className="absolute bottom-4 left-4 z-10 flex items-center gap-1 rounded-lg border border-border bg-surface p-1 shadow-console-card"><Button variant="ghost" size="icon" aria-label={t("workflow.agent.zoomOut")} onClick={() => void flow.current?.zoomOut()}><ZoomOut className="size-4" /></Button><Button variant="ghost" size="icon" aria-label={t("workflow.agent.zoomIn")} onClick={() => void flow.current?.zoomIn()}><ZoomIn className="size-4" /></Button><Button variant="ghost" size="icon" aria-label={t("workflow.agent.fit")} onClick={() => void flow.current?.fitView({ padding: 0.18, maxZoom: 1 })}><Maximize className="size-4" /></Button></div>
  </div>;
}

function layoutFlow(worknodes: FlowWorkNodeDefinition[]) {
  const graph = new dagre.graphlib.Graph();
  graph.setDefaultEdgeLabel(() => ({}));
  graph.setGraph({ rankdir: "TB", ranksep: 70, nodesep: 36, marginx: 24, marginy: 24 });
  const ids = new Set(worknodes.map((node) => node.id));
  worknodes.forEach((node) => graph.setNode(node.id, { width: 240, height: 172 }));
  worknodes.forEach((node) => node.dependsOn?.filter((id) => ids.has(id)).forEach((id) => graph.setEdge(id, node.id)));
  dagre.layout(graph);
  const nodes: FlowNode[] = worknodes.map((node) => { const position = graph.node(node.id); return { id: node.id, type: "flow", position: { x: position.x - 120, y: position.y - 86 }, selected: false, data: { node, selected: false, onSelect: noopSelect }, ariaLabel: node.title || node.id }; });
  const edges: Edge[] = worknodes.flatMap((node) => (node.dependsOn ?? []).filter((id) => ids.has(id)).map((id) => ({ id: `${id}:${node.id}`, source: id, target: node.id, type: "smoothstep", markerEnd: { type: MarkerType.ArrowClosed }, className: "[&_.react-flow__edge-path]:stroke-console-tertiary" })));
  return { nodes, edges };
}
