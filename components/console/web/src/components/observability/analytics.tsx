import { useI18n } from "../use-i18n";
import { translate, type Translator } from "../../lib/i18n";
import { useMemo, useState, type ReactNode } from "react";
import { AlertTriangle, CheckCircle2 } from "lucide-react";
import { Link } from "react-router-dom";
import type { ObservabilityRun, ObservabilitySpan } from "../../lib/types";
import type { ObservabilitySummary, ObservabilityWorkspaceReport } from "../../lib/observability-api";
import { cn } from "../../lib/utils";
import { totalIndexedRunTokens, totalTokens } from "../../lib/observability-tokens";
import { Button } from "../ui/button";
import { SelectControl } from "../ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";

export type HeatMetric = "runs" | "tokens" | "cache" | "cost" | "duration" | "errors";

export function SummaryStrip({ summary }: { summary: ObservabilitySummary }) {
  const { t, locale, formatNumber } = useI18n();
  const known = summary.knownUsageRuns;
  const finished = summary.completed + summary.failed;
  const success = finished ? summary.completed / finished * 100 : undefined;
  const rateColor = success === undefined ? "text-muted-foreground" : success >= 98 ? "text-success" : success >= 95 ? "text-warning" : "text-destructive";
  return <div className="@container min-w-0"><section className="grid grid-cols-2 border-y border-border @2xl:grid-cols-4" aria-label={t("observe.analytics.observabilitySummary")}>
    <Metric label={t("observe.analytics.executions")} value={String(summary.runs)} detail={t("observe.analytics.valueFailedValueRunningValueCanceled", { value1: summary.failed, value2: summary.running, value3: summary.canceled })} />
    <article className="min-w-0 border-r border-border px-4 py-4"><p className="text-xs text-muted-foreground">{t("observe.analytics.successRate")}</p><strong className={cn("mt-2 flex min-w-0 items-center gap-2 text-xl tabular-nums", rateColor)}><CheckCircle2 size={18} className="shrink-0" /><span className="min-w-0 truncate">{success === undefined ? "—" : `${success.toFixed(1)}%`}</span></strong><p className="mt-1 text-2xs text-muted-foreground">{summary.completed} / {finished} {t("observe.analytics.completedOrFailedExecutions")}</p><p className="mt-1 text-3xs text-muted-foreground">{t("observe.analytics.98Healthy9598AttentionLt95")}</p></article>
    <Metric label={t("observe.analytics.collectedTokens")} value={known ? compact(totalIndexedRunTokens(summary), locale) : t("observe.analytics.unknown")} detail={known ? t("observe.analytics.uncachedInputValueCacheValueOutputValue", { value1: compact(summary.inputTokens, locale), value2: compact(summary.cacheReadTokens + summary.cacheWriteTokens, locale), value3: compact(summary.outputTokens, locale) }) : t("observe.analytics.unknownValuesAreNotCountedAsZero")} />
    <Metric label={t("observe.analytics.knownCostUsd")} value={summary.knownCostRuns || summary.estimatedCostUsd > 0 ? money(summary.estimatedCostUsd, locale) : t("observe.analytics.unknown")} detail={t("observe.analytics.valueValueFullyPricedExecutionsValueAwaiting", { value1: summary.knownCostRuns, value2: summary.runs, value3: summary.unknownCostRuns })} />
  </section></div>;
}

function Metric({ label, value, detail }: { label: string; value: string; detail: string }) {
  return <article className="min-w-0 border-border px-4 py-4 odd:border-r border-b-0 border-r last:border-r-0">
    <p className="text-xs font-medium text-muted-foreground">{label}</p><strong className="mt-2 block truncate text-xl font-semibold tabular-nums">{value}</strong><p className="mt-1 truncate text-2xs text-muted-foreground" title={detail}>{detail}</p>
  </article>;
}

