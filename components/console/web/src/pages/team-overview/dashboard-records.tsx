import { useI18n } from "../../components/use-i18n";
import { useState } from "react";
import { Link } from "react-router-dom";
import { useConsoleStateQuery as useQuery } from "../../components/console-state-provider";
import { Drawer, DrawerClose, DrawerContent, DrawerDescription, DrawerTitle } from "../../components/ui/drawer";
import { Button } from "../../components/ui/button";
import { getWorkOverview } from "../../api/work-overview";
import { listWorkspaceObservabilityRuns } from "../../lib/observability-api";
import { sourceWorkHref } from "../../lib/work-overview-links";
import { getDashboardMergeRequests, type DashboardWindow } from "./dashboard-data";
import { DashboardMRRows } from "./dashboard-panels";
import { queryStatus, usd, useDashboardText, useDuration } from "./dashboard-ui";
export type DetailKind = "work" | "run" | "mr";
export function DashboardRecords({ kind, input, userId, timezone, onClose }: { kind: DetailKind | null; input: DashboardWindow; userId: string; timezone: string; onClose: () => void }) {
  const text = useDashboardText();
  return <Drawer open={kind !== null} onOpenChange={open => { if (!open) onClose(); }}><DrawerContent className="flex flex-col"><header className="border-b border-border p-5"><div className="flex items-start justify-between gap-3"><DrawerTitle className="text-lg font-semibold">{text("drawer")} · {kind === "mr" ? text("mr") : kind === "run" ? text("sourceRun") : text("sourceWork")}</DrawerTitle><DrawerClose asChild><Button variant="ghost">{text("close")}</Button></DrawerClose></div><DrawerDescription className="mt-3 text-xs leading-5 text-muted-foreground">{text("sourceScope")}</DrawerDescription></header>{kind && <RecordList key={`${kind}:${input.from}:${input.projectId}`} kind={kind} input={input} userId={userId} timezone={timezone} />}</DrawerContent></Drawer>;
}
function RecordList({ kind, input, userId, timezone }: { kind: DetailKind; input: DashboardWindow; userId: string; timezone: string }) {
  const text = useDashboardText();
  const { formatDateTime, t } = useI18n();
  const durationText = useDuration();
  const [page, setPage] = useState(1);
  const source = useQuery({ queryKey: ["team-dashboard", input.workspaceId, userId, "records", input, kind, page], queryFn: async ({ signal }) => {
    if (kind === "mr") { const report = await getDashboardMergeRequests({ ...input, page, size: 20 }, signal); return { mr: report, items: [], total: report.total }; }
    if (kind === "work") { const result = await getWorkOverview(input.workspaceId, { ...input, page, size: 20 }, signal); return { mr: null, total: result.total, items: result.items.map(item => ({ id: `${item.source}:${item.id}`, title: item.title, state: item.status, href: sourceWorkHref(input.workspaceId, item), createdAt: item.createdAt, duration: null as number | null, cost: null as number | null })) }; }
    const result = await listWorkspaceObservabilityRuns({ ...input, scope: "team", timezone, page, size: 20 }, signal);
    return { mr: null, total: result.total, items: result.items.map(run => ({ id: run.runId, title: run.title, state: run.status, href: `/w/${input.workspaceId}/observability/${encodeURIComponent(run.runId)}`, createdAt: run.startedAt, duration: run.endedAt && ["completed", "failed", "canceled"].includes(run.status) && run.durationMillis >= 0 && Date.parse(run.endedAt) >= Date.parse(run.startedAt) ? Date.parse(run.endedAt) - Date.parse(run.startedAt) : null, cost: run.costKnown ? run.estimatedCostUsd : null })) };
  }, retry: false });
  const data = source.data;
  return <><div className="min-h-0 flex-1 overflow-y-auto p-5">{queryStatus(source)}{!source.isError && data && <>{data.mr ? <DashboardMRRows items={data.mr.items} /> : <div className="space-y-4">{data.items.map(row => <article className="border-b border-border pb-4 text-xs" key={row.id}><Link className="font-medium text-console-action hover:underline" to={row.href}>{row.title}</Link><p className="my-2 break-all text-muted-foreground">{row.id} · {["creating", "running", "paused", "cancelling", "completed", "failed", "canceled", "expired"].includes(row.state) ? t(`workOverview.state.${row.state as "completed"}`) : text("other")}</p><p>{formatDateTime(row.createdAt)}</p>{kind === "run" && <dl className="mt-3 grid grid-cols-2 gap-4"><div><dt className="text-muted-foreground">{text("durationColumn")}</dt><dd>{durationText(row.duration)}</dd></div><div><dt className="text-muted-foreground">{text("cost")}</dt><dd>{row.cost === null ? text("unknown") : usd(row.cost)}</dd></div></dl>}</article>)}</div>}{data.total === 0 && <p className="py-5 text-sm text-muted-foreground">{text("empty")}</p>}</>}</div><footer className="flex flex-wrap items-center justify-between gap-3 border-t border-border p-4 text-xs"><span>{data && text("page", { page, total: data.total })}</span><div className="flex gap-2"><Button variant="outline" disabled={page === 1 || source.isPending} onClick={() => setPage(value => value - 1)}>{text("previous")}</Button><Button variant="outline" disabled={!data || page * 20 >= data.total || source.isPending} onClick={() => setPage(value => value + 1)}>{text("next")}</Button></div></footer></>;
}
