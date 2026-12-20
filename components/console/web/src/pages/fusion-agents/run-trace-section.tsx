import { useRef, useState, type RefObject } from "react";
import { Clock3, ListTree, PanelRightClose, TriangleAlert } from "lucide-react";
import { PageSearch, PageState } from "../../components/product/page";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { ComboboxControl } from "../../components/ui/combobox";
import { Table, TableBody, TableCell, TableRow } from "../../components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import type { RunDetail, RunStepSummary, RunToolCall } from "../../lib/fusion-agents/contract";
import { formatDurationMillis, formatRunCost, formatStepModelLabel } from "../../lib/fusion-agents/run-format";
import { parseStateSource } from "../../lib/fusion-agents/flow-rules";
import { runTraceRecords, type TraceSelection, type RunTraceRecord } from "../../lib/fusion-agents/run-trace-records";
import { runTimeline } from "../../lib/fusion-agents/run-timeline";
import { displayTime } from "../../lib/fusion-agents/time";
import type { MessageKey } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { ReadableDocument } from "./run-output-view";
import { useToolCalls } from "../../lib/fusion-agents/tool-trace";
import { RunToolCallRow } from "./run-tool-call";
import { RunStepAttempts } from "./run-step-attempts";

type Selection = TraceSelection;
type Kind = RunTraceRecord["kind"];
const KIND = { input: "automation.traces.input", step: "automation.traces.assistant", attempt: "automation.traces.context", context: "automation.traces.context", tool: "automation.traces.tools" } as const;
const TONE = { input: "success", step: "assistant", attempt: "success", context: "success", tool: "warning" } as const;

