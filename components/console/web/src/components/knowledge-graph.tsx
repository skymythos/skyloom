import { formatTranslatedError } from "../lib/i18n-errors";
import { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Focus, Link2, List, Maximize2, Network, Plus, Search, SlidersHorizontal, X } from "lucide-react";
import { layoutKnowledgeGraph } from "./knowledge-graph-layout";
import { KnowledgeGraphCanvas, type GraphSelection } from "./knowledge-graph-canvas";
import { GraphInspector } from "./knowledge-graph-panels";
import { graphNeighborhood, graphNodeTone, graphToneClasses } from "./knowledge-graph-model";
import { graphTopology, type GraphCanvasState, type GraphWorkspaceState } from "./knowledge-graph-state";
import { PageFormField } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { Switch } from "./ui/switch";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { getKnowledgeGraph } from "../lib/http-api";
import type { KnowledgeGraph, KnowledgeGraphSource } from "../lib/types";
import { useI18n } from "./use-i18n";

type GraphControls = {
  query: string;
  maxDepth: number;
  maxNodes: number;
  onQuery: (value: string) => void;
  onMaxDepth: (value: number) => void;
  onMaxNodes: (value: number) => void;
};

export function KnowledgeGraphPanel({ knowledgeBaseId, controls, onOpenSource, active = true }: {
  knowledgeBaseId: string;
  controls: GraphControls;
  onOpenSource: (source: KnowledgeGraphSource) => void;
  active?: boolean;
}) {
  const { t } = useI18n();
  const [draftQuery, setDraftQuery] = useState(controls.query);
  const graph = useQuery({
    queryKey: ["knowledge-graph", knowledgeBaseId, controls.query, controls.maxDepth, controls.maxNodes],
    queryFn: () => getKnowledgeGraph({ knowledgeBaseId, query: controls.query || undefined, maxDepth: controls.maxDepth, maxNodes: controls.maxNodes }),
    enabled: Boolean(knowledgeBaseId) && active,
    retry: false,
  });
  useEffect(() => setDraftQuery(controls.query), [controls.query]);

  return <section className="flex h-full min-h-0 min-w-0 flex-1 flex-col" aria-label={t("knowledge.graphTitle")}>
    <header className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border py-2 px-6">
      <div className="flex items-center gap-2"><Network size={17} aria-hidden="true" /><h2 className="text-sm font-semibold">{t("knowledge.graphTitle")}</h2></div>
      {graph.data?.isTruncated && !graph.isError && <span className="text-2xs leading-5 text-muted-foreground" role="status">{t("knowledge.graphTruncated")}</span>}
    </header>
    {graph.isLoading || graph.isError || !graph.data?.nodes.length ? <>
      <div className="shrink-0 border-b border-border py-2 px-6"><GraphQueryForm controls={controls} draftQuery={draftQuery} onDraftQuery={setDraftQuery} /></div>
      {graph.isLoading ? <GraphState title={t("knowledge.graphLoading")} /> : graph.isError ? <GraphState {...graphFailureState(graph.error, t)} onRetry={() => void graph.refetch()} /> : <GraphState title={t(controls.query ? "knowledge.graphNoMatch" : "knowledge.graphEmpty")} detail={t(controls.query ? "knowledge.graphNoMatchHelp" : "knowledge.graphEmptyHelp")} />}
    </> : <GraphWorkspace key={`${knowledgeBaseId}:${controls.query}:${controls.maxDepth}:${controls.maxNodes}:${graphTopology(graph.data)}`} knowledgeBaseId={knowledgeBaseId} graph={graph.data} active={active} controls={controls} draftQuery={draftQuery} onDraftQuery={setDraftQuery} onOpenSource={onOpenSource} />}
  </section>;
}

function GraphQueryForm({ controls, draftQuery, onDraftQuery }: { controls: GraphControls; draftQuery: string; onDraftQuery: (value: string) => void }) {
  const { t } = useI18n();
  return <form className="flex min-w-0 items-center gap-2 w-72 flex-none" onSubmit={event => { event.preventDefault(); controls.onQuery(draftQuery.trim()); }}>
    <div className="relative min-w-0 flex-1">
      <Search className="pointer-events-none absolute top-1/2 left-3 z-10 -translate-y-1/2 text-muted-foreground" size={14} aria-hidden="true" />
      <Input className="pl-9" maxLength={256} aria-label={t("knowledge.graphSearchLabel")} placeholder={t("knowledge.graphSearchPlaceholder")} value={draftQuery} onChange={event => onDraftQuery(event.target.value)} />
    </div>
    <Button type="submit" variant="outline">{t("knowledge.graphSearchAction")}</Button>
  </form>;
}

