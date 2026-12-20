import "@xyflow/react/dist/style.css";
import { useEffect, useMemo, useRef, useState } from "react";
import { Background, BackgroundVariant, Handle, Position, ReactFlow, ReactFlowProvider, getSmoothStepPath, useNodesInitialized, useReactFlow, type Edge, type EdgeProps, type Node, type NodeProps } from "@xyflow/react";
import { BookOpen, Check, ChevronLeft, ChevronRight, FlaskConical, Focus, MessageSquare, Search, ZoomIn, ZoomOut } from "lucide-react";
import { cn } from "../../lib/utils";
import { Button } from "../ui/button";
import { Badge } from "../ui/badge";
import { useConsolePreferences } from "../console-preferences";
import { useI18n } from "../use-i18n";
import { buildRecallGraph, type GraphSelection, type RecallGraphEvent, type RecallGraphItem, type RecallLayout, type RecallStage } from "./recall-graph-model";

type RecallGraphProps = { event: RecallGraphEvent; stage: RecallStage; replaying: boolean; onInspect: (key: string) => void };
type GraphNode = Node<RecallGraphItem & {
  event: RecallGraphEvent;
  counts: { memory: number; experience: number };
  vertical: boolean;
  lit: boolean;
  active: boolean;
  onInspect: (key: string) => void;
}, "recall">;
type GraphEdge = Edge<{ lit: boolean; label: string }, "recall">;

function RecallNode({ data }: NodeProps<GraphNode>) {
  const { t } = useI18n();
  const shell = cn("w-52 rounded-2xl border bg-background p-4 text-left transition-opacity motion-reduce:transition-none", data.lit ? "border-border opacity-100" : "border-border opacity-35", data.active && "ring-2 ring-console-secondary/30");
  const handles = <>
    {data.kind !== "query" && <Handle type="target" position={data.vertical ? Position.Top : Position.Left} isConnectable={false} className="!size-2 !border-background !bg-console-secondary" />}
    {data.kind !== "snapshot" && <Handle type="source" position={data.vertical ? Position.Bottom : Position.Right} isConnectable={false} className="!size-2 !border-background !bg-console-secondary" />}
  </>;
  if (data.selection) return <div data-recall-node={data.selection.kind}>{handles}<SelectedRecallNode selection={data.selection} shell={shell} onInspect={data.onInspect} /></div>;
  if (data.kind === "query") return <div data-recall-node="query" className={cn(shell, data.lit && "border-console-secondary/30 bg-surface-subtle")}>
    {handles}<span className="mb-3 flex items-center gap-2 text-xs text-muted-foreground"><MessageSquare aria-hidden="true" className="size-4" />{t("recallGraph.query")}</span>
    <p title={data.event.query} className="line-clamp-3 break-words text-sm font-semibold leading-6">{data.event.query}</p>
  </div>;
  const selected = data.event.selected.length;
  return <div data-recall-node="snapshot" className={cn(shell, selected > 0 && data.lit && "border-success/30 bg-success-soft/40")}>
    {handles}<span className="mb-3 flex items-center gap-2 text-xs text-muted-foreground">{selected ? <Check aria-hidden="true" className="size-4 text-success" /> : <Search aria-hidden="true" className="size-4" />}{t("recallGraph.snapshot")}</span>
    <p className="flex items-baseline gap-2"><strong className="text-3xl font-semibold tabular-nums">{selected}</strong><span className="text-sm text-muted-foreground">{t("recallGraph.items")}</span></p>
    <p className="mt-2 text-xs leading-5 text-muted-foreground">{selected ? t("recallGraph.counts", data.counts) : t("recallGraph.empty")}</p>
  </div>;
}

function SelectionMetadata({ selection }: { selection: GraphSelection }) {
  const { t } = useI18n();
  const labels = {
    validated: t("recallGraph.validated"), pending: t("recallGraph.pending"),
    not_recorded: t("recallGraph.notRecorded"), instruction: t("recallGraph.instruction"), counterexample: t("recallGraph.counterexample"),
  };
  return (
    <span className="mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-2 text-xs font-normal">
      {selection.kind === "experience" && (
        <Badge
          tone={
            selection.verification === "validated"
              ? "success"
              : selection.verification === "pending" ||
                  selection.verification === "counterexample"
                ? "warning"
                : "muted"
          }
          className="whitespace-normal leading-4"
        >
          {labels[selection.verification ?? "not_recorded"]}
        </Badge>
      )}
    </span>
  );
}