export function ActivityCalendar({ report, metric, onBucket }: { report: ObservabilityWorkspaceReport; metric: HeatMetric; onBucket: (start: string, end?: string) => void }) {
  const { t, locale, formatNumber } = useI18n();
  const valid = validCalendarReport(report);
  const days = valid ? aggregateBuckets(report.buckets, (start) => localParts(start, report.timezone).day) : [];
  const values = days.map((item) => metricValue(item.summary, metric));
  const max = positiveMax(values);
  if (!valid) return <p role="alert" className="py-5 text-xs text-muted-foreground">{t("observe.analytics.invalidCalendarData")}</p>;
  return <section className="min-w-0 py-5" aria-labelledby="activity-calendar-heading">
    <ChartHeader title={t("observe.analytics.activityCalendar")} detail={t("observe.analytics.displayedInValueSelectADateTo", { value1: report.timezone })} />
    <div className="mt-3 flex flex-wrap gap-1">
      {days.map((bucket, index) => {
        const value = values[index]; const level = value ? Math.max(1, Math.ceil(value / max * 4)) : 0;
        const label = `${formatDay(bucket.start, report.timezone, locale)}，${metricLabel(metric, t)} ${formatMetric(value, metric, locale)}`;
        return <Button variant="ghost" key={bucket.start} data-level={level} type="button" aria-label={t("observe.analytics.valueViewExecutions", { value1: label })} title={label} onClick={() => { const parts = localParts(bucket.start, report.timezone); const first = report.buckets.find(item => localParts(item.start, report.timezone).day === parts.day); const last = report.buckets.filter(item => localParts(item.start, report.timezone).day === parts.day).at(-1); if (first && last) onBucket(first.start, new Date(Date.parse(last.start) + (report.bucket === "day" ? 86400000 : 3600000)).toISOString()); }} className={cn("size-6 min-h-0 p-0 shrink-0 rounded-sm border border-border outline-none transition-colors focus-visible:ring-3 focus-visible:ring-focus-soft", heatLevelClass(level))} />;
      })}
    </div>
  </section>;
}

export function TimeHeatmap({ report, metric, onBucket }: { report: ObservabilityWorkspaceReport; metric: HeatMetric; onBucket: (start: string, end?: string) => void }) {
  const { t, formatNumber } = useI18n();
  const valid = validCalendarReport(report);
  const cells = useMemo(() => valid ? aggregateBuckets(report.buckets, (start) => { const part = localParts(start, report.timezone); return `${part.weekday}/${part.hour}`; }).map((bucket) => { const part = localParts(bucket.start, report.timezone); return { bucket, value: metricValue(bucket.summary, metric), weekday: part.weekday, hour: part.hour }; }) : [], [report, metric, valid]);
  const max = positiveMax(cells.map((item) => item.value));
  if (!valid) return <p role="alert" className="py-5 text-xs text-muted-foreground">{t("observe.analytics.invalidCalendarData")}</p>;
  return <section className="min-w-0 border-t border-border py-5" aria-labelledby="time-heatmap-heading">
    <ChartHeader title={t("observe.analytics.hourlyHeatmap")} detail={t("observe.analytics.rowsMondaySundayColumnsLocalHoursCross")} />
    <div className="mt-3 overflow-x-auto pb-1"><div className="grid w-max grid-cols-[2.5rem_repeat(24,1.5rem)] gap-1 text-3xs text-muted-foreground">
      <span />{Array.from({ length: 24 }, (_, hour) => <span key={hour} className="text-center">{hour % 3 === 0 ? hour : ""}</span>)}
      {Array.from({ length: 7 }, (_, weekday) => <HeatRow key={weekday} weekday={weekday} cells={cells} max={max} metric={metric} onBucket={onBucket} />)}
    </div></div>
  </section>;
}