/** 使用 DeepSeek 的时间概览、分组事件账本与侧边检查器，只呈现已有运行事实。 */
export function RunTraceSection({ run }: { run: RunDetail }) {
  const { t } = useI18n();
  const [selection, setSelection] = useState<Selection | null>();
  const [nodeId, setNodeId] = useState("all");
  const [attemptId, setAttemptId] = useState("");
  const tools = useToolCalls(run, nodeId, attemptId);
  const calls = tools.data?.pages.flatMap((page) => page.items) ?? [];
  const attemptOptions = run.steps.filter((step) => nodeId === "all" || step.id === nodeId).flatMap((step) => (step.attempts ?? []).flatMap((attempt) => attempt.id ? [{ value: attempt.id, label: `${step.name} · ${t("automation.tools.attempt", { number: attempt.number })}` }] : []));
  const [tab, setTab] = useState("summary");
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [callsCollapsed, setCallsCollapsed] = useState(false);
  const [duration, setDuration] = useState(true);
  const [collapsed, setCollapsed] = useState(false);
  const [query, setQuery] = useState("");
  const anchor = useRef<HTMLButtonElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const q = query.trim().toLowerCase();
  const steps = run.steps.filter((step) => nodeId === "all" || step.id === nodeId);
  const records = runTraceRecords(run, t, calls).filter((record) => {
    const step = run.steps.find((item) => item.id === record.selection?.stepId);
    return (!record.selection || nodeId === "all" || record.selection.stepId === nodeId) && (!q || `${record.text} ${step?.name ?? ""} ${step?.model ?? ""} ${step?.error ?? ""}`.toLowerCase().includes(q)) && (!collapsed || record.kind !== "context") && (!callsCollapsed || record.kind !== "tool") && (!record.tool || !attemptId || record.tool.attemptId === attemptId);
  });
  const focusNode = (id: string) => { setNodeId(id); setAttemptId(""); setQuery(""); setSelection(undefined); setDetailsOpen(false); search.current?.focus(); };
  const failed = run.steps.find((item) => item.status === "failed");
  const nodeOptions = [{ value: "all", label: t("automation.traces.allNodes", { count: run.steps.length }) }, ...run.steps.map((item) => ({ value: item.id, label: `${item.name} · ${t(item.label as MessageKey)}` }))];
  const step = selection === null ? undefined : steps.find((item) => item.id === selection?.stepId) ?? steps.find((item) => item.status === "failed") ?? steps.find((item) => item.status === "running" || item.status === "waiting") ?? steps[0];
  const selected = selection?.stepId === step?.id ? selection : step ? { stepId: step.id, kind: "step" as const } : null;
  const select = (value: Selection | null) => { setSelection(value); setDetailsOpen(true); setTab(value?.kind === "attempt" ? "attempts" : value?.kind === "context" ? "input" : value === null ? "input" : "summary"); };
  const close = () => { setDetailsOpen(false); (anchor.current?.getClientRects().length ? anchor.current : search.current)?.focus(); };
  return <section aria-label={t("automation.traces.title")} className="flex h-full min-h-0 flex-col overflow-hidden">
    {(run.steps.length > 1 || attemptOptions.length > 1) && <div className="flex h-11 shrink-0 items-center justify-between gap-3 border-b border-border px-3">
      <div className="flex min-w-0 items-center gap-3">
        {run.steps.length > 1 && <div className="w-64 min-w-0"><ComboboxControl variant="ghost" ariaLabel={t("automation.traces.nodeFilter")} value={nodeId} placeholder={t("automation.traces.nodeFilter")} searchPlaceholder={t("automation.traces.searchNodes")} emptyText={t("automation.traces.noMatch")} options={nodeOptions} onChange={focusNode} /></div>}
        {attemptOptions.length > 1 && <div className="w-56 min-w-0"><ComboboxControl variant="ghost" ariaLabel={t("automation.tools.attemptFilter")} value={attemptId} placeholder={t("automation.tools.allAttempts")} searchPlaceholder={t("automation.tools.attemptFilter")} emptyText={t("automation.traces.noMatch")} options={[{ value: "", label: t("automation.tools.allAttempts") }, ...attemptOptions]} onChange={setAttemptId} /></div>}
      </div>
      {failed && <Button variant="file" size="xs" onClick={() => { focusNode(failed.id); select({ stepId: failed.id, kind: "step" }); }}><TriangleAlert className="size-3 text-destructive" />{t("automation.traces.failedNode")}</Button>}
    </div>}
    <div className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border px-2" role="toolbar" aria-label={t("automation.traces.title")}>
      <div className="flex items-center gap-1"><Button variant="file" size="xs" aria-pressed={duration} onClick={() => setDuration(!duration)}><Clock3 className="size-3" />{t("automation.traces.duration")}</Button><Button variant="file" size="xs" aria-label={t(collapsed ? "automation.traces.expand" : "automation.traces.collapse")} aria-pressed={collapsed} onClick={() => setCollapsed(!collapsed)}><ListTree className="size-3" />{t("automation.traces.rounds")}</Button><Button variant="file" size="xs" aria-pressed={callsCollapsed} onClick={() => setCallsCollapsed(!callsCollapsed)}><ListTree className="size-3" />{t("automation.traces.calls")}</Button></div>
      <PageSearch ref={search} className="w-64" label={t("automation.traces.search")} placeholder={t("automation.traces.search")} value={query} onChange={(event) => setQuery(event.target.value)} />
    </div>
    <TraceOverview run={run} calls={calls} duration={duration} focusId={nodeId} selected={step?.id} onSelect={(id) => { focusNode(id); select({ stepId: id, kind: "step" }); }} />
    {tools.isError && <div role="alert" className="flex items-center gap-3 border-b border-border px-3 py-2 text-xs"><span>{t("automation.tools.listError")}</span><Button variant="outline" size="xs" onClick={() => void tools.refetch()}>{t("automation.tools.retry")}</Button></div>}
    {tools.data?.pages[0]?.availability === "unavailable" && <p className="border-b border-border px-3 py-2 text-xs text-muted-foreground">{t("automation.tools.unavailable")}</p>}
    {!records.length && q ? <PageState kind="empty" title={t("automation.traces.noMatch")} action={<Button variant="outline" size="sm" onClick={() => setQuery("")}>{t("automation.traces.clearFilters")}</Button>} /> : <div className={cn("grid min-h-0 flex-1", detailsOpen ? "grid-cols-[minmax(0,1fr)_minmax(18rem,36%)]" : "grid-cols-1")}>
      <div className="@container/ledger min-h-0 min-w-0 overflow-auto">
        <Table className="table-fixed text-sm" aria-label={t("automation.traces.title")}>
          <TableBody>{records.map((record) => record.tool ? <RunToolCallRow key={record.id} runId={run.id} call={record.tool} nodeName={run.steps.find((step) => step.id === record.tool?.nodeId)?.name ?? record.tool.nodeId} showNode={run.steps.length > 1} contentAllowed={tools.data?.pages[0]?.contentAllowed ?? false} focusNode={focusNode} onExpand={() => setDetailsOpen(false)} /> : <LedgerRow key={record.id} record={record} step={run.steps.find((item) => item.id === record.selection?.stepId)} showNode={run.steps.length > 1} selected={detailsOpen && (record.selection ? selected?.stepId === record.selection.stepId && selected.kind === record.selection.kind && selected.attempt === record.selection.attempt : selection === null)} anchor={anchor} onSelect={() => select(record.selection)} onFocusNode={focusNode} />)}</TableBody>
        </Table>
        {tools.hasNextPage && <Button variant="file" size="sm" className="m-3" disabled={tools.isFetchingNextPage} onClick={() => void tools.fetchNextPage()}>{t("automation.tools.loadMore")}</Button>}
      </div>
      {detailsOpen && <TraceInspector run={run} step={step} onFocusNode={focusNode} tab={tab} onTabChange={setTab} onClose={close} />}
    </div>}
  </section>;
}

