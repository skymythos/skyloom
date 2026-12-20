import "@xyflow/react/dist/style.css";
import { useEffect, useMemo, useRef, useState } from "react";
import { Background, BackgroundVariant, Controls, Handle, MarkerType, Position, ReactFlow, ReactFlowProvider, useNodesInitialized, useReactFlow, type Connection, type Edge, type Node, type NodeProps } from "@xyflow/react";
import { Plus, Trash2 } from "lucide-react";
import type { Capability, FlowStep, RunEnvironment } from "../../lib/fusion-agents/contract";
import { dependencyError, environmentGaps, stepEnvironmentId } from "../../lib/fusion-agents/flow-rules";
import type { MessageKey } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { Button } from "../ui/button";
import { useConsolePreferences } from "../console-preferences";
import { useI18n } from "../use-i18n";

/** 只读画布上一步的运行状态：status 是内核节点状态，label 是页面显示的文字。 */
export type StepStatus = { status: string; label: MessageKey };

type StepNode = Node<{ step: FlowStep; versioned: boolean; blocked: boolean; envName: string | null; runStatus: StepStatus | null }, "step">;

const STATUS_CARD: Record<string, string> = {
  succeeded: "border-success bg-success-soft",
  failed: "border-destructive bg-destructive-soft",
  running: "border-info bg-info-soft",
  waiting: "border-warning bg-warning-soft",
  blocked: "opacity-60",
  canceled: "opacity-60",
};
const STATUS_TEXT: Record<string, string> = {
  succeeded: "text-success", failed: "text-destructive", running: "text-info", waiting: "text-warning",
};

function StepCard({ data, selected }: NodeProps<StepNode>) {
  const { t } = useI18n();
  const run = data.runStatus;
  const directSummary = data.step.capabilities.length > 0
    ? t("automation.hub.directCapabilitiesCount", { count: data.step.capabilities.length })
    : t("automation.hub.directSummary");
  const version = data.step.managedAgentRef;
  const summaryText = version
    ? t("automation.managedAgent.versionLabel", { name: data.step.agentName || version.agentId, version: version.version })
    : data.versioned
      ? t("automation.managedAgent.pendingBinding")
      : data.step.agentRef
        ? `${data.step.agentName ?? data.step.agentRef.employeeId ?? data.step.agentRef.assetId} · ${data.step.agentRef.employeeRevision ?? data.step.agentRef.version}`
        : directSummary;
  return (
    <div data-status={run?.status} className={cn("grid w-44 gap-0.5 rounded-lg border bg-surface-raised px-3 py-2 shadow-console-card", selected ? "border-console-secondary" : "border-border", data.blocked && "border-destructive", run && STATUS_CARD[run.status])}>
      <Handle type="target" position={Position.Left} className="!size-2 !bg-console-secondary" />
      <span className="flex min-w-0 items-center justify-between gap-2"><span className="truncate text-sm font-semibold text-foreground">{data.step.name}</span>{data.envName && <span className="shrink-0 rounded-full bg-surface-subtle px-1.5 text-xs text-console-secondary">{data.envName}</span>}</span>
      <span className={cn("flex min-w-0 items-center justify-between gap-2 text-xs", run ? STATUS_TEXT[run.status] ?? "text-muted-foreground" : data.blocked ? "text-destructive" : "text-muted-foreground")}>
        <span className="truncate" title={summaryText}>{summaryText}</span>
        {run && <span className="shrink-0">{t(run.label)}</span>}
      </span>
      <Handle type="source" position={Position.Right} className="!size-2 !bg-console-secondary" />
    </div>
  );
}
const nodeTypes = { step: StepCard };