function HeatRow({ weekday, cells, max, metric, onBucket }: { weekday: number; cells: Array<{ bucket: { start: string; summary: ObservabilitySummary }; value: number; weekday: number; hour: number }>; max: number; metric: HeatMetric; onBucket: (start: string, end?: string) => void }) {
  const { t, locale, formatNumber } = useI18n();
  const names = [t("observe.analytics.mon"), t("observe.analytics.tue"), t("observe.analytics.wed"), t("observe.analytics.thu"), t("observe.analytics.fri"), t("observe.analytics.sat"), t("observe.analytics.sun")];
  return <><span className="flex items-center">{t("observe.analytics.week")}{names[weekday]}</span>{Array.from({ length: 24 }, (_, hour) => {
    const first = cells.find((item) => item.weekday === weekday && item.hour === hour); const value = first?.value ?? 0; const level = value ? Math.max(1, Math.ceil(value / max * 4)) : 0;
    return <Button variant="ghost" key={hour} data-level={level} type="button" disabled aria-label={t("observe.analytics.valueValue00ValueValueValue", { value1: names[weekday], value2: hour, value3: metricLabel(metric, t), value4: formatMetric(value, metric, locale), value5: first ? t("workflow.detail.aggregatedAcrossWeeks") : "" })}  className={cn("size-6 min-h-0 p-0 rounded-sm border border-border outline-none focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-default", heatLevelClass(level))} />;
  })}</>;
}

export function LatencyDistribution({ runs, runHref }: { runs: ObservabilityRun[]; runHref: (run: ObservabilityRun) => string }) {
  const { t, formatNumber } = useI18n();
  const bins = [0, 1_000, 5_000, 15_000, 60_000, Number.POSITIVE_INFINITY];
  const labels = ["<1s", "1–5s", "5–15s", "15–60s", ">60s"];
  const groups = labels.map((_, index) => runs.filter((run) => run.durationMillis >= bins[index] && run.durationMillis < bins[index + 1]));
  const max = Math.max(...groups.map((group) => group.length), 1);
  return <section className="min-w-0 border-t border-border py-5"><ChartHeader title={t("observe.analytics.latencyDistribution")} detail={t("observe.analytics.onlyTheLatestValueExecutionSamplesNot", { value1: runs.length })} /><div className="mt-5 grid h-36 grid-cols-5 items-end gap-3 border-b border-border px-2">
    {groups.map((group, index) => <div key={labels[index]} className="flex h-full flex-col justify-end gap-2"><span className="text-center text-xs tabular-nums">{formatNumber(group.length)}</span>{group[0] ? <Link aria-label={t("observe.analytics.valueValueRunsViewFirstExecution", { value1: labels[index], value2: group.length })} to={runHref(group[0])} className="block h-24 outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"><svg viewBox="0 0 40 100" className="h-full w-full" preserveAspectRatio="none" aria-hidden="true"><rect x="0" y={100 - Math.max(8, group.length / max * 90)} width="40" height={Math.max(8, group.length / max * 90)} className="fill-accent/70 hover:fill-accent" /></svg></Link> : <span className="block h-24"><svg viewBox="0 0 40 100" className="h-full w-full" preserveAspectRatio="none" aria-hidden="true"><rect x="0" y="92" width="40" height="8" className="fill-surface-subtle" /></svg></span>}<span className="pb-2 text-center text-3xs text-muted-foreground">{labels[index]}</span></div>)}
  </div></section>;
}

