import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Info } from "lucide-react";
import { PageFrame, PageFormField, PageHeader, PageToolbar } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { SelectControl } from "../../components/ui/select";
import { Badge } from "../../components/ui/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import { useDashboard, type DashboardSources } from "./use-dashboard";
import { completeCost, delta, type DashboardWindow } from "./dashboard-data";
import { MetricCard, MissingFacts, Section, usd, useDashboardText, queryStatus, useDuration } from "./dashboard-ui";
import { DashboardEmployees, DashboardModels, DashboardMR, DashboardTrends } from "./dashboard-panels";
import { DashboardRecords, type DetailKind } from "./dashboard-records";

export function TeamOverviewDashboard({ workspaceId, workspaceName, userId }: { workspaceId: string; workspaceName?: string; userId: string }) {
  const text = useDashboardText();
  const { formatDateTime } = useI18n();
  const [params, setParams] = useSearchParams();
  const [clock, setClock] = useState(() => new Date());
  const [detail, setDetail] = useState<DetailKind | null>(null);
  const days = params.get("days") === "30" ? 30 : 7;
  const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  const input: DashboardWindow = { workspaceId, from: new Date(clock.getTime() - days * 86400000).toISOString(), to: clock.toISOString(), projectId: params.get("projectId") || undefined };
  const sources = useDashboard(input, userId, timezone);
  const update = (key: string, value: string) => { const next = new URLSearchParams(params); value ? next.set(key, value) : next.delete(key); next.set("section", "team-overview"); next.delete("page"); setDetail(null); setParams(next, { replace: true }); };
  const projects = [{ value: "all", label: text("all") }, ...(sources.projects.data?.items ?? []).map(row => ({ value: row.id, label: row.name }))];
  if (input.projectId && !projects.some(row => row.value === input.projectId)) projects.push({ value: input.projectId, label: input.projectId });
  return <PageFrame className="space-y-5" data-slot="team-overview-dashboard">
    <PageHeader title={text("title")} description={text("description")} meta={workspaceName} actions={<Button variant="outline" onClick={() => { setDetail(null); setClock(new Date()); }}>{text("refresh")}</Button>} />
    <p className="flex items-start gap-2 text-xs leading-5 text-muted-foreground"><Info className="mt-0.5 size-4 shrink-0" aria-hidden="true" />{text("scope")}</p>
    <div className="[&>[data-slot=page-toolbar]]:items-end"><PageToolbar>
      <PageFormField label={text("period")}><SelectControl ariaLabel={text("period")} value={String(days)} triggerClassName="w-40" placeholder={text("period")} options={[{ value: "7", label: text("week") }, { value: "30", label: text("month") }]} onChange={value => update("days", value)} /></PageFormField>
      <PageFormField label={text("project")}><SelectControl ariaLabel={text("project")} value={input.projectId || "all"} triggerClassName="w-56" placeholder={text("project")} options={projects} onChange={value => update("projectId", value === "all" ? "" : value)} /></PageFormField>
    </PageToolbar></div>
    <p className="max-w-xl text-xs leading-5 text-muted-foreground">{text("range", { from: formatDateTime(input.from), to: formatDateTime(clock), timezone })}</p>
    {sources.projects.isError && <p role="status" className="text-xs text-warning">{text("unavailable")} · {text("project")} <Button variant="link" size="inline" onClick={() => void sources.projects.refetch()}>{text("retry")}</Button></p>}
    <Tabs value={params.get("dashboardTab") === "definitions" ? "definitions" : "overview"} onValueChange={value => update("dashboardTab", value)}><TabsList variant="underline" aria-label={text("title")}><TabsTrigger variant="underline" value="overview">{text("overview")}</TabsTrigger><TabsTrigger variant="underline" value="definitions">{text("definitions")}</TabsTrigger></TabsList>
      <TabsContent value="overview" className="space-y-6 pt-5">
        <DashboardMetrics sources={sources} onDetail={setDetail} />
        <DashboardSignals sources={sources} />
        <DashboardTrends sources={sources} onDetail={setDetail} />
        <DashboardEmployees source={sources.employees} workspaceId={workspaceId} />
        <div className="grid min-w-0 gap-6 @4xl:grid-cols-2"><DashboardMR source={sources.mr} onDetail={() => setDetail("mr")} /><DashboardModels source={sources.runs} /></div>
        <MissingFacts />
      </TabsContent>
      <TabsContent value="definitions" className="space-y-5 pt-5"><Section title={text("scopeHeader")} note={text("definitionNote")}><div className="space-y-4 text-xs leading-5 text-muted-foreground">{["scope", "workTrendNote", "durationNote", "costNote", "rateNote", "employeeNote", "employeeLimit", "scopeEmployee", "mrNote", "mrSync", "scopeMr", "retention"].map(key => <p key={key}>{text(key as Parameters<typeof text>[0])}</p>)}</div></Section><MissingFacts /></TabsContent>
    </Tabs>
    <DashboardRecords kind={detail} input={input} userId={userId} timezone={timezone} onClose={() => setDetail(null)} />
  </PageFrame>;
}