/** 没有坐标的步骤按依赖深度排列。 */
function layoutSteps(steps: FlowStep[]) {
  const depth = new Map<string, number>();
  const depthOf = (step: FlowStep, seen = new Set<string>()): number => {
    if (depth.has(step.id)) return depth.get(step.id)!;
    if (seen.has(step.id)) return 0;
    seen.add(step.id);
    const parents = step.dependsOn.map((id) => steps.find((s) => s.id === id)).filter((s): s is FlowStep => !!s);
    const value = parents.length ? Math.max(...parents.map((p) => depthOf(p, seen))) + 1 : 0;
    depth.set(step.id, value);
    return value;
  };
  const rows = new Map<number, number>();
  return steps.map((step) => {
    if (step.position) return step.position;
    const d = depthOf(step);
    const row = rows.get(d) ?? 0;
    rows.set(d, row + 1);
    return { x: 40 + d * 260, y: 40 + row * 110 };
  });
}

/** environmentId 是编排的默认环境；步骤可以指定其他环境。 */
/** selectedId 是右侧面板正在编辑的步骤；点击空白处调用 onClear 回到编排设置。className 设置画布尺寸。 */
type BaseProps = { steps: FlowStep[]; authoringVersion?: 2; environmentId: string; environments: RunEnvironment[]; className?: string };
type EditProps = BaseProps & { readOnly?: false; catalog: Capability[]; statuses?: Record<string, StepStatus>; onOpen: (id: string) => void; onChange: (steps: FlowStep[]) => void; onAdd: () => void; selectedId?: string | null; onClear?: () => void };
/** 只读：不能拖动、连线、选择和增删步骤；statuses 按步骤 ID 给节点叠加运行状态颜色。 */
type ViewProps = BaseProps & { readOnly: true; statuses: Record<string, StepStatus> };
type CanvasProps = EditProps | ViewProps;

export function FlowCanvas(props: CanvasProps) {
  return <ReactFlowProvider><CanvasBody {...props} /></ReactFlowProvider>;
}

/** 容器尺寸变化时重新适配画布，窗口缩放与分栏时节点保持可见。 */
function useFitOnResize() {
  const ref = useRef<HTMLDivElement>(null);
  const { fitView } = useReactFlow();
  const initialized = useNodesInitialized();
  useEffect(() => { if (initialized) void fitView({ padding: 0.3 }); }, [initialized, fitView]);
  useEffect(() => {
    const element = ref.current;
    if (!element || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => { void fitView({ padding: 0.3 }); });
    observer.observe(element);
    return () => observer.disconnect();
  }, [fitView]);
  return ref;
}