export function ModelCostTable({ models }: { models: ObservabilityWorkspaceReport["models"] }) {
  const { t, locale, formatNumber } = useI18n();
  // A Workspace with no Run may still arrive as null from an older server; the
  // table renders empty rather than blanking the page.
  const rows = models ?? [];
  return <section className="border-t border-border py-5"><ChartHeader title={t("observe.analytics.modelsAndCost")} detail={t("observe.analytics.inputIsUncachedInputCacheIsListed")} /><Table containerClassName="mt-4" className="w-full min-w-176 text-xs"><TableHeader><TableRow>{[t("observe.analytics.model"), t("observe.analytics.runCoverage"), t("observe.labels.input"), t("observe.analytics.cacheReadWrite"), t("observe.labels.outputReasoning"), t("observe.analytics.cost")].map((item) => <TableHead key={item}>{item}</TableHead>)}</TableRow></TableHeader><TableBody>{rows.map(({ modelId, providerId, summary }) => <TableRow key={`${providerId}/${modelId}`}><TableCell><strong>{modelId}</strong><small className="mt-1 block text-muted-foreground">{providerId || t("observe.analytics.notReportedByProvider")}</small></TableCell><TableCell>{formatNumber(summary.runs)} / {formatNumber(summary.knownUsageRuns)}</TableCell><TableCell className="font-mono">{summary.knownUsageRuns ? compact(summary.inputTokens, locale) : t("observe.analytics.unknown")}</TableCell><TableCell className="font-mono">{summary.knownUsageRuns ? `${compact(summary.cacheReadTokens, locale)} / ${compact(summary.cacheWriteTokens, locale)}` : t("observe.analytics.unknown")}</TableCell><TableCell className="font-mono">{summary.knownUsageRuns ? `${compact(summary.outputTokens, locale)} / ${compact(summary.reasoningTokens, locale)}` : t("observe.analytics.unknown")}</TableCell><TableCell className="font-mono">{(summary.knownCostRuns || summary.estimatedCostUsd > 0) ? money(summary.estimatedCostUsd, locale) : t("observe.analytics.unknown")}</TableCell></TableRow>)}</TableBody></Table></section>;
}

export function RunCallHeatmap({ spans, durationMillis, onSpan }: { spans: ObservabilitySpan[]; durationMillis: number; onSpan: (span: ObservabilitySpan) => void }) {
  const { t, formatNumber } = useI18n();
  const [metric, setMetric] = useState<CallHeatMetric>("duration");
  const leaves = spans.filter((span) => (span.modelId || span.toolCallId) && !spans.some((child) => child.parentId === span.id));
  const start = Math.min(...spans.map((span) => Date.parse(span.startedAt)));
  const width = Math.max(durationMillis, 1) / 12;
  const rows = leaves.map((span) => ({ span, cells: Array.from({ length: 12 }, (_, index) => callCell(span, metric, start, width, index)) }));
  const max = positiveMax(rows.flatMap((row) => row.cells.filter((cell) => cell.known).map((cell) => cell.value)));
  return <section className="border-t border-border px-4 py-5"><div className="flex gap-3 flex-row items-start justify-between"><ChartHeader title={t("observe.analytics.callHeatmap")} detail={t("observe.analytics.eachRowIsALeafModelOr")}/><SelectControl ariaLabel={t("observe.analytics.callHeatmapMetric")} value={metric} placeholder={t("observe.analytics.selectMetric")} options={callHeatOptions(t)} triggerClassName="w-44" onChange={(value) => setMetric(value as CallHeatMetric)} /></div><div className="mt-4 overflow-x-auto"><div className="grid min-w-200 grid-cols-[minmax(11rem,1fr)_repeat(12,minmax(2.75rem,0.45fr))] gap-1 text-3xs"><span className="px-2 py-1 text-muted-foreground">{t("observe.analytics.callsRelativeTime")}</span>{Array.from({ length: 12 }, (_, index) => <span key={index} className="py-1 text-center text-muted-foreground">{Math.round(index * width)}</span>)}{rows.map(({ span, cells }) => <CallHeatRow key={span.id} span={span} cells={cells} max={max} metric={metric} onSpan={onSpan} />)}</div></div></section>;
}

