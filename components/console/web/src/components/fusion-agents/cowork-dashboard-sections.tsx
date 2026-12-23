import { Activity } from "lucide-react";
import { Link } from "react-router-dom";
import { useI18n } from "../use-i18n";
import { translate, type Translator } from "../../lib/i18n";
import { Disclosure } from "../ui/disclosure";
import { Badge } from "../ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../ui/table";
import type { CoworkDashboard, CoworkRun } from "../../api/cowork";

export function coworkStatusNames(t: Translator = (key, values) => translate("zh-CN", key, values)): Record<string, string> {
  return {
    queued: t("cowork.agentCoworkDashboardPage.queued"),
    running: t("workflow.executionDagPresentation.running"),
    canceling: t("cowork.agentCoworkDashboardPage.canceling"),
    succeeded: t("observe.observabilityExecution.succeeded"),
    failed: t("task.taskListPage.failed"),
    canceled: t("task.taskListPage.canceled"),
  };
}

export const coworkTextLink =
  "inline-flex min-h-9 items-center gap-1 text-sm font-medium text-muted-foreground underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft";

export const formatCoworkTime = (value: string, locale: string = "zh-CN") =>
  new Date(value).toLocaleString(locale, {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });

export function CoworkMetric({
  title,
  value,
  detail,
}: {
  title: string;
  value: string;
  detail: string;
}) {
  return (
    <div className="min-w-0">
      <dt className="text-sm text-muted-foreground">{title}</dt>
      <dd className="mt-2 break-words text-2xl font-semibold tabular-nums tracking-tight">
        {value}
      </dd>
      <dd className="mt-2 text-xs leading-5 text-muted-foreground">{detail}</dd>
    </div>
  );
}

export function CoworkRunList({
  runs,
  base,
  empty,
  showFailure = false,
}: {
  runs: CoworkRun[];
  base: string;
  empty: string;
  showFailure?: boolean;
}) {
  const { t, locale } = useI18n();
  if (!runs.length)
    return <p className="py-6 text-sm text-muted-foreground">{empty}</p>;
  return (
    <ul className="mt-2 min-w-0 divide-y divide-console-separator-soft">
      {runs.map((run) => (
        <li
          key={run.id}
          className="grid min-w-0 gap-2 py-3 grid-cols-[minmax(0,1fr)_auto] items-center"
        >
          <div className="min-w-0">
            <Link
              to={`${base}/runs/${encodeURIComponent(run.id)}`}
              className={`${coworkTextLink} break-all`}
            >
              <Activity size={14} className="shrink-0" />
              {run.definitionId} {t("workflow.detail.revision")}{" "}{run.revision}
            </Link>
            <p className="break-all text-xs text-muted-foreground">{run.id}</p>
            {showFailure && (
              <p className="mt-1 break-words text-sm text-destructive">
                {run.failure || t("cowork.agentCoworkDashboardPage.runFailedOpenDetailsToInspectNode")}
              </p>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-3 text-xs">
            <Badge>{coworkStatusNames(t)[run.status] || run.status}</Badge>
            <time className="text-muted-foreground" dateTime={run.createdAt}>
              {formatCoworkTime(run.createdAt, locale)}
            </time>
          </div>
        </li>
      ))}
    </ul>
  );
}

export function CoworkTrend({ data }: { data: CoworkDashboard }) {
  const { t, locale } = useI18n();
  const width = 640,
    height = 180,
    max = Math.max(1, ...data.trend.map((bucket) => bucket.total)),
    step = width / Math.max(1, data.trend.length);
  return (
    <figure className="mt-4 min-w-0">
      <svg
        role="img"
        aria-label={t("cowork.agentCoworkDashboardPage.runTrendValueTotalValueSucceededValue", { value1: data.total, value2: data.succeeded, value3: data.failed })}
        viewBox={`0 0 ${width} ${height}`}
        className="h-44 w-full"
        preserveAspectRatio="none"
      >
        <line
          x1="0"
          y1={height - 1}
          x2={width}
          y2={height - 1}
          className="stroke-console-separator-soft"
        />
        {data.trend.map((bucket, index) => {
          let y = height - 1;
          return (
            <g key={bucket.start}>
              <title>
                {formatCoworkTime(bucket.start, locale)}{t("cowork.agentCoworkDashboardPage.total")}{" "}{bucket.total} {t("cowork.agentCoworkDashboardPage.runsSucceeded")}{" "}
                {bucket.succeeded} {t("cowork.agentCoworkDashboardPage.runsFailed")}{" "}{bucket.failed} {t("cowork.agentCoworkDashboardPage.runs")}</title>
              {[
                { count: bucket.succeeded, color: "fill-console-secondary" },
                { count: bucket.failed, color: "fill-destructive" },
                {
                  count: bucket.total - bucket.succeeded - bucket.failed,
                  color: "fill-border",
                },
              ].map((segment, j) => {
                const h = (segment.count / max) * (height - 12);
                y -= h;
                return (
                  <rect
                    key={j}
                    x={index * step + 2}
                    y={y}
                    width={Math.max(1, step - 4)}
                    height={h}
                    className={segment.color}
                  />
                );
              })}
            </g>
          );
        })}
      </svg>
      <figcaption className="mt-2 flex flex-wrap justify-between gap-2 text-xs text-muted-foreground">
        <span>{formatCoworkTime(data.since, locale)}</span>
        <span>
          {t("cowork.agentCoworkDashboardPage.peak")}{" "}{max === 1 && data.total === 0 ? 0 : max} {t("cowork.agentCoworkDashboardPage.runsBucketDarkSucceededRedFailedLight")}</span>
        <span>{formatCoworkTime(data.generatedAt, locale)}</span>
      </figcaption>
      <Disclosure title={t("cowork.agentCoworkDashboardPage.viewTrendData")} className="mt-3">
        <div className="max-h-56 overflow-auto">
          <Table className="text-left">
            <caption className="sr-only">{t("cowork.agentCoworkDashboardPage.runTrendDetails")}</caption>
            <TableHeader>
              <TableRow>
                <TableHead>{t("cowork.agentCoworkDashboardPage.startTime")}</TableHead>
                <TableHead>{t("cowork.agentCoworkDashboardPage.total2")}</TableHead>
                <TableHead>{t("observe.observabilityExecution.succeeded")}</TableHead>
                <TableHead>{t("task.taskListPage.failed")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.trend.map((bucket) => (
                <TableRow key={bucket.start}>
                  <TableCell>{formatCoworkTime(bucket.start, locale)}</TableCell>
                  <TableCell>{bucket.total}</TableCell>
                  <TableCell>{bucket.succeeded}</TableCell>
                  <TableCell>{bucket.failed}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      </Disclosure>
    </figure>
  );
}
