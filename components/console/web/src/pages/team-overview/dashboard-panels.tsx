import { useI18n } from "../../components/use-i18n";
import { Link } from "react-router-dom";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { rate, safeProviderHref } from "./dashboard-data";
import { MetricChart, Section, usd, useDashboardText, queryStatus } from "./dashboard-ui";
import type { DashboardSources } from "./use-dashboard";

export function DashboardTrends({ sources, onDetail }: { sources: DashboardSources; onDetail: (kind: "work" | "run") => void }) {
  const text = useDashboardText();
  const { work, runs } = sources;
  const workBuckets = work.data?.buckets ?? [];
  const buckets = runs.data?.buckets ?? [];
  const durationValues = buckets.flatMap(row => [row.summary.durationP50Millis, row.summary.durationP90Millis]).filter((value): value is number => value != null && Number.isFinite(value));
  const durationMax = Math.max(0, ...durationValues);
  const [durationUnit, durationDivisor] = durationMax < 1000 ? ["millisecondUnit", 1] as const : durationMax < 60000 ? ["secondUnit", 1000] as const : durationMax < 3600000 ? ["minuteUnit", 60000] as const : ["hourUnit", 3600000] as const;
  const { formatDateTime } = useI18n();
  const date = (value: string) => formatDateTime(value, { month: "2-digit", day: "2-digit", timeZone: runs.data?.timezone ?? "UTC" });
  return <div className="grid min-w-0 gap-6 @3xl:grid-cols-2">
    <MetricChart title={text("workTrend")} note={text("workTrendNote")} dates={workBuckets.map(row => date(row.from))} series={[{ name: text("created"), values: workBuckets.map(row => row.total) }, { name: text("succeeded"), values: workBuckets.map(row => row.succeeded) }]} status={queryStatus(work) ?? (work.data && !work.data.buckets ? <p>{text("noBuckets")}</p> : undefined)} onDetail={() => onDetail("work")} />
    <MetricChart title={text("durationTrend")} note={text("durationNote")} dates={buckets.map(row => date(row.start))} unit={text(durationUnit)} series={[{ name: "P50", values: buckets.map(row => row.summary.durationP50Millis == null ? null : row.summary.durationP50Millis / durationDivisor) }, { name: "P90", values: buckets.map(row => row.summary.durationP90Millis == null ? null : row.summary.durationP90Millis / durationDivisor) }]} status={queryStatus(runs)} onDetail={() => onDetail("run")} />
    <MetricChart title={text("costTrend")} note={text("costNote")} dates={buckets.map(row => date(row.start))} unit="USD" series={[{ name: text("cost"), values: buckets.map(row => row.summary.unknownCostRuns > 0 && row.summary.estimatedCostUsd === 0 ? null : row.summary.estimatedCostUsd) }]} status={queryStatus(runs)} onDetail={() => onDetail("run")} />
    <MetricChart title={text("reliabilityTrend")} note={text("rateNote")} dates={buckets.map(row => date(row.start))} unit="%" series={[{ name: text("rate"), values: buckets.map(row => rate(row.summary)) }]} status={queryStatus(runs)} onDetail={() => onDetail("run")} />
  </div>;
}

export function DashboardEmployees({ source, workspaceId }: { source: DashboardSources["employees"]; workspaceId: string }) {
  const text = useDashboardText();
  const data = source.isError ? undefined : source.data;
  return <Section title={text("employees")} note={text("employeeNote")} actions={data && <Badge tone={data.partial ? "warning" : "info"}>{text(data.partial ? "partial" : "connected")}</Badge>}>
    {queryStatus(source)}
    {data && <><p className="mb-3 text-xs text-muted-foreground">{text("employeeLimit")}</p>
      <Table className="min-w-3xl text-xs" aria-label={text("employees")}><TableHeader><TableRow>{["employee", "records", "succeeded", "failed", "cancelled", "other", "status"].map(key => <TableHead key={key}>{text(key as Parameters<typeof text>[0])}</TableHead>)}</TableRow></TableHeader><TableBody>{data.items.map(row => <TableRow key={row.employeeId}><TableCell><Link className="font-medium text-console-action hover:underline" to={`/w/${workspaceId}/my-ai?section=employees&employee=${encodeURIComponent(row.employeeId)}&tab=records`}>{row.name}</Link></TableCell>{[row.records, row.succeeded, row.failed, row.cancelled, row.unknown].map((value, index) => <TableCell key={index} className="tabular-nums">{value ?? text("unknown")}</TableCell>)}<TableCell>{text(row.unavailable ? "employeeUnavailable" : row.partial ? "partial" : "connected")}</TableCell></TableRow>)}</TableBody></Table>
      {!data.items.length && <p className="py-5 text-sm text-muted-foreground">{text("empty")}</p>}
    </>}
  </Section>;
}