type CallHeatMetric = "tokens" | "cost" | "cache" | "tools" | "duration";
type CallHeatCell = { begin: number; end: number; value: number; known: boolean; relevant: boolean };
function callHeatOptions(t: Translator = (key, values) => translate("zh-CN", key, values)) { return [{ value: "tokens", label: "Token" }, { value: "cost", label: t("observe.analytics.cost") }, { value: "cache", label: t("workflow.interface.cache") }, { value: "tools", label: t("workflow.detail.tool") }, { value: "duration", label: t("observe.analytics.duration") }]; }
function callCell(span: ObservabilitySpan, metric: CallHeatMetric, start: number, width: number, index: number): CallHeatCell {
  const begin = index * width; const end = (index + 1) * width;
  const spanStart = Date.parse(span.startedAt) - start; const spanEnd = Date.parse(span.endedAt || span.startedAt) - start;
  if (metric === "duration") { const value = Math.max(0, Math.min(end, spanEnd) - Math.max(begin, spanStart)); return { begin, end, value, known: true, relevant: value > 0 }; }
  const point = spanEnd; const completedHere = point >= begin && (index === 11 ? point <= end : point < end);
  if (!completedHere) return { begin, end, value: 0, known: true, relevant: false };
  if (metric === "cost") return { begin, end, value: span.cost.totalUsd ?? 0, known: span.cost.available, relevant: true };
  if (metric === "tokens") return { begin, end, value: totalTokens(span.tokens), known: true, relevant: true };
  if (metric === "cache") return { begin, end, value: span.tokens.cacheRead + span.tokens.cacheWrite, known: true, relevant: true };
  return { begin, end, value: span.toolCallId ? 1 : 0, known: true, relevant: Boolean(span.toolCallId) };
}
function CallHeatRow({ span, cells, max, metric, onSpan }: { span: ObservabilitySpan; cells: CallHeatCell[]; max: number; metric: CallHeatMetric; onSpan: (span: ObservabilitySpan) => void }) {
  const { t, locale, formatNumber } = useI18n();
  return <><span className="min-w-0 truncate px-2 py-3 font-medium" title={span.name}>{span.name}<small className="ml-1 text-muted-foreground">{span.toolCallId ? t("workflow.detail.tool") : span.modelId || t("workflow.detail.model")}</small></span>{cells.map((cell, index) => { const level = !cell.known || !cell.relevant ? 0 : Math.max(1, Math.ceil(cell.value / max * 4)); const display = !cell.known ? t("observe.analytics.unknown") : cell.relevant ? formatCallMetric(cell.value, metric, locale) : "—"; const label = `${span.name}，${Math.round(cell.begin)}–${Math.round(cell.end)} ms，${callHeatOptions(t).find((item) => item.value === metric)?.label} ${display}`; return <Button variant="ghost" key={index} type="button" data-level={level} disabled={!cell.relevant} aria-label={label} title={label} onClick={() => onSpan(span)} className={cn("m-0.5 flex min-h-10 items-center justify-center rounded-sm border border-border font-mono outline-none focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-default", !cell.known ? "bg-surface-subtle text-warning" : heatLevelClass(level))}>{display}</Button>; })}</>;
}
function formatCallMetric(value: number, metric: CallHeatMetric, locale: string = "zh-CN") { return metric === "cost" ? money(value, locale) : metric === "duration" ? `${Math.round(value)}ms` : compact(value, locale); }

export function UnknownUsageNotice({ summary }: { summary: ObservabilitySummary }) {
  const { t, formatNumber } = useI18n(); return summary.unknownUsageRuns ? <p className="flex items-start gap-2 border-l-2 border-warning bg-warning-soft px-3 py-2 text-xs leading-5 text-warning"><AlertTriangle className="mt-0.5 shrink-0" size={14} />{formatNumber(summary.unknownUsageRuns)} {t("observe.analytics.runsHaveNoUsageDataKnownTotals")}</p> : null; }