function CanvasBody(props: CanvasProps) {
  const { steps, authoringVersion, environmentId, environments, className } = props;
  const edit = props.readOnly ? null : props;
  const statuses = props.statuses ?? null;
  const selectedId = edit?.selectedId ?? null;
  const { t } = useI18n();
  const { resolvedTheme } = useConsolePreferences();
  const controlLabels = useMemo(() => ({
    "controls.ariaLabel": t("agents.flows.canvasControls"), "controls.zoomIn.ariaLabel": t("agents.flows.canvasZoomIn"),
    "controls.zoomOut.ariaLabel": t("agents.flows.canvasZoomOut"), "controls.fitView.ariaLabel": t("agents.flows.canvasFitView"),
  }), [t]);
  const containerRef = useFitOnResize();
  const [error, setError] = useState<MessageKey | null>(null);
  const [selectedEdge, setSelectedEdge] = useState<string | null>(null);
  const positions = useMemo(() => layoutSteps(steps), [steps]);
  const envById = useMemo(() => new Map(environments.map((env) => [env.id, env])), [environments]);
  const baseNodes = useMemo<StepNode[]>(() => {
    const envIdOf = (step: FlowStep) => stepEnvironmentId({ environmentId, mode: "multi" }, step);
    return steps.map((step, i) => {
      const env = envById.get(envIdOf(step));
      const envName = envIdOf(step) !== environmentId ? env?.name ?? t("agents.flows.deletedEnvironment") : null;
      return {
        id: step.id,
        type: "step",
        position: positions[i],
        selected: false,
        data: { step, envName, versioned: authoringVersion === 2, blocked: !!edit && (env ? environmentGaps(step, env, edit.catalog, t).length > 0 : !!envIdOf(step) || authoringVersion !== 2), runStatus: statuses?.[step.id] ?? null },
      };
    });
  }, [steps, positions, envById, environmentId, authoringVersion, edit, statuses, t]);
  const nodes = useMemo(
    () => baseNodes.map((node) => (node.id === selectedId ? { ...node, selected: true } : node)),
    [baseNodes, selectedId],
  );
  const edges: Edge[] = useMemo(() => {
    const envOf = (id: string) => { const step = steps.find((s) => s.id === id); return step ? stepEnvironmentId({ environmentId, mode: "multi" }, step) : environmentId; };
    return steps.flatMap((s) => s.dependsOn.map((source) => ({
      id: `${source}->${s.id}`, source, target: s.id, markerEnd: { type: MarkerType.ArrowClosed }, selected: selectedEdge === `${source}->${s.id}`,
      label: envOf(source) !== envOf(s.id) ? t("agents.flows.crossEnvironment") : undefined,
    })));
  }, [steps, selectedEdge, environmentId, t]);

  const connect = (c: Connection) => {
    if (!c.source || !c.target) return;
    const message = dependencyError(steps, c.source, c.target);
    setError(message);
    if (!message) edit?.onChange(steps.map((s) => (s.id === c.target ? { ...s, dependsOn: [...s.dependsOn, c.source!] } : s)));
  };
  const removeEdge = () => {
    const [source, target] = (selectedEdge ?? "").split("->");
    edit?.onChange(steps.map((s) => (s.id === target ? { ...s, dependsOn: s.dependsOn.filter((d) => d !== source) } : s)));
    setSelectedEdge(null);
  };

  return (
    <div ref={containerRef} className={cn("relative h-80 overflow-hidden rounded-lg bg-surface-subtle @3xl:h-112", className)} data-slot="flow-canvas">
      {/* 画布嵌在可滚动的页面中：滚轮用于滚动页面，缩放用左下角按钮或触控板捏合。 */}
      <ReactFlow nodes={nodes} edges={edges} nodeTypes={nodeTypes} onlyRenderVisibleElements={!import.meta.env.VITEST} onConnect={connect} nodesDraggable={!!edit} nodesConnectable={!!edit} elementsSelectable={!!edit} fitView fitViewOptions={{ padding: 0.3 }} minZoom={0.4} maxZoom={1.5} zoomOnScroll={false} preventScrolling={false} proOptions={{ hideAttribution: true }} colorMode={resolvedTheme} ariaLabelConfig={controlLabels}
        onNodeClick={(_, node) => edit?.onOpen(node.id)}
        onNodeDragStop={(_, node) => edit?.onChange(steps.map((s) => (s.id === node.id ? { ...s, position: node.position } : s)))}
        onEdgeClick={(_, edge) => edit && setSelectedEdge(edge.id)}
        onPaneClick={() => { setSelectedEdge(null); setError(null); edit?.onClear?.(); }}>
        <Background variant={BackgroundVariant.Dots} gap={22} size={1} color="var(--border)" />
        <Controls position="bottom-left" showInteractive={false} />
      </ReactFlow>
      {edit && (
        <div className="absolute top-3 right-3 flex gap-2">
          {selectedEdge && <Button variant="outline" size="sm" onClick={removeEdge}><Trash2 className="size-3.5" aria-hidden="true" />{t("agents.flows.deleteLink")}</Button>}
          <Button variant="outline" size="sm" data-coach-target="add-step" onClick={edit.onAdd}><Plus className="size-3.5" aria-hidden="true" />{t("agents.flows.addStep")}</Button>
        </div>
      )}
      {error && <p role="alert" className="absolute bottom-3 left-1/2 -translate-x-1/2 rounded-full bg-destructive px-3 py-1.5 text-xs text-surface-raised">{t(error)}</p>}
    </div>
  );
}
