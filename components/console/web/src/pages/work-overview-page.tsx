import { useEffect, useState, type ReactNode } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import { getWorkOverview, type WorkOverviewQuery, type WorkOverviewItem } from "../api/work-overview";
import { PageDisclosureSection, PageFormField, PageFrame, PageHeader, PageSearch, PageState, PageToolbar } from "../components/product/page";
import { CatalogPagination } from "../components/catalog-pagination";
import { Button } from "../components/ui/button";
import { listChatProjects } from "../api/chat-projects";
import { ComboboxControl } from "../components/ui/combobox";
import { SelectControl } from "../components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { useI18n } from "../components/use-i18n";
import { WorkOverviewTrend } from "../components/work-overview-trend";
import { taskQueueStatuses } from "../lib/task-queue-api";
import { sourceWorkHref } from "../lib/work-overview-links";

export function WorkOverviewPage({ usage, workspaceId: explicitWorkspaceId }: { usage?: (window: WorkOverviewQuery) => ReactNode; workspaceId?: string }) {
  const { workspaceId: routeWorkspaceId = "" } = useParams();
  const workspaceId = explicitWorkspaceId ?? routeWorkspaceId;
  const [params, setParams] = useSearchParams();
  const { t, formatDateTime } = useI18n();
  const [clock, setClock] = useState(() => new Date());
  const days = [1, 7, 30].includes(Number(params.get("days"))) ? Number(params.get("days")) : 7;
  const requestedStatus = params.get("status") ?? "";
  const invalidStatus = Boolean(requestedStatus && !taskQueueStatuses.includes(requestedStatus as typeof taskQueueStatuses[number]));
  const page = invalidStatus ? 1 : Math.max(1, Number(params.get("page")) || 1);
  const size = [5, 10, 20, 50].includes(Number(params.get("size"))) ? Number(params.get("size")) : 20;
  const options = { from: new Date(clock.getTime() - days * 86400000).toISOString(), to: clock.toISOString(), page, size,
    query: params.get("query") ?? "", status: invalidStatus ? "" : requestedStatus,
    projectId: params.get("projectId") ?? "" };
  useEffect(() => {
    if (!params.has("source") && !params.has("agentId") && !invalidStatus) return;
    const next = new URLSearchParams(params);
    next.delete("source");
    next.delete("agentId");
    if (invalidStatus) { next.delete("status"); next.delete("page"); }
    setParams(next, { replace: true });
  }, [invalidStatus, params, setParams]);
  const result = useQuery({ queryKey: ["work-overview", workspaceId, options], queryFn: ({ signal }) => getWorkOverview(workspaceId, options, signal), retry: false });
  const update = (key: string, value: string) => { const next = new URLSearchParams(params); value ? next.set(key, value) : next.delete(key); if (key !== "page") next.delete("page"); setParams(next, { replace: true }); };
  const stateLabel = (state: string) => taskQueueStatuses.includes(state as typeof taskQueueStatuses[number]) ? t(`workOverview.state.${state as typeof taskQueueStatuses[number]}`) : t("workOverview.unknown");
  const statusOptions = [{ value: "all", label: t("workOverview.all") }, ...taskQueueStatuses.map(value => ({ value, label: stateLabel(value) }))];
  const projects = useQuery({ queryKey: ["work-overview-projects", workspaceId], queryFn: () => listChatProjects(workspaceId), retry: false });
  const projectOptions = [{ value: "all", label: t("workOverview.all") }, ...(projects.data?.items ?? []).map(project => ({ value: project.id, label: project.name }))];
  if (options.projectId && !projectOptions.some(project => project.value === options.projectId)) projectOptions.push({ value: options.projectId, label: options.projectId });
  const data = result.data;
  return <PageFrame>
    <PageHeader title={t("workOverview.title")} description={t("workOverview.description")} actions={<Button variant="outline" onClick={() => { setClock(new Date()); }}>{t("workOverview.refresh")}</Button>} />
    <p className="mb-3 text-xs leading-5 text-muted-foreground">{t("workOverview.scope")}</p>
    <PageToolbar>      <PageFormField label={t("workOverview.range")}><SelectControl width="auto" placeholder={t("workOverview.range")} ariaLabel={t("workOverview.range")} value={String(days)} options={[{ value: "1", label: t("workOverview.day") }, { value: "7", label: t("workOverview.week") }, { value: "30", label: t("workOverview.month") }]} onChange={value => update("days", value)} /></PageFormField></PageToolbar>
    {result.isPending && <PageState kind="loading" title={t("workOverview.loading")} />}
    {result.isError && <PageState kind="error" title={t("workOverview.failed")} action={<Button onClick={() => void result.refetch()}>{t("common.retry")}</Button>} />}
    {!result.isError && data && <>
      <dl className="grid grid-cols-5 gap-4 border-t border-border py-5">
        {[[t("workOverview.total"), data.total], [t("workOverview.succeeded"), data.succeeded], [t("workOverview.rate"), data.successRate === null ? t("workOverview.unknown") : `${(data.successRate * 100).toFixed(1)}%`], [t("workOverview.delivered"), data.acceptedDeliveries ?? t("workOverview.unknown")], [t("workOverview.intervention"), data.humanIntervention ?? t("workOverview.unknown")]].map(([label, value]) => <div key={label}><dt className="text-xs text-muted-foreground">{label}</dt><dd className="mt-2 text-xl font-semibold tabular-nums">{value}</dd></div>)}
      </dl>
      <PageDisclosureSection title={t("workOverview.statisticsNotes")}><p className="my-3 text-xs leading-5 text-muted-foreground">{t("workOverview.formula")}</p>
      <p className="mb-4 text-xs leading-5 text-muted-foreground">{t("workOverview.unknownFacts")}</p>
      <p className="mb-3 text-xs text-muted-foreground">{t("workOverview.coverage")}</p></PageDisclosureSection>
      <section className="mb-5 grid grid-cols-4 gap-x-6 gap-y-2" aria-label={t("workOverview.counts")}>
        {[...taskQueueStatuses, "unknown"].map(status => { const count = status === "unknown" ? data.total - taskQueueStatuses.reduce((sum, key) => sum + (data.counts[key] ?? 0), 0) : data.counts[status] ?? 0; return <div key={status} className="flex min-w-0 items-center gap-2 text-xs"><span className="w-20 shrink-0">{stateLabel(status)}</span><svg className="h-2 min-w-0 flex-1 text-muted-foreground" viewBox="0 0 100 4" preserveAspectRatio="none" aria-hidden="true"><rect width="100" height="4" className="fill-muted" /><rect width={data.total ? count / data.total * 100 : 0} height="4" fill="currentColor" /></svg><span className="tabular-nums">{count}</span></div>; })}
      </section>
      <WorkOverviewTrend workspaceId={workspaceId} options={options} current={data} />
      <PageDisclosureSection title={t("workOverview.records")} forceOpen={Boolean(!usage || options.query || options.status || options.projectId || page > 1)}>
    <div className="[&>[data-slot=page-toolbar]]:items-end"><PageToolbar>
      <PageSearch label={t("workOverview.search")} placeholder={t("workOverview.search")} value={options.query} onChange={e => update("query", e.target.value)} />

      <PageFormField label={t("workOverview.status")}><SelectControl width="auto" placeholder={t("workOverview.status")} ariaLabel={t("workOverview.status")} value={options.status || "all"} options={statusOptions} onChange={value => update("status", value === "all" ? "" : value)} /></PageFormField>
      <Button variant="ghost" onClick={() => setParams(params.has("section") ? { section: params.get("section")! } : {})}>{t("workOverview.reset")}</Button>
    </PageToolbar></div>
    <PageDisclosureSection title={t("workOverview.moreFilters")} forceOpen={Boolean(options.projectId)}><div className="[&>[data-slot=page-toolbar]]:items-end"><PageToolbar>
      <PageFormField label={t("workOverview.projectName")}><ComboboxControl ariaLabel={t("workOverview.projectName")} placeholder={t("workOverview.all")} searchPlaceholder={t("workOverview.projectName")} emptyText={t("workOverview.noProjects")} value={options.projectId || "all"} options={projectOptions} onChange={value => update("projectId", value === "all" ? "" : value)} /></PageFormField>
    </PageToolbar></div><p className="mb-4 text-xs text-muted-foreground">{t("workOverview.dimensions")}</p></PageDisclosureSection>
      <WorkOverviewTable workspaceId={workspaceId} items={data.items} stateLabel={stateLabel} />
      {!data.items.length && <PageState kind="empty" title={t("workOverview.empty")} />}
      <CatalogPagination total={data.total} page={page} pageSize={size} onPageChange={value => update("page", String(value))} onPageSizeChange={value => update("size", String(value))} />
      </PageDisclosureSection>
      <p className="text-xs text-muted-foreground">{t("workOverview.recordedAt", { time: formatDateTime(data.asOf) })}</p>
    </>}
    {usage?.(options)}
  </PageFrame>;
}