function SelectedRecallNode({ selection, shell, onInspect }: { selection: GraphSelection; shell: string; onInspect: (key: string) => void }) {
  const { t } = useI18n();
  const experience = selection.kind === "experience";
  const Icon = experience ? FlaskConical : BookOpen;
  const kind = experience ? t("recallGraph.experience") : t("recallGraph.memory");
  const title = selection.unavailable ? experience ? t("recallGraph.restrictedExperience") : t("recallGraph.restrictedMemory") : selection.title;
  return <Button type="button" variant="ghost" onClick={() => onInspect(selection.key)} aria-label={selection.unavailable ? `${title}: ${t("recallGraph.restrictedReason")}` : t("recallGraph.inspect", { kind, title })} className={cn(shell, "nodrag nopan nowheel pointer-events-auto relative h-auto min-h-36 flex-col items-stretch justify-start gap-2 whitespace-normal hover:border-console-secondary/60 hover:bg-surface-subtle", experience && "rounded-md rounded-tr-2xl border-info/40 bg-info-soft/25 hover:border-info hover:bg-info-soft/50")}>
    {experience && <span aria-hidden="true" className="absolute right-0 top-0 size-4 rounded-bl-md border-b border-l border-info/30 bg-info-soft" />}
    <span className={cn("flex items-center gap-2 text-xs font-normal", experience ? "text-info" : "text-muted-foreground")}><Icon aria-hidden="true" className="size-3.5 shrink-0" />{kind}{!selection.unavailable && selection.revision !== undefined && <span className={cn("ml-auto", experience && "mr-2")}>{t("recallGraph.revision", { revision: selection.revision })}</span>}</span>
    <span title={title} className="line-clamp-2 break-words text-sm font-semibold leading-6">{title}</span>
    {selection.unavailable ? <span className="text-xs font-normal text-muted-foreground">{t("recallGraph.restrictedReason")}</span> : <SelectionMetadata selection={selection} />}
  </Button>;
}

function RecallEdge(props: EdgeProps<GraphEdge>) {
  const [path] = getSmoothStepPath({ ...props, borderRadius: 20 });
  return <path d={path} role="img" aria-label={props.data?.label} className={cn("fill-none stroke-2 transition-colors motion-reduce:transition-none", props.data?.lit ? "stroke-console-secondary/55" : "stroke-border")} />;
}
const nodeTypes = { recall: RecallNode };
const edgeTypes = { recall: RecallEdge };
const fitOptions = { padding: 0.12, maxZoom: 1 };

/** 通用历史召回图；详情与数据授权由调用方处理，事件切换重置图内分页。 */
export function RecallGraph(props: RecallGraphProps) {
  return <ReactFlowProvider key={props.event.id}><GraphBody {...props} /></ReactFlowProvider>;
}

function useGraphLayout() {
  const container = useRef<HTMLDivElement>(null);
  const [layout, setLayout] = useState<RecallLayout>("horizontal");
  const { fitView } = useReactFlow();
  useEffect(() => {
    const element = container.current;
    if (!element) return;
    let frame = 0;
    const measure = () => {
      setLayout(element.clientWidth < 820 ? "vertical" : "horizontal");
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => void fitView(fitOptions));
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => { observer.disconnect(); cancelAnimationFrame(frame); };
  }, [fitView]);
  return { container, layout };
}