function KindTag({ kind }: { kind: Kind }) {
  const { t } = useI18n();
  return <Badge tone={TONE[kind]} className="min-h-0 rounded-sm px-2 py-1 text-xs font-semibold">{t(KIND[kind])}</Badge>;
}

function LedgerRow({ record, step, showNode, selected, onSelect, onFocusNode, anchor }: { record: RunTraceRecord; step?: RunStepSummary; showNode: boolean; selected: boolean; onSelect: () => void; onFocusNode: (id: string) => void; anchor: RefObject<HTMLButtonElement | null> }) {
  const { t } = useI18n();
  return <TableRow aria-selected={selected} className="border-border/30">
    <TableCell className="relative w-28 py-0 pr-1 text-right">
      {record.kind === "step" && <span aria-hidden="true" className="absolute top-0 left-6 size-1.5 -translate-y-1/2 rounded-full bg-muted-foreground/60" />}
      <KindTag kind={record.kind} />
    </TableCell>
    <TableCell className="py-0 pl-1"><div className="flex min-w-0 items-center gap-3">
      {step && showNode && <Button variant="link" size="inline" className="max-w-32 truncate text-xs font-normal text-muted-foreground" aria-label={t("automation.traces.focusNode", { name: step.name })} onClick={() => onFocusNode(step.id)}>{step.name}</Button>}
      <Button ref={selected ? anchor : undefined} variant="file" size="inline" className="min-w-0 flex-1 justify-start rounded-none py-2 text-left text-sm font-normal" aria-label={record.label} aria-current={selected ? "true" : undefined} onClick={onSelect}><span className={cn("truncate", record.kind !== "step" && "text-muted-foreground", record.error && "text-destructive")}>{record.text || "—"}</span></Button>
    </div></TableCell>
  </TableRow>;
}