export function DashboardMR({ source, onDetail }: { source: DashboardSources["mr"]; onDetail: () => void }) {
  const text = useDashboardText();
  const data = source.isError ? undefined : source.data;
  return <Section title={text("mr")} note={text("mrNote")}>
    {queryStatus(source)}
    {data && <><div className="grid grid-cols-4 gap-4">{(["draft", "open", "closed", "merged"] as const).map(key => <div key={key} className="border-l-2 border-border pl-3"><p className="text-xs text-muted-foreground">{text(key === "merged" ? "mergedState" : key)}</p><p className="mt-2 text-xl font-semibold tabular-nums">{data.counts[key] ?? 0}</p></div>)}</div>
      <p className="my-4 text-xs text-muted-foreground">{text("mrCoverage", { known: data.known, stale: data.stale, unknown: data.unknown })}</p>
      <dl className="grid grid-cols-2 gap-4 border-y border-border py-3">{[[text("newMr"), data.createdInPeriod], [text("merged"), data.mergedInPeriod]].map(([label, value]) => <div key={label}><dt className="text-xs text-muted-foreground">{label}</dt><dd className="mt-2 text-lg font-semibold">{value ?? text("unknown")}</dd></div>)}</dl>
      {(data.unknown > 0 || data.stale > 0) && <p className="my-3 text-xs text-warning">{text("knownMerged", { count: data.knownMergedInPeriod })}</p>}
      <p className="my-3 text-xs leading-5 text-muted-foreground">{text("mrSync")}</p>
      <Button variant="link" size="inline" onClick={onDetail}>{text("details")}</Button>
    </>}
  </Section>;
}

export function DashboardModels({ source }: { source: DashboardSources["runs"] }) {
  const text = useDashboardText();
  const data = source.isError ? undefined : source.data;
  return <Section title={text("models")} note={text("costNote")}>
    {queryStatus(source)}
    {data && <><Table className="text-xs" aria-label={text("models")}><TableHeader><TableRow>{["model", "tokens", "cost", "coverage"].map(key => <TableHead key={key}>{text(key as Parameters<typeof text>[0])}</TableHead>)}</TableRow></TableHeader><TableBody>{data.models.map(row => <TableRow key={`${row.providerId}:${row.modelId}`}><TableCell>{row.providerId} / {row.modelId}</TableCell><TableCell>{row.summary.knownUsageRuns === 0 && row.summary.runs > 0 ? text("unknown") : (row.summary.inputTokens + row.summary.outputTokens + row.summary.cacheReadTokens + row.summary.cacheWriteTokens + (row.summary.unclassifiedTokens ?? 0)).toLocaleString()}</TableCell><TableCell>{row.summary.unknownCostRuns > 0 && row.summary.estimatedCostUsd === 0 ? text("unknown") : usd(row.summary.estimatedCostUsd)}</TableCell><TableCell>{row.summary.knownCostRuns} / {row.summary.runs}</TableCell></TableRow>)}</TableBody></Table>
      {!data.models.length && <p className="py-5 text-sm text-muted-foreground">{text("empty")}</p>}
    </>}
  </Section>;
}

export function DashboardMRRows({ items }: { items: NonNullable<DashboardSources["mr"]["data"]>["items"] }) {
  const text = useDashboardText();
  const { formatDateTime } = useI18n();
  return <div className="space-y-4">{items.map(row => <article key={row.id} className="border-b border-border pb-4 text-xs"><p className="font-medium">{row.title || `${row.provider} #${row.number}`}</p><div className="my-2 flex gap-2"><Badge tone={row.stale || row.state === "unknown" ? "warning" : "muted"}>{row.stale ? text("stale") : row.state === "unknown" ? text("notSynced") : text(row.state === "merged" ? "mergedState" : row.state)}</Badge></div>{safeProviderHref(row.url) && <a href={safeProviderHref(row.url)} target="_blank" rel="noreferrer noopener" className="break-all text-console-action underline">{row.url}</a>}<p className="mt-3 break-all text-muted-foreground">{row.sourceTaskIds.join(", ")}</p>{row.observedAt && <p className="mt-2 text-muted-foreground">{text("updated", { value: formatDateTime(row.observedAt) })}</p>}</article>)}</div>;
}