function DashboardMetrics({ sources, onDetail }: { sources: DashboardSources; onDetail: (kind: DetailKind) => void }) {
  const text = useDashboardText();
  const durationText = useDuration();
  const s = sources.runs.isError ? undefined : sources.runs.data?.summary, p = sources.previousRuns.isError ? undefined : sources.previousRuns.data?.summary;
  const w = sources.work.isError ? undefined : sources.work.data, previousWork = sources.previousWork.isError ? undefined : sources.previousWork.data;
  const mr = sources.mr.isError ? undefined : sources.mr.data;
  const comparison = (now: number | undefined | null, before: number | undefined | null) => { const value = delta(now, before); return value === null ? text("noComparison") : text("change", { value: `${value > 0 ? "+" : ""}${value.toFixed(1)}` }); };
  return <><div className="grid grid-cols-3 gap-x-4 gap-y-5 @3xl:grid-cols-5" aria-label={text("metrics")}>
    <MetricCard title={text("workTotal")} value={w ? String(w.total) : text("unknown")} change={comparison(w?.total, previousWork?.total)} onClick={() => onDetail("work")} />
    <MetricCard title={text("workCompleted")} value={w ? String(w.succeeded) : text("unknown")} change={comparison(w?.succeeded, previousWork?.succeeded)} onClick={() => onDetail("work")} />
    <MetricCard title={text("p50")} value={durationText(s?.durationP50Millis)} change={comparison(s?.durationP50Millis, p?.durationP50Millis)} note={s && text("p90", { value: durationText(s.durationP90Millis), count: s.durationKnownRuns ?? text("unknown") })} onClick={() => onDetail("run")} />
    <MetricCard title={text("cost")} value={!s || s.unknownCostRuns > 0 && s.estimatedCostUsd === 0 ? text("unknown") : usd(s.estimatedCostUsd)} change={completeCost(s) && completeCost(p) ? comparison(s?.estimatedCostUsd, p?.estimatedCostUsd) : undefined} note={s && (s.unknownCostRuns ? text("partialCost") : text("costCoverage", { known: s.knownCostRuns, total: s.runs }))} warning={Boolean(s?.unknownCostRuns)} onClick={() => onDetail("run")} />
    <MetricCard title={text("merged")} value={mr?.mergedInPeriod == null ? text("unknown") : String(mr.mergedInPeriod)} note={mr && (mr.unknown || mr.stale ? text("knownMerged", { count: mr.knownMergedInPeriod }) : text("mrCoverage", { known: mr.known, stale: mr.stale, unknown: mr.unknown }))} warning={Boolean(mr?.unknown || mr?.stale)} onClick={() => onDetail("mr")} />
  </div>{queryStatus(sources.work)}{queryStatus(sources.runs)}{(sources.previousRuns.isError || sources.previousWork.isError) && <p className="text-xs text-warning">{text("noComparison")}</p>}</>;
}

function DashboardSignals({ sources }: { sources: DashboardSources }) {
  const text = useDashboardText();
  const current = sources.runs.isError ? undefined : sources.runs.data?.summary, prior = sources.previousRuns.isError ? undefined : sources.previousRuns.data?.summary;
  const duration = delta(current?.durationP50Millis, prior?.durationP50Millis);
  const unitCost = current && prior && current.runs > 0 && prior.runs > 0 && completeCost(current) && completeCost(prior) ? delta(current.estimatedCostUsd / current.runs, prior.estimatedCostUsd / prior.runs) : null;
  const candidates: ["insightDuration" | "insightCost", number | null][] = [["insightDuration", duration], ["insightCost", unitCost]];
  const signals = candidates.filter((item): item is ["insightDuration" | "insightCost", number] => item[1] !== null);
  return <Section title={text("insights")} note={text("definitionNote")}><div className="grid gap-4 @3xl:grid-cols-2">{signals.map(([key, value]) => <div key={key} className="flex items-start gap-2"><Badge tone={Math.abs(value) < .05 ? "muted" : value < 0 ? "success" : "warning"}>{Math.abs(value) < .05 ? "→" : value > 0 ? "↑" : "↓"}</Badge><p className="text-sm">{text(key, { value: `${value > 0 ? "+" : ""}${value.toFixed(1)}` })}</p></div>)}{!signals.length && <p className="text-xs text-muted-foreground">{text("insightMissing")}</p>}</div></Section>;
}