function TraceOverview({ run, calls, duration, focusId, selected, onSelect }: { run: RunDetail; calls: RunToolCall[]; duration: boolean; focusId: string; selected?: string; onSelect: (id: string) => void }) {
  const { t } = useI18n();
  const timeline = runTimeline([...run.steps, ...calls.map((call) => ({ id: `tool:${call.id}`, startedAt: call.startedAt, finishedAt: call.finishedAt }))], run.createdAtIso);
  return <div role="region" aria-label={t("automation.traces.overview")} className="grid shrink-0 grid-cols-[4rem_minmax(0,1fr)] border-b border-border py-2">
    <div className="grid grid-rows-3 pr-1 text-right text-xs leading-5 text-muted-foreground/60"><span>{t("automation.traces.input")}</span><span>{t("automation.traces.model")}</span><span>{t("automation.traces.tools")}</span></div>
    <svg viewBox="0 0 1000 60" preserveAspectRatio="none" className="h-15 w-full border-l border-border/40">
      {run.createdAtIso && <rect x="0" y="4" width="2" height="10" rx="1" className="fill-success/70" />}
      {run.steps.map((step, index) => { const span = duration ? timeline?.spans.get(step.id) : { offset: index / run.steps.length * 100, width: 100 / run.steps.length }; return span && <a key={step.id} href={`#trace-${step.id}`} aria-label={t("automation.traces.inspect", { name: step.name })} onClick={(event) => { event.preventDefault(); onSelect(step.id); }}><rect x={span.offset * 10} y="24" width={Math.max(2, span.width * 10 - 3)} height="10" rx="1" className={cn("fill-context-assistant/70", selected === step.id && "fill-context-assistant", focusId !== "all" && focusId !== step.id && "opacity-20")} /><title>{step.name} · {step.durationMillis == null ? t("automation.traces.notRecorded") : formatDurationMillis(step.durationMillis)}</title></a>; })}
      {calls.map((call, index) => { const span = duration ? timeline?.spans.get(`tool:${call.id}`) : { offset: index / calls.length * 100, width: 100 / calls.length }; return span && <a key={call.id} href={`#tool-${call.id}`} aria-label={t("automation.tools.locate", { name: call.name })} onClick={(event) => { event.preventDefault(); document.getElementById(`tool-${call.id}`)?.scrollIntoView({ block: "nearest" }); }}><rect x={span.offset * 10} y="44" width={Math.max(2, span.width * 10 - 3)} height="10" rx="1" className={cn("fill-warning", focusId !== "all" && focusId !== call.nodeId && "opacity-20")} /><title>{call.name}</title></a>; })}
    </svg>
  </div>;
}

function TraceInspector({ run, step, tab, onTabChange, onClose, onFocusNode }: { run: RunDetail; step?: RunStepSummary; tab: string; onTabChange: (tab: string) => void; onClose: () => void; onFocusNode: (id: string) => void }) {
  const { t } = useI18n();
  const node = run.flowSteps.find((item) => item.id === step?.id);
  return <aside aria-label={t("automation.traces.details")} className="flex min-h-0 min-w-0 flex-col border-l border-border" onKeyDown={(event) => { if (event.key === "Escape") { event.stopPropagation(); onClose(); } }}>
    <div className="flex h-11 shrink-0 items-center gap-2 border-b border-border px-3"><KindTag kind={step ? "step" : "input"} /><span className="min-w-0 flex-1 truncate text-xs font-medium">{step?.name ?? t("automation.traces.runInputs")}</span><Button variant="file" size="xs" aria-label={t("automation.traces.close")} onClick={onClose}><PanelRightClose className="size-3.5" /></Button></div>
    <Tabs value={tab} onValueChange={onTabChange} className="flex min-h-0 flex-1 flex-col">
      <TabsList variant="workspace" aria-label={t("automation.traces.details")} className="h-9 min-h-9 w-full justify-start overflow-x-auto px-2">
        {(["summary", "input", "output", "attempts", "raw"] as const).map((value) => <TabsTrigger key={value} variant="workspace" value={value} className="min-h-9">{t(`automation.traces.${value}`)}</TabsTrigger>)}
      </TabsList>
      <div className="min-h-0 flex-1 overflow-auto p-4 text-xs [overflow-wrap:anywhere]">
        <TabsContent value="summary"><InspectorSummary step={step} run={run} /></TabsContent>
        <TabsContent value="output"><NodeOutput step={step} /></TabsContent>
        <TabsContent value="input" className="grid gap-4">
          {node && <><div className="grid gap-2"><span className="text-muted-foreground">{t("automation.traces.task")}</span><p className="whitespace-pre-wrap font-mono leading-6">{node.task}</p></div>{node.inputs.length > 0 && <div className="grid gap-2"><span className="text-muted-foreground">{t("automation.traces.bindings")}</span><InputBindings run={run} step={node} onFocusNode={onFocusNode} /></div>}</>}
          <div className="grid gap-2"><span className="text-muted-foreground">{t("automation.traces.runInputs")}</span><ReadableDocument value={run.inputs} /></div>
        </TabsContent>
        <TabsContent value="attempts">{step?.attempts?.length ? <RunStepAttempts step={step} /> : <p className="text-muted-foreground">{t("automation.traces.emptyAttempts")}</p>}</TabsContent>
        <TabsContent value="raw"><pre aria-label={t("automation.traces.rawLabel")} className="whitespace-pre-wrap font-mono leading-6">{JSON.stringify(step ?? run.inputs, null, 2)}</pre></TabsContent>
      </div>
    </Tabs>
  </aside>;
}

