import { getWorkOverview, type WorkOverview, type WorkOverviewQuery } from "../api/work-overview";
import { useConsoleStateQuery } from "./console-state-provider";
import { useI18n } from "./use-i18n";
import { PageSection, PageState } from "./product/page";
import { Button } from "./ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "./ui/table";

/** 用独立服务端聚合读取各时间段，不能从当前分页明细推算趋势。 */
export function trendWindows(options: WorkOverviewQuery) {
  const from = Date.parse(options.from), to = Date.parse(options.to);
  const width = to - from;
  const query = { ...options, page: 1, size: 5 };
  return [
    { ...query, from: new Date(from - width).toISOString(), to: options.from },
    ...Array.from({ length: 6 }, (_, index) => ({ ...query,
      from: new Date(from + width * index / 6).toISOString(),
      to: new Date(from + width * (index + 1) / 6).toISOString(),
    })),
  ];
}

export function WorkOverviewTrend({ workspaceId, options, current }: { workspaceId: string; options: WorkOverviewQuery; current: WorkOverview }) {
  const { t, formatDateTime } = useI18n();
  // 页码和每页条数不影响汇总，避免翻页重新读取整条趋势。
  const windows = trendWindows(options);
  const result = useConsoleStateQuery({ queryKey: ["work-overview", workspaceId, "trend", windows],
    queryFn: ({ signal }) => Promise.all(windows.map(query => getWorkOverview(workspaceId, query, signal))), retry: false });
  const [previous, ...buckets] = result.data ?? [];
  const delta = previous?.successRate != null && current.successRate != null ? (current.successRate - previous.successRate) * 100 : null;
  const direction = delta === null ? "insufficient" : delta > 0.05 ? "improving" : delta < -0.05 ? "worsening" : "stable";
  const signed = (value: number) => `${value > 0 ? "+" : ""}${value}`;
  const max = Math.max(1, ...buckets.map(row => row.succeeded + row.failed));
  return <PageSection title={t("workOverview.trend")}>
    <p className="mb-4 text-xs leading-5 text-muted-foreground">{t("workOverview.trendNote")}</p>
    {result.isPending && <PageState kind="loading" title={t("workOverview.trendLoading")} />}
    {result.isError && <PageState kind="error" title={t("workOverview.trendFailed")} action={<Button variant="outline" onClick={() => void result.refetch()}>{t("common.retry")}</Button>} />}
    {!result.isError && previous && <>
      <div className="mb-5 grid gap-3 @2xl:grid-cols-3" aria-live="polite">
        <div className={direction === "improving" ? "text-success" : direction === "worsening" ? "text-destructive" : "text-muted-foreground"}>
          <p className="text-sm font-medium">{t(`workOverview.${direction}`)}</p>
          {delta !== null && <p className="mt-1 text-xs">{t("workOverview.rateDelta", { value: signed(Number(delta.toFixed(1))) })}</p>}
        </div>
        <p className={current.failed > previous.failed ? "text-sm text-destructive" : "text-sm text-muted-foreground"}>{t("workOverview.failureDelta", { value: signed(current.failed - previous.failed) })}</p>
        <p className="text-xs text-muted-foreground">{previous.total ? t("workOverview.volumeDelta", { value: signed(current.total - previous.total) }) : t("workOverview.previousEmpty")}</p>
      </div>
      <div className="grid grid-cols-6 gap-3" role="img" aria-label={t("workOverview.trend")}>
        {buckets.map(row => <div key={row.from} className="min-w-0">
          <svg className="h-32 w-full" viewBox="0 0 60 100" preserveAspectRatio="none" aria-hidden="true">
            <rect x="12" y={100 - row.succeeded / max * 100} width="16" height={row.succeeded / max * 100} className="fill-success" />
            <rect x="32" y={100 - row.failed / max * 100} width="16" height={row.failed / max * 100} className="fill-destructive" />
          </svg>
        </div>)}
      </div>
      <Table className="table-fixed text-xs" aria-label={t("workOverview.trend")}>
        <TableHeader><TableRow><TableHead>{t("workOverview.period")}</TableHead><TableHead>{t("workOverview.succeeded")}</TableHead><TableHead>{t("workOverview.state.failed")}</TableHead></TableRow></TableHeader>
        <TableBody>{buckets.map(row => <TableRow key={row.from}><TableCell>{formatDateTime(row.from)} – {formatDateTime(row.to)}</TableCell><TableCell className="text-success">{row.succeeded}</TableCell><TableCell className="text-destructive">{row.failed}</TableCell></TableRow>)}</TableBody>
      </Table>
    </>}
  </PageSection>;
}