function WorkOverviewTable({ workspaceId, items, stateLabel }: { workspaceId: string; items: WorkOverviewItem[]; stateLabel: (state: string) => string }) {
  const { t, formatDateTime } = useI18n();
  const [params] = useSearchParams();
  const drill = (key: string, value: string) => { const next = new URLSearchParams(params); next.set(key, value); next.delete("page"); return `?${next}`; };
  return <div className="min-w-0"><Table aria-label={t("workOverview.records")} className="min-w-4xl table-fixed text-xs [&_td]:whitespace-normal [&_td]:[overflow-wrap:anywhere] [&_a]:rounded-sm [&_a]:outline-none [&_a]:focus-visible:ring-3 [&_a]:focus-visible:ring-focus-soft">
    <colgroup><col className="w-2/5" /><col className="w-1/5" /><col className="w-1/5" /><col className="w-1/5" /></colgroup>
    <TableHeader><TableRow>{["workColumn", "status", "project", "created"].map(key => <TableHead key={key}>{t(`workOverview.${key as "workColumn" | "status" | "project" | "created"}`)}</TableHead>)}</TableRow></TableHeader>
    <TableBody>{items.map(item => <TableRow key={item.id}>
      <TableCell><Link className="font-medium hover:underline" to={sourceWorkHref(workspaceId, item)}>{item.title}</Link><code className="mt-1 block text-xs text-muted-foreground">{item.id}</code></TableCell>
      <TableCell>{stateLabel(item.status)}</TableCell><TableCell>{item.projectId ? <Link className="hover:underline" to={drill("projectId", item.projectId)}>{item.projectId}</Link> : t("workOverview.unknown")}</TableCell><TableCell>{formatDateTime(item.createdAt)}</TableCell>
    </TableRow>)}</TableBody>
  </Table></div>;
}