function GraphWorkspace({ knowledgeBaseId, graph, active, controls, draftQuery, onDraftQuery, onOpenSource }: { knowledgeBaseId: string; graph: KnowledgeGraph; active: boolean; controls: GraphControls; draftQuery: string; onDraftQuery: (value: string) => void; onOpenSource: (source: KnowledgeGraphSource) => void }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const stateKey = useMemo(() => ["knowledge-graph-ui", knowledgeBaseId, controls.query, controls.maxDepth, controls.maxNodes], [knowledgeBaseId, controls.query, controls.maxDepth, controls.maxNodes]);
  const topology = useMemo(() => graphTopology(graph), [graph]);
  const [saved] = useState(() => {
    const cached = queryClient.getQueryData<GraphWorkspaceState>(stateKey);
    return cached?.topology === topology ? cached : null;
  });
  const layout = useMemo(() => layoutKnowledgeGraph(graph), [graph]);
  const [selection, setSelection] = useState<GraphSelection>(saved?.selection ?? null);
  const [nodeQuery, setNodeQuery] = useState(saved?.nodeQuery ?? "");
  const [tone, setTone] = useState(saved?.tone ?? "all");
  const [sourceId, setSourceId] = useState(saved?.sourceId ?? "all");
  const [display, setDisplay] = useState<"graph" | "list">(saved?.display ?? "graph");
  const [localSeed, setLocalSeed] = useState<string | null>(saved?.localSeed ?? null);
  const [localDepth, setLocalDepth] = useState(saved?.localDepth ?? 1);
  const [extraHops, setExtraHops] = useState(saved?.extraHops ?? 0);
  const [fitRevision, setFitRevision] = useState(0);
  const [locateNodeId, setLocateNodeId] = useState<string | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [labelsVisible, setLabelsVisible] = useState(saved?.labelsVisible ?? true);
  const [edgeLabelsVisible, setEdgeLabelsVisible] = useState(saved?.edgeLabelsVisible ?? true);
  const [focused, setFocused] = useState(false);
  const [history, setHistory] = useState<GraphSelection[]>(saved?.history ?? []);
  useEffect(() => {
    if (!focused) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented && !settingsOpen) {
        setFocused(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [focused, settingsOpen]);
  useEffect(() => {
    queryClient.setQueryData<GraphWorkspaceState>(stateKey, previous => ({
      ...previous,
      topology, selection, nodeQuery, tone, sourceId, display, localSeed, localDepth, extraHops, labelsVisible, edgeLabelsVisible, history,
      canvas: previous?.topology === topology ? previous.canvas : undefined,
    }));
  }, [queryClient, stateKey, topology, selection, nodeQuery, tone, sourceId, display, localSeed, localDepth, extraHops, labelsVisible, edgeLabelsVisible, history]);
  const saveCanvas = (canvas: Partial<GraphCanvasState>) => {
    queryClient.setQueryData<GraphWorkspaceState>(stateKey, previous => previous?.topology === topology ? {
      ...previous,
      canvas: { positions: canvas.positions ?? previous.canvas?.positions ?? {}, viewport: canvas.viewport ?? previous.canvas?.viewport },
    } : previous);
  };
  const sources = useMemo(() => {
    const entries = [...graph.nodes, ...graph.edges].flatMap(item => item.sources);
    return [...new Map(entries.map(item => [item.documentId, item.title || item.documentId])).entries()];
  }, [graph]);
  const localIds = useMemo(() => localSeed ? graphNeighborhood(graph, localSeed, localDepth + extraHops) : null, [graph, localSeed, localDepth, extraHops]);
  const canExpand = Boolean(localSeed && localIds && graphNeighborhood(graph, localSeed, localDepth + extraHops + 1).size > localIds.size);
  const sourceNodeIds = useMemo(() => {
    if (sourceId === "all") return null;
    const ids = new Set(graph.nodes.filter(node => node.sources.some(source => source.documentId === sourceId)).map(node => node.id));
    for (const edge of graph.edges) if (edge.sources.some(source => source.documentId === sourceId)) {
      ids.add(edge.source); ids.add(edge.target);
    }
    return ids;
  }, [graph, sourceId]);
  const visibleIds = useMemo(() => new Set(layout.nodes.filter(node =>
    (!localIds || localIds.has(node.id)) &&
    (tone === "all" || graphNodeTone(node.entityType, t) === tone) &&
    (!sourceNodeIds || sourceNodeIds.has(node.id))
  ).map(node => node.id)), [layout.nodes, localIds, sourceNodeIds, tone, t]);
  const visibleEdges = layout.edges.filter(edge =>
    visibleIds.has(edge.source) && visibleIds.has(edge.target) &&
    (sourceId === "all" || edge.sources.some(source => source.documentId === sourceId))
  );
  const shownNodes = layout.nodes.filter(node => visibleIds.has(node.id));
  const results = nodeQuery.trim() ? shownNodes.filter(node =>
    `${node.label} ${node.description} ${node.entityType}`.toLocaleLowerCase().includes(nodeQuery.trim().toLocaleLowerCase())
  ) : [];
  const selectedNode = selection?.type === "node" ? layout.nodes.find(node => node.id === selection.id) : undefined;
  const selectedEdge = selection?.type === "edge" ? layout.edges.find(edge => edge.id === selection.id) : undefined;
  const currentSelection = selectedNode || selectedEdge ? selection : null;

  const select = (next: GraphSelection, locate = false) => {
    if (selection && (selection.type !== next?.type || selection.id !== next?.id)) setHistory(items => [...items.slice(-9), selection]);
    if (next?.type === "node" && !visibleIds.has(next.id)) {
      setTone("all");
      setSourceId("all");
      if (localSeed) { setLocalSeed(next.id); setExtraHops(0); }
    }
    setSelection(next);
    if (locate && next?.type === "node") setLocateNodeId(next.id);
  };
  const showAll = () => {
    setLocalSeed(null); setExtraHops(0); setTone("all"); setSourceId("all"); setNodeQuery("");
    setSelection(null); setLocateNodeId(null); setFitRevision(value => value + 1);
  };
  const explore = () => {
    const seed = selectedNode?.id ?? localSeed ?? shownNodes[0]?.id;
    if (!seed) return;
    setLocalSeed(seed); setTone("all"); setSourceId("all"); setLocalDepth(1); setExtraHops(0);
    setFitRevision(value => value + 1);
  };
  const clearFilters = () => {
    showAll();
  };
  const inspector = <GraphInspector key={currentSelection ? `${currentSelection.type}:${currentSelection.id}` : "empty"} graph={layout} selection={currentSelection} onSelect={select} onClose={() => setSelection(null)} onFocus={explore} onOpenSource={onOpenSource} />;
  const nodeById = new Map(layout.nodes.map(node => [node.id, node]));

  return <section className={focused ? "@container fixed inset-0 z-[70] flex min-h-0 min-w-0 flex-col overflow-y-auto bg-background xl:overflow-hidden p-6" : "@container flex min-h-0 min-w-0 flex-1 flex-col"} aria-label={t("knowledge.knowledgeGraph.knowledgeGraphExploration")}>
    <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border py-2 px-6">
      <GraphQueryForm controls={controls} draftQuery={draftQuery} onDraftQuery={onDraftQuery} />
      <div className="flex min-w-0 flex-wrap items-center gap-2 order-2 flex-1">
        <SelectControl width="auto" ariaLabel={t("knowledge.graphType")} placeholder={t("knowledge.graphAllTypes")} value={tone} onChange={value => { setTone(value); setSelection(null); setLocateNodeId(null); setFitRevision(revision => revision + 1); }} options={[{ value: "all", label: t("knowledge.graphAllTypes") }, { value: "entity", label: t("knowledge.graphEntity") }, { value: "concept", label: t("knowledge.graphConcept") }, { value: "document", label: t("knowledge.graphDocument") }]} />
        <SelectControl width="auto" allowTruncate triggerClassName="min-w-40 max-w-64" ariaLabel={t("knowledge.knowledgeGraph.graphSourceDocuments")} placeholder={t("knowledge.knowledgeGraph.allSourceDocuments")} value={sourceId} onChange={value => { setSourceId(value); setSelection(null); setLocateNodeId(null); setFitRevision(revision => revision + 1); }} options={[{ value: "all", label: t("knowledge.knowledgeGraph.allSourceDocuments") }, ...sources.map(([value, label]) => ({ value, label }))]} />
        <Tabs value={display} onValueChange={value => setDisplay(value as "graph" | "list")}><TabsList aria-label={t("knowledge.knowledgeGraph.graphViewMode")}><TabsTrigger value="graph"><Network size={13} />{t("knowledge.knowledgeGraph.relationshipGraph")}</TabsTrigger><TabsTrigger value="list"><List size={13} />{t("knowledge.knowledgeGraph.relationships")}</TabsTrigger></TabsList></Tabs>
      </div>
      <div className="ml-auto flex shrink-0 items-center gap-1 order-3">
        <Button variant="ghost" size="icon" aria-label={t("knowledge.knowledgeGraph.graphDisplaySettings")} onClick={() => setSettingsOpen(true)}><SlidersHorizontal size={15} /></Button>
        <Button variant="ghost" size="icon" aria-label={focused ? t("knowledge.knowledgeGraph.exitFocusView") : t("knowledge.knowledgeGraph.expandFocusView")} onClick={() => setFocused(value => !value)}>{focused ? <X size={15} /> : <Maximize2 size={15} />}</Button>
      </div>
    </div>
    {nodeQuery.trim() && <div className="shrink-0 border-b border-border py-2 px-6" aria-label={t("knowledge.knowledgeGraph.graphSearchResults")}>
      <div className="mb-2 flex items-center justify-between text-2xs text-muted-foreground"><span>{t("knowledge.knowledgeGraph.nodesFoundInCurrentlyLoadedRange", { value1: results.length , count: results.length })}</span><Button variant="link" size="sm" onClick={() => setNodeQuery("")}>{t("knowledge.knowledgeGraph.clearSearch")}</Button></div>
      <div className="flex max-h-28 flex-wrap gap-2 overflow-y-auto">{results.map(node => <Button key={node.id} variant="outline" size="sm" onClick={() => select({ type: "node", id: node.id }, true)}><span className={`size-2 rounded-full ${graphToneClasses[graphNodeTone(node.entityType, t)].dot}`} />{node.label}<Focus size={12} /></Button>)}{!results.length && <p className="py-2 text-xs text-muted-foreground">{t("knowledge.graphFilterEmpty")}</p>}</div>
    </div>}
    <div className="grid min-h-0 min-w-0 flex-1 grid-cols-1 border-t border-border @3xl:grid-cols-[minmax(0,1fr)_280px] @5xl:grid-cols-[minmax(0,1fr)_310px]">
      <div className="flex min-h-0 min-w-0 flex-col">
        <div className="flex min-h-13 shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border py-0 px-6" aria-label={t("knowledge.knowledgeGraph.graphScopeToolbar")}>
          <div className="flex items-center gap-2"><Tabs value={localSeed ? "local" : "all"} onValueChange={value => value === "all" ? showAll() : explore()}><TabsList variant="underline" aria-label={t("knowledge.knowledgeGraph.graphExplorationScope")}><TabsTrigger variant="underline" value="all">{t("knowledge.knowledgeGraph.globalOverview")}</TabsTrigger><TabsTrigger variant="underline" value="local" disabled={!selectedNode && !localSeed}>{t("knowledge.knowledgeGraph.localExploration")}</TabsTrigger></TabsList></Tabs>
            {localSeed && <SelectControl width="auto" ariaLabel={t("knowledge.graphLocalDepth")} placeholder={t("knowledge.graphLocalDepth")} value={String(localDepth)} options={[1, 2, 3].map(value => ({ value: String(value), label: t("knowledge.graphDepthValue", { value }) }))} onChange={value => { setLocalDepth(Number(value)); setExtraHops(0); setFitRevision(revision => revision + 1); }} />}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {history.length > 0 && <Button variant="ghost" size="sm" onClick={() => { setSelection(history[history.length - 1]); setHistory(items => items.slice(0, -1)); }}>{t("knowledge.knowledgeGraph.previousChoice")}</Button>}
            {localSeed && <Button variant="ghost" size="sm" disabled={!canExpand} onClick={() => { setExtraHops(value => value + 1); setFitRevision(value => value + 1); }}><Plus size={13} />{canExpand ? t("knowledge.graphExpandNeighbors") : t("knowledge.knowledgeGraph.shownAllLoadedNeighbors")}</Button>}
            <span className="text-2xs text-muted-foreground">{t("knowledge.knowledgeGraph.showNodeRelationship", { value1: shownNodes.length, value2: visibleEdges.length })}</span>
          </div>
        </div>
        <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
          {display === "graph" ? <div className="relative min-h-120 min-w-0 flex-1 @3xl:min-h-0">
            <KnowledgeGraphCanvas graph={layout} selection={currentSelection} onSelect={select} visibleNodeIds={visibleIds} visibleEdgeIds={new Set(visibleEdges.map(edge => edge.id))} active={active} fitRevision={fitRevision} locateNodeId={locateNodeId} labelsVisible={labelsVisible} edgeLabelsVisible={edgeLabelsVisible} savedView={saved?.canvas} onViewChange={saveCanvas} />
            {localSeed && <div className="absolute left-3 top-3 flex max-w-[calc(100%-1.5rem)] items-center gap-2 rounded-md border border-border bg-background/95 px-3 py-2 text-2xs"><Focus size={13} /><span className="truncate">{t("knowledge.knowledgeGraph.localExploration_b60061", { value1: (nodeById.get(localSeed)?.label) ?? ""})}</span><Button variant="link" size="sm" onClick={showAll}>{t("knowledge.knowledgeGraph.exit")}</Button></div>}
            {!visibleIds.size && <div className="absolute inset-0 grid place-items-center bg-background/90 p-5"><div className="text-center"><p className="mb-3 text-sm">{t("knowledge.graphFilterEmpty")}</p><Button variant="outline" onClick={clearFilters}>{t("knowledge.graphClearFilters")}</Button></div></div>}
            <div className="pointer-events-none absolute bottom-4 left-3 flex flex-wrap gap-3 rounded-md border border-border bg-background/95 px-3 py-2 text-2xs text-muted-foreground" aria-label={t("knowledge.graphLegend")}>{(["entity", "concept", "document"] as const).map(value => <span key={value} className="inline-flex items-center gap-1.5"><span className={`size-2 rounded-full ${graphToneClasses[value].dot}`} />{t(value === "entity" ? "knowledge.graphEntity" : value === "concept" ? "knowledge.graphConcept" : "knowledge.graphDocument")}</span>)}</div>
          </div> : <div className="min-h-0 flex-1 overflow-y-auto" aria-label={t("knowledge.knowledgeGraph.graphRelationshipList")}>
            {visibleEdges.map(edge => <Button key={edge.id} variant="file" className="h-auto w-full justify-start gap-3 rounded-none border-b border-border px-4 py-4 text-left font-normal" onClick={() => select({ type: "edge", id: edge.id })}><Link2 size={14} className="shrink-0 text-muted-foreground" /><span className="min-w-0 flex-1 whitespace-normal text-xs leading-6">{nodeById.get(edge.source)?.label ?? edge.source}<span className="mx-2 text-muted-foreground">{edge.label || t("knowledge.graphUnnamedEdge")} →</span>{nodeById.get(edge.target)?.label ?? edge.target}</span><ChevronRight size={13} /></Button>)}
            {!visibleEdges.length && <p className="p-6 text-xs text-muted-foreground">{t("knowledge.knowledgeGraph.noRelationshipsMatchTheCurrentFilters")}</p>}
          </div>}
        </div>
        <div className="shrink-0 border-t border-border py-2 text-2xs text-muted-foreground px-6">{t("knowledge.graphLoadedScope")}</div>
      </div>
      <aside aria-label={t("knowledge.knowledgeGraph.graphKnowledgeAndEvidence")} className="flex min-h-0 min-w-0 flex-col border-t border-border bg-background @3xl:border-t-0 @3xl:border-l">
        <div className="flex min-h-13 shrink-0 items-center justify-between border-b border-border px-5 py-0"><span className="text-xs font-semibold">{currentSelection ? t("knowledge.knowledgeGraph.knowledgeAndEvidence") : t("knowledge.knowledgeGraph.graphOverview")}</span>{currentSelection && <Button variant="ghost" size="icon" aria-label={t("knowledge.knowledgeGraph.clearGraphSelection")} onClick={() => setSelection(null)}><X size={14} /></Button>}</div>
        {currentSelection ? inspector : <div className="p-5"><h3 className="text-base font-semibold">{t("knowledge.knowledgeGraph.discoverKnowledgeAlongRelationships")}</h3><p className="mt-3 text-xs leading-7 text-muted-foreground">{t("knowledge.knowledgeGraph.selectANodeOrRelationshipToView")}</p><h4 className="mb-3 mt-6 text-xs font-semibold">{t("knowledge.knowledgeGraph.startFromHere")}</h4>{shownNodes.slice(0, 4).map(node => <Button key={node.id} variant="file" className="mb-2 w-full gap-2" onClick={() => select({ type: "node", id: node.id }, true)}><span className={`size-2 rounded-full ${graphToneClasses[graphNodeTone(node.entityType, t)].dot}`} />{node.label}</Button>)}</div>}
      </aside>
    </div>
    <Dialog open={active && settingsOpen} title={t("knowledge.knowledgeGraph.graphDisplaySettings")} onClose={() => setSettingsOpen(false)}><div className="grid gap-4">
      <PageFormField htmlFor="knowledge-graph-loaded-filter" label={t("knowledge.graphFilterLabel")}><Input id="knowledge-graph-loaded-filter" aria-label={t("knowledge.graphFilterLabel")} placeholder={t("knowledge.graphFilterPlaceholder")} value={nodeQuery} onChange={event => setNodeQuery(event.target.value)} /></PageFormField>
      <div className="grid grid-cols-2 gap-3"><PageFormField label={t("knowledge.graphDepth")}><SelectControl ariaLabel={t("knowledge.graphDepth")} placeholder={t("knowledge.graphDepth")} value={String(controls.maxDepth)} options={[1, 2, 3].map(value => ({ value: String(value), label: t("knowledge.graphDepthValue", { value }) }))} onChange={value => controls.onMaxDepth(Number(value))} /></PageFormField><PageFormField label={t("knowledge.graphMaxNodes")}><SelectControl ariaLabel={t("knowledge.graphMaxNodes")} placeholder={t("knowledge.graphMaxNodes")} value={String(controls.maxNodes)} options={[...new Set([50, 100, 200, controls.maxNodes])].sort((a, b) => a - b).map(value => ({ value: String(value), label: t("knowledge.graphMaxNodesValue", { value }) }))} onChange={value => controls.onMaxNodes(Number(value))} /></PageFormField></div>
      <div className="flex items-center justify-between gap-4"><label htmlFor="knowledge-graph-node-labels" className="text-sm">{t("knowledge.knowledgeGraph.showNodeName")}</label><Switch id="knowledge-graph-node-labels" checked={labelsVisible} onCheckedChange={setLabelsVisible} /></div><div className="flex items-center justify-between gap-4"><label htmlFor="knowledge-graph-edge-labels" className="text-sm">{t("knowledge.knowledgeGraph.showRelationshipLabels")}</label><Switch id="knowledge-graph-edge-labels" checked={edgeLabelsVisible} onCheckedChange={setEdgeLabelsVisible} /></div><p className="border-t border-border pt-4 text-xs leading-6 text-muted-foreground">{t("knowledge.graphDragHelp")} {t("knowledge.graphLoadedScope")}</p>
    </div></Dialog>
  </section>;
}

function GraphState({ title, detail, error = false, onRetry }: { title: string; detail?: string; error?: boolean; onRetry?: () => void }) {
  const { t } = useI18n();
  return <div className="flex min-h-80 flex-1 flex-col items-center justify-center px-6 text-center" role={error ? "alert" : "status"}><Network size={30} className={error ? "text-destructive" : "text-muted-foreground"} /><h2 className="mt-4 text-sm font-semibold">{title}</h2>{detail && <p className="mt-2 max-w-sm text-xs leading-6 text-muted-foreground">{detail}</p>}{onRetry && <Button className="mt-4" variant="outline" onClick={onRetry}>{t("knowledge.graphRetryAction")}</Button>}</div>;
}

function graphFailureState(error: unknown, t: ReturnType<typeof useI18n>["t"]) {
  const value = error as { code?: string; status?: number; message?: string };
  if (value.code === "knowledge.graph_unsupported" || value.status === 501) return { title: t("knowledge.graphUnsupported"), detail: formatTranslatedError(t, error, "knowledge.graphRetry"), error: true };
  if (value.code === "knowledge.backend_unavailable" || value.status === 502) return { title: t("knowledge.graphBackendUnavailable"), detail: formatTranslatedError(t, error, "knowledge.graphRetry"), error: true };
  if (value.status === 403) return { title: t("knowledge.graphForbidden"), detail: formatTranslatedError(t, error, "knowledge.graphRetry"), error: true };
  return { title: t("knowledge.graphUnavailable"), detail: formatTranslatedError(t, error, "knowledge.graphRetry"), error: true };
}