function ChartHeader({ title, detail }: { title: string; detail: string }) { return <header><h2 id={`${title}-heading`} className="text-sm font-semibold">{title}</h2><p className="mt-1 text-xs text-muted-foreground">{detail}</p></header>; }
function metricValue(summary: ObservabilitySummary, metric: HeatMetric) { if (metric === "runs") return summary.runs; if (metric === "tokens") return totalIndexedRunTokens(summary); if (metric === "cache") return summary.cacheReadTokens; if (metric === "cost") return summary.estimatedCostUsd; if (metric === "duration") return summary.durationMillis; return summary.failed; }
function metricLabel(metric: HeatMetric, t: Translator = (key, values) => translate("zh-CN", key, values)) { return ({ runs: t("observe.analytics.executions"), tokens: "Token", cache: t("observe.analytics.cacheRead"), cost: t("observe.analytics.cost"), duration: t("observe.analytics.duration"), errors: t("task.taskListPage.failed") })[metric]; }
function formatMetric(value: number, metric: HeatMetric, locale: string = "zh-CN") { return metric === "cost" ? money(value, locale) : metric === "duration" ? `${Math.round(value)} ms` : compact(value, locale); }
function validCalendarReport(report: ObservabilityWorkspaceReport): boolean {
  if (typeof report.timezone !== "string" || !report.timezone.trim() || !Array.isArray(report.buckets)) return false;
  try {
    new Intl.DateTimeFormat(undefined, { timeZone: report.timezone });
  } catch { return false; }
  const bucketMillis = report.bucket === "day" ? 86_400_000 : 3_600_000;
  return report.buckets.every(bucket => typeof bucket?.start === "string" && Number.isFinite(Date.parse(bucket.start))
    && Number.isFinite(new Date(Date.parse(bucket.start) + bucketMillis).getTime()));
}
function formatDay(value: string, timezone: string, locale: string = "zh-CN") { return new Intl.DateTimeFormat(locale, { timeZone: timezone, month: "short", day: "numeric" }).format(new Date(value)); }
function positiveMax(values: number[]) { const max = Math.max(...values, 0); return max > 0 ? max : 1; }
function heatLevelClass(level: number) { return cn(level === 0 && "bg-surface-subtle text-muted-foreground", level === 1 && "bg-success/20 text-foreground", level === 2 && "bg-success/40 text-foreground", level === 3 && "bg-success/65 text-success-foreground", level === 4 && "bg-success text-success-foreground"); }
function localParts(value: string, timezone: string) {
  const parts = new Intl.DateTimeFormat("en-CA", { timeZone: timezone, year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", hourCycle: "h23", weekday: "short" }).formatToParts(new Date(value));
  const get = (type: Intl.DateTimeFormatPartTypes) => parts.find((part) => part.type === type)?.value ?? "";
  return { day: `${get("year")}-${get("month")}-${get("day")}`, hour: Number(get("hour")), weekday: ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"].indexOf(get("weekday")) };
}
function aggregateBuckets(buckets: ObservabilityWorkspaceReport["buckets"], keyFor: (start: string) => string) {
  const groups = new Map<string, { start: string; summary: ObservabilitySummary }>();
  for (const bucket of buckets) { const key = keyFor(bucket.start); const current = groups.get(key); groups.set(key, { start: current?.start ?? bucket.start, summary: current ? sumSummary(current.summary, bucket.summary) : { ...bucket.summary } }); }
  return [...groups.values()];
}
function sumSummary(left: ObservabilitySummary, right: ObservabilitySummary): ObservabilitySummary {
  const result = { ...left };
  for (const key of Object.keys(result) as Array<keyof ObservabilitySummary>) result[key] = (result[key] ?? 0) + (right[key] ?? 0);
  return result;
}
export function compact(value: number, locale: string = "zh-CN") { return Intl.NumberFormat(locale, { notation: value >= 10_000 ? "compact" : "standard", maximumFractionDigits: 1 }).format(value); }
export function money(value: number, locale: string = "zh-CN") { return value > 0 && value < 0.000001 ? "<$0.000001" : new Intl.NumberFormat(locale, { style: "currency", currency: "USD", currencyDisplay: "narrowSymbol", minimumFractionDigits: 4, maximumFractionDigits: 6 }).format(value); }
