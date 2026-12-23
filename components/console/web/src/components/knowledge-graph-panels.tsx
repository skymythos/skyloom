import { useEffect, useRef } from "react";
import { ChevronRight, FileText, Focus, Network, PanelRightClose } from "lucide-react";
import type { KnowledgeGraph, KnowledgeGraphSource } from "../lib/types";
import type { GraphSelection } from "./knowledge-graph-canvas";
import { graphNodeTone, graphToneClasses } from "./knowledge-graph-model";
import { Button } from "./ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

export function GraphInspector({ graph, selection, onSelect, onClose, onFocus, onOpenSource, autoFocus = false }: {
  graph: Pick<KnowledgeGraph, "nodes" | "edges">;
  selection: GraphSelection;
  onSelect: (selection: GraphSelection) => void;
  onClose: () => void;
  onFocus: () => void;
  autoFocus?: boolean;
  onOpenSource: (source: KnowledgeGraphSource) => void;
}) {
  const { t } = useI18n();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (autoFocus) heading.current?.focus(); }, [autoFocus]);
  const node = selection?.type === "node" ? graph.nodes.find(value => value.id === selection.id) : undefined;
  const edge = selection?.type === "edge" ? graph.edges.find(value => value.id === selection.id) : undefined;
  const item = node ?? edge;
  const sourceNode = edge && graph.nodes.find(value => value.id === edge.source);
  const targetNode = edge && graph.nodes.find(value => value.id === edge.target);
  const related = node ? graph.edges.filter(value => value.source === node.id || value.target === node.id).flatMap(value => {
    const neighbor = graph.nodes.find(other => other.id === (value.source === node.id ? value.target : value.source));
    return neighbor ? [{ edge: value, node: neighbor }] : [];
  }) : [];
  const sources = item?.sources ?? [];
  const documentCount = new Set(sources.map(source => source.documentId)).size;
  const title = node?.label ?? (edge ? `${sourceNode?.label ?? edge.source} → ${targetNode?.label ?? edge.target}` : t("knowledge.graphSelect"));
  const tone = graphToneClasses[graphNodeTone(node?.entityType ?? "", t)];
  return <div className="flex h-full min-h-0 min-w-0 flex-col overflow-y-auto">
    <header className="shrink-0 p-5">
      <div className="mb-4 flex items-center justify-between gap-3"><span className={`inline-flex min-w-0 items-center gap-1.5 rounded-md px-2 py-1 text-3xs ${tone.soft} ${tone.text}`}><span className={`size-1.5 shrink-0 rounded-full ${tone.dot}`} /><span className="truncate">{node ? node.entityType || t("knowledge.graphUnknownType") : t("knowledge.graphRelation")}</span></span><Button size="icon" variant="ghost" aria-label={t("knowledge.graphCloseInspector")} onClick={onClose}><PanelRightClose size={15} /></Button></div>
      <h2 ref={heading} tabIndex={-1} className="break-words text-xl leading-7 font-semibold tracking-tight outline-none">{title}</h2>
      {edge && <p className="mt-2 break-words text-xs text-muted-foreground">{edge.label || t("knowledge.graphUnnamedEdge")}</p>}
      {item && <div className="mt-4 flex flex-wrap gap-x-4 gap-y-1 text-2xs text-muted-foreground">{node && <span>{t("knowledge.graphRelationCount", { count: related.length })}</span>}<span>{t("knowledge.graphSourceCount", { count: documentCount })}</span></div>}
      {node && <Button variant="outline" className="mt-5 w-full" onClick={onFocus}><Focus size={14} />{t("knowledge.graphExploreFrom")}</Button>}
    </header>
    {!item ? <div className="px-5 py-8 text-center"><Network className="mx-auto mb-4 text-muted-foreground" size={28} /><p className="text-xs leading-6 text-muted-foreground">{t("knowledge.graphCanvasHelp")}</p></div> :
      <Tabs defaultValue="overview" className="flex min-h-0 flex-1 flex-col">
        <TabsList variant="underline" className="mx-5" aria-label={t("knowledge.graphDetailTabs")}>
          <TabsTrigger variant="underline" value="overview">{t("knowledge.graphOverview")}</TabsTrigger>
          <TabsTrigger variant="underline" value="relations">{t("knowledge.graphRelation")}</TabsTrigger>
          <TabsTrigger variant="underline" value="sources">{t("knowledge.graphSources")}</TabsTrigger>
        </TabsList>
        <div className="min-h-0 flex-1 overflow-y-auto px-5 pb-5">
          <TabsContent value="overview" className="space-y-6 pt-5">
            <p className="whitespace-pre-wrap break-words text-xs leading-6 text-muted-foreground">{item.description || t("knowledge.graphNoDescription")}</p>
            <section><h3 className="mb-2 text-xs font-semibold">{t("knowledge.graphSources")}</h3><GraphSources sources={sources.slice(0, 2)} onOpen={onOpenSource} />{sources.length > 2 && <p className="mt-2 text-3xs leading-5 text-muted-foreground">{t("knowledge.graphMoreSources", { count: sources.length })}</p>}</section>
          </TabsContent>
          <TabsContent value="relations" className="pt-4">
            {node && (related.length ? related.map(({ edge: relation, node: neighbor }) => <Button key={relation.id} variant="file" className="h-auto min-h-16 w-full px-2 py-3 text-left" onClick={() => onSelect({ type: "node", id: neighbor.id })}><span className="min-w-0 flex-1"><span className="block truncate text-xs font-medium">{neighbor.label}</span><span className="mt-2 block truncate text-3xs font-normal text-muted-foreground">{relation.source === node.id ? "→" : "←"} {relation.label || t("knowledge.graphUnnamedEdge")}</span></span><ChevronRight size={14} className="shrink-0" /></Button>) : <p className="py-4 text-xs leading-6 text-muted-foreground">{t("knowledge.graphNoRelations")}</p>)}
            {edge && [sourceNode, targetNode].map((endpoint, index) => endpoint && <Button key={`${endpoint.id}:${index}`} variant="file" className="h-auto min-h-14 w-full py-3 text-left" onClick={() => onSelect({ type: "node", id: endpoint.id })}><span className="min-w-0 flex-1"><span className="block text-3xs font-normal text-muted-foreground">{t(index === 0 ? "knowledge.graphFrom" : "knowledge.graphTo")}</span><span className="mt-1 block truncate text-xs">{endpoint.label}</span></span><ChevronRight size={14} /></Button>)}
          </TabsContent>
          <TabsContent value="sources" className="pt-4"><GraphSources sources={sources} onOpen={onOpenSource} /></TabsContent>
        </div>
      </Tabs>}
  </div>;
}

function GraphSources({ sources, onOpen }: { sources: KnowledgeGraphSource[]; onOpen: (source: KnowledgeGraphSource) => void }) {
  const { t } = useI18n();
  if (!sources.length) return <p className="text-2xs leading-6 text-muted-foreground">{t("knowledge.graphNoSources")}</p>;
  return <div className="divide-y divide-border">{sources.map((source, index) => <Button key={`${source.documentId}:${source.documentRevisionId || source.versionId}:${source.chunkId}:${index}`} variant="ghost" className="h-auto min-h-16 w-full justify-start rounded-none px-0 py-3 text-left" onClick={() => onOpen(source)}><FileText size={14} className="shrink-0 self-start text-graph-document" /><span className="min-w-0 flex-1"><span className="block truncate text-xs font-medium">{source.title || source.documentId}</span><span className="mt-1 block text-3xs font-normal text-muted-foreground">{t("knowledge.graphSourceRevision")}</span>{source.content && <span className="mt-2 block line-clamp-3 whitespace-pre-wrap break-words text-2xs leading-5 font-normal text-muted-foreground">{source.content}</span>}</span><ChevronRight size={13} className="shrink-0" /></Button>)}</div>;
}