function InputBindings({ run, step, onFocusNode }: { run: RunDetail; step: RunDetail["flowSteps"][number]; onFocusNode: (id: string) => void }) {
  const { t } = useI18n();
  return <dl className="grid gap-3">{step.inputs.map((field) => {
    const source = parseStateSource(field.source ?? "");
    const upstream = run.steps.find((item) => item.id === source?.stepId);
    return <div key={field.name} className="grid gap-1"><dt className="font-mono">{field.name}<span className="ml-2 text-muted-foreground">{field.type}{field.required ? " *" : ""}</span></dt><dd>{upstream && source ? <Button variant="link" size="inline" aria-label={t("automation.traces.upstream", { name: upstream.name })} onClick={() => onFocusNode(upstream.id)}>{upstream.name} · {source.output}</Button> : <code className="text-muted-foreground">{field.source ?? "—"}</code>}</dd></div>;
  })}</dl>;
}

function InspectorSummary({ run, step }: { run: RunDetail; step?: RunStepSummary }) {
  const { t, locale } = useI18n();
  if (!step) return <ReadableDocument value={run.inputs} />;
  const facts = [
    [t("agents.runs.list.status"), t(step.label as MessageKey)],
    [t("agents.term.model"), formatStepModelLabel(step.configuredModel, step.model, t)],
    [t("automation.traces.duration"), step.durationMillis == null ? "—" : formatDurationMillis(step.durationMillis)],
    [t("automation.traces.inputTokens"), step.usage?.inputTokens.toLocaleString() ?? "—"],
    [t("automation.traces.outputTokens"), step.usage?.outputTokens.toLocaleString() ?? "—"],
    [t("automation.traces.cost"), formatRunCost(step.usage ?? null, locale)],
    [t("automation.traces.started"), displayTime(step.startedAt) || t("automation.traces.notRecorded")],
    [t("automation.traces.finished"), displayTime(step.finishedAt) || t("automation.traces.notRecorded")],
  ];
  return <div className="grid gap-5"><dl className="grid grid-cols-[6rem_minmax(0,1fr)] gap-x-3 gap-y-2">{facts.map(([label, value]) => <div key={label} className="contents"><dt className="text-muted-foreground">{label}</dt><dd className="min-w-0 break-words font-mono">{value}</dd></div>)}</dl><div className="border-t border-border pt-4"><NodeOutput step={step} /></div></div>;
}

function NodeOutput({ step }: { step?: RunStepSummary }) {
  const { t } = useI18n();
  return <div className="grid gap-3">{step?.error && <p role="alert" className="whitespace-pre-wrap font-mono leading-6 text-destructive">{step.error}</p>}{step?.output ? <ReadableDocument value={step.output} /> : <p className="text-muted-foreground">{t("automation.traces.emptyOutput")}</p>}</div>;
}