function GraphBody({ event, stage, replaying, onInspect }: RecallGraphProps) {
  const { t } = useI18n();
  const { container, layout } = useGraphLayout();
  const [page, setPage] = useState(0);
  const initialized = useNodesInitialized();
  const { fitView } = useReactFlow();
  const { resolvedTheme } = useConsolePreferences();
  const graph = useMemo(() => buildRecallGraph(event, layout, page), [event, layout, page]);
  useEffect(() => { if (page !== graph.page) setPage(graph.page); }, [page, graph.page]);
  useEffect(() => {
    if (!initialized) return;
    const frame = requestAnimationFrame(() => void fitView(fitOptions));
    return () => cancelAnimationFrame(frame);
  }, [initialized, fitView, layout, graph]);
  const nodes: GraphNode[] = graph.nodes.map(node => ({ id: node.id, type: "recall", position: node.position, focusable: false, ariaLabel: node.selection?.unavailable ? node.kind === "memory" ? t("recallGraph.restrictedMemory") : t("recallGraph.restrictedExperience") : node.selection?.title ?? (node.kind === "query" ? t("recallGraph.query") : t("recallGraph.snapshot")), data: {
    ...node, event, counts: graph.counts, vertical: layout === "vertical", lit: stage >= node.stage, active: replaying && stage === node.stage, onInspect,
  } }));
  const edges: GraphEdge[] = graph.edges.map(edge => ({ ...edge, type: "recall", focusable: false, data: {
    lit: stage >= edge.stage,
    label: edge.stage === 1 ? t("recallGraph.selectedEdge") : graph.total ? t("recallGraph.snapshotEdge") : t("recallGraph.emptyEdge"),
  } }));
  return <div ref={container} data-recall-layout={layout} className={cn("relative overflow-hidden rounded-2xl border border-border bg-muted/15", layout === "vertical" ? "h-144" : "h-104")}>
    <ReactFlow nodes={nodes} edges={edges} nodeTypes={nodeTypes} edgeTypes={edgeTypes} onlyRenderVisibleElements={!import.meta.env.VITEST} nodesDraggable={false} nodesConnectable={false} elementsSelectable={false} nodesFocusable={false} edgesFocusable={false} zoomOnScroll={false} preventScrolling={false} fitView fitViewOptions={fitOptions} minZoom={0.25} maxZoom={1.5} colorMode={resolvedTheme} proOptions={{ hideAttribution: true }} aria-label={t("recallGraph.canvas")} ariaLabelConfig={{ "node.a11yDescription.default": t("recallGraph.nodeHelp"), "controls.ariaLabel": t("recallGraph.controls") }}>
      <Background variant={BackgroundVariant.Dots} gap={22} size={1} color="var(--border)" />
    </ReactFlow>
    <GraphLegend />
    <GraphControls />
    {graph.pageCount > 1 && <div className="absolute bottom-3 left-3 flex flex-wrap items-center gap-2 rounded-xl border border-border bg-background p-1">
      <Button type="button" variant="ghost" size="sm" disabled={graph.page === 0} onClick={() => setPage(graph.page - 1)}><ChevronLeft aria-hidden="true" className="size-4" />{t("recallGraph.previous")}</Button>
      <span role="status" className="text-xs tabular-nums text-muted-foreground">{t("recallGraph.pageRange", { start: graph.start, end: graph.end, total: graph.total })}</span>
      <Button type="button" variant="ghost" size="sm" disabled={graph.page === graph.pageCount - 1} onClick={() => setPage(graph.page + 1)}>{t("recallGraph.next")}<ChevronRight aria-hidden="true" className="size-4" /></Button>
    </div>}
  </div>;
}

function GraphLegend() {
  const { t } = useI18n();
  return <div aria-label={t("recallGraph.legend")} className="pointer-events-none absolute left-4 top-4 flex gap-4 rounded-lg bg-background/90 px-2 py-1 text-xs text-muted-foreground">
    <span className="flex items-center gap-1.5"><span className="rounded-md border border-border bg-background p-1"><BookOpen aria-hidden="true" className="size-3.5" /></span>{t("recallGraph.memory")}</span>
    <span className="flex items-center gap-1.5 text-info"><span className="relative rounded-sm rounded-tr-lg border border-info/40 bg-info-soft p-1"><FlaskConical aria-hidden="true" className="size-3.5" /><span aria-hidden="true" className="absolute right-0 top-0 size-1.5 rounded-bl-sm border-b border-l border-info/40 bg-background" /></span>{t("recallGraph.experience")}</span>
  </div>;
}

function GraphControls() {
  const { t } = useI18n();
  const { fitView, zoomIn, zoomOut } = useReactFlow();
  return <div role="group" aria-label={t("recallGraph.controls")} className="absolute right-3 top-3 flex gap-1 rounded-full border border-border bg-background p-1">
    <Button type="button" size="icon" variant="ghost" aria-label={t("recallGraph.zoomOut")} onClick={() => void zoomOut()}><ZoomOut aria-hidden="true" className="size-4" /></Button>
    <Button type="button" size="icon" variant="ghost" aria-label={t("recallGraph.zoomIn")} onClick={() => void zoomIn()}><ZoomIn aria-hidden="true" className="size-4" /></Button>
    <Button type="button" size="icon" variant="ghost" aria-label={t("recallGraph.fit")} onClick={() => void fitView(fitOptions)}><Focus aria-hidden="true" className="size-4" /></Button>
  </div>;
}
